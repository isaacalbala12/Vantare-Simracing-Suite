package app

// La cuenta del servidor (native-account) y el portal de pagos. Ni el correo ni
// las respuestas llegan a registros.

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"vantare/core/internal/ipc"
	"vantare/core/internal/services"
	"vantare/core/internal/services/account"
	"vantare/core/internal/services/pilot"
)

const (
	// deletionMark recuerda, antes de pedirlo, que se ha pedido eliminar la cuenta.
	deletionMark = "account-deletion"
	// deleteTimeout: el servidor cancela el cobro y borra archivos. Por debajo de
	// los 30 s que espera el puente.
	deleteTimeout = 25 * time.Second
)

type deletion struct {
	Identity account.Identity `json:"identity"`
}

type cloudAnswer struct {
	Version uint32  `json:"version"`
	Code    string  `json:"code"`
	Deleted bool    `json:"deleted"`
	Email   string  `json:"email"`
	Name    *string `json:"name"`
	SignIn  struct {
		Google   bool `json:"google"`
		Discord  bool `json:"discord"`
		Password bool `json:"password"`
	} `json:"signIn"`
	Plan struct {
		Kind        string  `json:"kind"`
		Interval    *string `json:"interval"`
		PaidUntil   *string `json:"paidUntil"`
		Renews      bool    `json:"renews"`
		AmountCents *uint64 `json:"amountCents"`
		Currency    *string `json:"currency"`
	} `json:"plan"`
}

func (a *App) cloudReply(result ipc.CloudResult) ipc.ServicesReply {
	return ipc.ServicesReply{Result: ipc.ServicesReplyCloudAccount, Cloud: result}
}

func cloudState(state string) ipc.CloudResult { return ipc.CloudResult{State: state} }

// functionRequest llama a una función del proyecto con el OAuth de la cuenta.
func (a *App) functionRequest(path string, body any, now uint64, timeout time.Duration) (*services.Response, error) {
	if a.config.Supabase == nil {
		return nil, services.ErrUnconfigured
	}
	var u *url.URL
	u, err := services.Join(a.config.Supabase, path)
	if err != nil {
		return nil, err
	}
	bearer, err := a.account.Bearer(now)
	if err != nil {
		return nil, err
	}
	return a.http.PostJSONWithin(u, body, bearer, a.config.AnonKey, timeout)
}

// cloudSession deja lista la sesión OAuth y dice quién es.
func (a *App) cloudSession() (account.Identity, uint64, error) {
	var none account.Identity
	now, err := a.clock()
	if err != nil {
		return none, 0, err
	}
	if err := a.ensureOAuth(now, false); err != nil {
		return none, 0, err
	}
	identity := a.identity()
	if identity == nil || a.store == nil {
		return none, 0, services.ErrAuthentication
	}
	return *identity, now, nil
}

func (a *App) marked(identity account.Identity) bool {
	var mark deletion
	return services.Required(a.store, deletionMark, &mark) == nil && mark.Identity == identity
}

func (a *App) unmark() {
	if err := a.store.Remove(deletionMark); err != nil && !errors.Is(err, services.ErrNotFound) {
		fmt.Fprintln(os.Stderr, "account-delete: mark-cleanup="+errorName(err))
	}
}

// gone confirma que un 401 posterior a pedir el borrado no es una sesión
// caducada: si el usuario aún existe, el refresh funciona.
func (a *App) gone(now uint64) bool {
	exchange, err := a.account.Refresh()
	if err != nil {
		return false
	}
	completion, err := exchange.Run(a.http, now)
	if err == nil {
		_ = a.account.Complete(completion, a.store)
		return false
	}
	return errors.Is(err, services.ErrAuthentication)
}

