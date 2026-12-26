package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"vantare/core/internal/ipc"
	"vantare/core/internal/services"
	"vantare/core/internal/services/account"
	"vantare/core/internal/services/diagnostics"
	"vantare/core/internal/services/outcome"
)

// beginLogin abre el navegador; si no puede, deja la URL para copiarla.
func beginLogin(a *account.Account, open func(string) error) error {
	u, err := a.BeginLogin()
	if err != nil {
		return err
	}
	fmt.Fprintln(os.Stderr, "account-login: browser-request")
	if err := open(u.String()); err != nil {
		if offer := a.OfferLoginLink(u); offer != nil {
			return offer
		}
		return err
	}
	fmt.Fprintln(os.Stderr, "account-login: browser-accepted; awaiting-callback")
	return nil
}

func (a *App) openAccountStore() (services.Store, error) {
	build := a.config.NativeOAuth
	if build == nil {
		return nil, services.ErrUnconfigured
	}
	return a.open(fmt.Sprintf("v1|%s|%s|%s|%s", build.Issuer, build.ClientID, a.channel(), a.supabase("")))
}

func (a *App) ensureAccount() error {
	if a.account != nil {
		return nil
	}
	build := a.config.NativeOAuth
	if build == nil {
		return services.ErrUnconfigured
	}
	store := a.store
	if store == nil {
		var err error
		if store, err = a.openAccountStore(); err != nil {
			return err
		}
		a.store = store
	}
	now, err := a.clock()
	if err != nil {
		return err
	}
	at := now * 1000
	var oauth account.OAuth
	found, err := services.Recover(store, "oauth-metadata", at, &oauth, func() bool {
		return oauth.Matches(build.Issuer, build.ClientID, build.RedirectURI)
	})
	if err != nil {
		return err
	}
	if !found {
		discovered, err := account.Discover(a.http, build.Issuer, build.ClientID, build.RedirectURI)
		if err != nil {
			return err
		}
		if err := store.Save("oauth-metadata", discovered); err != nil {
			return err
		}
		oauth = *discovered
	}
	restored, err := account.RestoreAt(oauth, store, at)
	if err != nil {
		return err
	}
	a.account = restored
	return nil
}

// revoke pide el ACK del núcleo antes de anunciar o guardar nada.
func (a *App) revoke(action outcome.Revocation) error {
	if !outcome.Action(action).Revoke {
		return nil
	}
	_, err := a.coreCommand(ipc.ControlCommandInvalidate, "")
	return err
}

// adopt guarda un canje. Otra identidad no hereda la autoridad anterior, y sin
// identidad restaurada tampoco se sabe de quién era: se revoca antes.
func (a *App) adopt(completion *account.Completion) error {
	if old := a.identity(); old == nil || *old != completion.Identity() {
		a.triage.Cancel()
		if err := a.revoke(outcome.IdentityChange); err != nil {
			return err
		}
	}
	if a.store == nil {
		return services.ErrStorage
	}
	return a.account.Complete(completion, a.store)
}

func (a *App) pollAccount() (ipc.ServicesReply, error) {
	var none ipc.ServicesReply
	if err := a.ensureAccount(); err != nil {
		return none, err
	}
	if a.account.EmailPending() {
		return a.emailAccount(nil), nil
	}
	if a.account.LoginPending() {
		ticket, err := a.account.PollLogin()
		if err != nil {
			return none, err
		}
		if ticket != nil {
			now, err := a.clock()
			if err != nil {
				return none, err
			}
			completion, err := ticket.Run(a.http, now)
			if err != nil {
				return none, err
			}
			if err := a.adopt(completion); err != nil {
				return none, err
			}
		}
	}
	return a.accountReply(nil), nil
}

func (a *App) emailAccount(action *ipc.EmailAction) ipc.ServicesReply {
	reply, err := a.emailStep(action)
	if err == nil {
		return reply
	}
	if a.account == nil {
		text := err.Error()
		return ipc.ServicesReply{Result: ipc.ServicesReplyEmail, Stage: ipc.EmailStageForm, Message: text, Error: &text}
	}
	now, _ := a.clock()
	return a.account.EmailReply(now, err)
}

func (a *App) emailStep(action *ipc.EmailAction) (ipc.ServicesReply, error) {
	var none ipc.ServicesReply
	if err := a.ensureAccount(); err != nil {
		return none, err
	}
	now, err := a.clock()
	if err != nil {
		return none, err
	}
	var ticket *account.Exchange
	if action != nil {
		if ticket, err = a.account.EmailAction(a.http, *action, now); err != nil {
			return none, err
		}
	}
	// Cancel deja el formulario sin acceso ni canje pendiente.
	if !a.account.EmailPending() {
		return a.account.EmailReply(now, nil), nil
	}
	completion, err := a.account.ExchangeEmail(a.http, ticket, now)
	if err != nil {
		return none, err
	}
	if completion == nil {
		return a.account.EmailReply(now, nil), nil
	}
	if err := a.adopt(completion); err != nil {
		return none, err
	}
	diagnostics.RecordOnce(diagnostics.Usage{Event: diagnostics.AccountSignedIn})
	return a.accountReply(nil), nil
}

func (a *App) accountReply(err error) ipc.ServicesReply {
	account := a.account
	pending := account.LoginPending()
	_, linkErr := account.LoginLink()
	copyLink := linkErr == nil
	if err == nil && copyLink {
		err = services.ErrBrowserUnavailable
	}
	if err == nil && account.NeedsSignIn() && !pending {
		err = services.ErrAuthentication
	}
	reply := ipc.ServicesReply{
		Result: ipc.ServicesReplyAccount, AccountSession: account.Session(), CopyLink: copyLink,
		SignedIn: account.Identity() != nil && !account.NeedsSignIn(), Profile: account.Profile(),
		ExpiresAt: account.ExpiresAt(), Pending: pending,
	}
	if err != nil {
		text := err.Error()
		reply.Error = &text
	}
	switch {
	case account.NeedsSignIn() && !pending:
		reply.Message = "Vuelve a iniciar sesión para usar los servicios de tu cuenta."
	case err != nil:
		reply.Message = err.Error()
	case pending:
		reply.Message = "Complete el inicio de sesión en el navegador"
	case account.Identity() != nil:
		reply.Message = "Sesión iniciada en este dispositivo"
	default:
		reply.Message = "Sesión cerrada en este dispositivo"
	}
	return reply
}

func (a *App) accountErrorReply(err error, profileRefresh bool) ipc.ServicesReply {
	reply := a.accountReply(err)
	if profileRefresh && a.account.Identity() != nil && !a.account.NeedsSignIn() {
		reply.Message = "No se pudo actualizar el perfil; la sesión sigue abierta."
	}
	return reply
}

func (a *App) cancelAccountAttempt() (ipc.ServicesReply, error) {
	if err := a.ensureAccount(); err != nil {
		return ipc.ServicesReply{}, err
	}
	a.account.EndEmailSession(a.http)
	a.account.CancelLogin()
	return a.accountReply(nil), nil
}

// profileRefresh no tiene autoridad para revocar licencia ni cerrar la sesión.
func (a *App) profileRefresh() (ipc.ServicesReply, error) {
	var none ipc.ServicesReply
	now, err := a.clock()
	if err != nil {
		return none, err
	}
	if err := a.ensureOAuth(now, true); err != nil {
		return none, err
	}
	if a.store == nil {
		return none, services.ErrStorage
	}
	if err := a.account.RefreshProfile(a.http, now, a.store); err != nil {
		return none, err
	}
	return a.accountReply(nil), nil
}