// forgetDeleted cierra la sesión y la licencia de este PC y borra su perfil de
// piloto. Los ajustes y las grabaciones no se tocan.
func (a *App) forgetDeleted(identity account.Identity) ipc.CloudResult {
	result := cloudState(ipc.CloudDeleted)
	if _, err := a.logoutReply(); err != nil {
		fmt.Fprintln(os.Stderr, "account-delete: local-logout="+errorName(err))
		return result
	}
	result.SignedOut = true
	a.unmark()
	if a.pilot != nil {
		a.pilot.Close()
		a.pilot, a.pilotIdentity = nil, nil
	}
	if context, err := pilot.Context(identity.Issuer, identity.Subject); err == nil {
		if store, err := a.open(context); err == nil {
			if err := store.Remove("pilot-profile"); err != nil && !errors.Is(err, services.ErrNotFound) {
				fmt.Fprintln(os.Stderr, "account-delete: pilot-cleanup="+errorName(err))
			}
			store.Close()
		}
	}
	return result
}

// answer lee una respuesta de native-account. ok es false si no es suya: la
// pasarela de Supabase también contesta 401 y 404 con otro cuerpo.
func answer(response *services.Response) (cloudAnswer, bool) {
	var body cloudAnswer
	return body, response.JSON(&body) == nil && body.Version == 1
}

func (a *App) cloudGet() ipc.CloudResult {
	identity, now, err := a.cloudSession()
	if err != nil {
		return cloudState(ipc.CloudFailed)
	}
	response, err := a.functionRequest("functions/v1/native-account", map[string]string{"action": "get"}, now, 8*time.Second)
	switch {
	case errors.Is(err, services.ErrUnconfigured):
		return cloudState(ipc.CloudNotOffered)
	case err != nil:
		return cloudState(ipc.CloudFailed)
	case response.Status == 404:
		return cloudState(ipc.CloudNotOffered)
	}
	body, ours := answer(response)
	switch {
	case !ours:
		return cloudState(ipc.CloudFailed)
	case response.Status == 409 && body.Code == "account_deleted":
		return cloudState(ipc.CloudIncomplete)
	case response.Status == 401 && a.marked(identity) && a.gone(now):
		return a.forgetDeleted(identity)
	case response.Status != 200:
		return cloudState(ipc.CloudFailed)
	}
	data, ok := cloudData(body)
	if !ok {
		return cloudState(ipc.CloudFailed)
	}
	// La cuenta sigue ahí entera: un intento anterior no llegó.
	if a.marked(identity) {
		a.unmark()
	}
	return ipc.CloudResult{State: ipc.CloudReady, Data: &data}
}

// cloudDelete solo dice «eliminada» con la confirmación del servidor.
func (a *App) cloudDelete(confirmEmail string) ipc.CloudResult {
	identity, now, err := a.cloudSession()
	if err != nil {
		// Con un intento anterior sin confirmar no se afirma que no se borró nada.
		if a.store != nil {
			if _, pending := a.store.Load(deletionMark); !errors.Is(pending, services.ErrNotFound) {
				return cloudState(ipc.CloudUnconfirmed)
			}
		}
		return cloudState(ipc.CloudFailed)
	}
	before := a.marked(identity)
	if !before && a.store.Save(deletionMark, deletion{identity}) != nil {
		return cloudState(ipc.CloudFailed)
	}
	// refused: este intento no ha borrado nada. De uno anterior sin confirmar no
	// se sabe, así que entonces no se dice.
	refused := func(state string) ipc.CloudResult {
		if !before {
			a.unmark()
			return cloudState(state)
		}
		switch state {
		case ipc.CloudFailed, ipc.CloudForbidden, ipc.CloudNotOffered:
			return cloudState(ipc.CloudUnconfirmed)
		}
		return cloudState(state)
	}
	response, err := a.functionRequest("functions/v1/native-account",
		map[string]string{"action": "delete", "confirmEmail": confirmEmail}, now, deleteTimeout)
	switch {
	case errors.Is(err, services.ErrUnconfigured):
		return refused(ipc.CloudNotOffered)
	case errors.Is(err, services.ErrAuthentication), errors.Is(err, services.ErrExpired):
		return refused(ipc.CloudFailed)
	case err != nil:
		// Pudo llegar: queda la marca para reintentar.
		return cloudState(ipc.CloudUnconfirmed)
	case response.Status == 404:
		return refused(ipc.CloudNotOffered)
	}
	body, ours := answer(response)
	if !ours {
		return cloudState(ipc.CloudUnconfirmed)
	}
	switch status := response.Status; {
	case status == 200 && body.Deleted:
		return a.forgetDeleted(identity)
	case status == 401:
		if !before {
			return refused(ipc.CloudFailed)
		}
		if a.gone(now) {
			return a.forgetDeleted(identity)
		}
		return cloudState(ipc.CloudUnconfirmed)
	case status == 403:
		return refused(ipc.CloudForbidden)
	case status == 409 && body.Code == "account_protected":
		return refused(ipc.CloudProtected)
	case status == 409 && body.Code == "checkout_pending":
		return refused(ipc.CloudCheckoutPending)
	case status == 409 && body.Code == "account_deleted", status == 503 && body.Code == "deletion_incomplete":
		return cloudState(ipc.CloudIncomplete)
	case status == 422:
		return refused(ipc.CloudMismatch)
	case status == 429:
		return refused(ipc.CloudRateLimited)
	case status == 400, status == 405, status == 413, status == 503 && body.Code == "bridge_unavailable":
		return refused(ipc.CloudFailed)
	}
	return cloudState(ipc.CloudUnconfirmed)
}

// plain admite un texto que la pantalla puede pintar.
func plain(value string, limit int) bool {
	return value != "" && utf8.RuneCountInString(value) <= limit &&
		!strings.ContainsFunc(value, unicode.IsControl) && !strings.Contains(value, "://")
}

func cloudData(body cloudAnswer) (ipc.CloudData, bool) {
	plan := body.Plan
	switch plan.Kind {
	case "free", "tester", "pro", "proPlus", "founders":
	default:
		return ipc.CloudData{}, false
	}
	if !plain(body.Email, 254) {
		return ipc.CloudData{}, false
	}
	data := ipc.CloudData{
		Email: body.Email, Google: body.SignIn.Google, Discord: body.SignIn.Discord, Password: body.SignIn.Password,
		Plan: ipc.CloudPlan{Kind: plan.Kind, Renews: plan.Renews},
	}
	if body.Name != nil && plain(*body.Name, 128) {
		data.Name = body.Name
	}
	if plan.Interval != nil && (*plan.Interval == "month" || *plan.Interval == "year") {
		data.Plan.Interval = plan.Interval
	}
	if plan.PaidUntil != nil {
		if until, err := time.Parse(time.RFC3339, *plan.PaidUntil); err == nil && until.Unix() > 0 {
			ms := uint64(until.UnixMilli())
			data.Plan.PaidUntilMs = &ms
		}
	}
	// El precio solo con su moneda.
	if plan.AmountCents != nil && plan.Currency != nil && len(*plan.Currency) == 3 && *plan.AmountCents < 1_000_000 {
		data.Plan.AmountCents, data.Plan.Currency = plan.AmountCents, plan.Currency
	}
	return data, true
}

// billingPortal pide a Polar, por nuestra función, el enlace de tarjeta,
// cancelación y recibos.
func (a *App) billingPortal() (ipc.ServicesReply, error) {
	var none ipc.ServicesReply
	_, now, err := a.cloudSession()
	if err != nil {
		return none, err
	}
	response, err := a.functionRequest("functions/v1/native-billing-portal", map[string]any{}, now, 8*time.Second)
	if err != nil {
		return none, err
	}
	if err := response.Success(); err != nil {
		return none, err
	}
	var body struct {
		URL string `json:"url"`
	}
	if response.JSON(&body) != nil {
		return none, services.ErrProtocol
	}
	host := map[string]string{"sandbox": "sandbox.polar.sh", "production": "polar.sh"}[services.BillingEnvironment]
	u, err := services.ParseURL(body.URL)
	if err != nil || host == "" || u.Scheme != "https" || u.Hostname() != host || u.User != nil || u.Port() != "" {
		return none, services.ErrProtocol
	}
	return ipc.ServicesReply{Result: ipc.ServicesReplyBillingPortal, URL: u.String()}, nil
}