func (a *App) logoutReply() (ipc.ServicesReply, error) {
	var none ipc.ServicesReply
	// Invalida primero: ni la limpieza ni la interfaz anuncian éxito antes del ACK.
	if err := a.revoke(outcome.Logout); err != nil {
		return none, err
	}
	a.dataSession = nil
	a.triage.Cancel()
	if a.reports != nil {
		a.reports.CancelPreview()
	}
	if a.config.NativeOAuth != nil {
		// Salir no exige descubrimiento ni descifrar la sesión antigua.
		if a.store == nil {
			store, err := a.openAccountStore()
			if err != nil {
				return none, err
			}
			a.store = store
		}
		now, _ := a.clock()
		var saved json.RawMessage
		if _, err := services.Recover(a.store, "account", now*1000, &saved, nil); err != nil {
			fmt.Fprintln(os.Stderr, "account-logout: account-quarantine="+errorName(err))
		}
		var oauth account.OAuth
		if _, err := services.Recover(a.store, "oauth-metadata", now*1000, &oauth, nil); err != nil {
			fmt.Fprintln(os.Stderr, "account-logout: metadata-quarantine="+errorName(err))
		}
		var err error
		if a.account != nil {
			a.account.EndEmailSession(a.http)
			err = a.account.Logout(a.store)
		} else {
			err = account.ClearSaved(a.store)
		}
		if err != nil {
			return none, err
		}
	}
	return ipc.ServicesReply{
		Result: ipc.ServicesReplyAccount, AccountSession: ipc.AccountSessionSignedOut,
		Message: "Sesión cerrada y derechos locales revocados",
	}, nil
}

func (a *App) ensureData(now uint64) error {
	if a.bridge == nil {
		return services.ErrBridgeUnconfigured
	}
	if err := a.ensureOAuth(now, false); err != nil {
		return err
	}
	if a.dataSession == nil || !a.dataSession.Valid(a.account, now) {
		session, err := a.bridge.Open(a.http, a.account, now)
		if err != nil {
			return err
		}
		a.dataSession = session
	}
	return nil
}

// ensureOAuth renueva la sesión un minuto antes de que caduque.
func (a *App) ensureOAuth(now uint64, automatic bool) error {
	if err := a.ensureAccount(); err != nil {
		return err
	}
	if a.account.NeedsSignIn() {
		return services.ErrAuthentication
	}
	if expires := a.account.ExpiresAt(); expires != nil && *expires <= now+60 {
		return a.refreshOAuth(now, automatic)
	}
	return nil
}

func (a *App) refreshOAuth(now uint64, automatic bool) error {
	// Un refresh rechazado exige nueva entrada, sin invalidar derechos firmados.
	if a.core == nil {
		return services.ErrUnconfigured
	}
	if a.account == nil {
		return services.ErrAuthentication
	}
	exchange, err := a.account.Refresh()
	if err != nil {
		return err
	}
	completion, err := exchange.Run(a.http, now)
	if err != nil {
		if observed := a.observeSessionError(err, outcome.OAuth(automatic)); observed != nil {
			return observed
		}
		return err
	}
	if a.store == nil {
		return services.ErrStorage
	}
	return a.account.Complete(completion, a.store)
}

func (a *App) observeSessionError(err error, origin outcome.Origin) error {
	if !outcome.Failure(err, origin).NeedsSignIn {
		return nil
	}
	a.dataSession = nil
	if a.identity() == nil {
		return nil
	}
	if a.store == nil {
		return services.ErrStorage
	}
	return a.account.RequireSignIn(a.store)
}

// renewalFailure decide si el planificador debe frenar o reintentar.
func (a *App) renewalFailure(err error, automatic bool) ipc.ServicesReply {
	if !automatic && a.account != nil && a.account.NeedsSignIn() {
		return a.accountReply(err)
	}
	class := outcome.Failure(err, outcome.Renewal(automatic))
	// Sin identidad no hubo petición remota: conserva el error local tras salir.
	if automatic || a.identity() != nil && class.Renewal == ipc.RenewalOutcomeDefinitive {
		return licenseFailure(err, class.Renewal)
	}
	return failure(err.Error())
}

func licenseFailure(err error, renewal ipc.RenewalOutcome) ipc.ServicesReply {
	// El límite de dispositivos conserva su salida accionable.
	if errors.Is(err, services.ErrDeviceLimit) {
		return deviceLimit()
	}
	message := err.Error()
	if errors.Is(err, services.ErrVersion) {
		message = "Actualiza la app para verificar la nueva licencia."
	}
	return ipc.ServicesReply{Result: ipc.ServicesReplyLicenseFailure, Outcome: renewal, Message: message}
}
