// Package app es el propietario único de red y persistencia de los servicios.
// Nunca decide derechos: eso es del núcleo.
package app

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"vantare/core/internal/ipc"
	"vantare/core/internal/license"
	"vantare/core/internal/services"
	"vantare/core/internal/services/account"
	"vantare/core/internal/services/bridge"
	"vantare/core/internal/services/browser"
	"vantare/core/internal/services/config"
	"vantare/core/internal/services/diagnostics"
	"vantare/core/internal/services/outcome"
	"vantare/core/internal/services/pilot"
	"vantare/core/internal/services/report"
	"vantare/core/internal/services/roadmap"
	"vantare/core/internal/services/triage"
)

// Clock da los segundos de pared.
type Clock func() (uint64, error)

// Now es el reloj del sistema.
func Now() (uint64, error) {
	seconds := time.Now().Unix()
	if seconds < 0 {
		return 0, services.ErrClock
	}
	return uint64(seconds), nil
}

// DefaultRoot es la carpeta de los almacenes.
func DefaultRoot() (string, error) {
	root, err := ipc.RootFromEnv()
	if err != nil {
		return "", services.ErrStorage
	}
	return root.Services(), nil
}

// App atiende una orden cada vez; no es segura entre goroutines.
type App struct {
	core          *ipc.CoreLink
	config        config.BuildConfig
	root          string
	http          *services.Http
	store         services.Store
	account       *account.Account
	roadmapStore  services.Store
	roadmap       *roadmap.Roadmap
	bridge        *bridge.Config
	dataSession   *bridge.Session
	reportStore   services.Store
	reports       *report.Reports
	triage        triage.Triage
	pilot         *pilot.Local
	pilotIdentity *account.Identity
	clock         Clock
	// openBrowser abre el navegador; las pruebas lo sustituyen.
	openBrowser func(url string) error
}

// New prepara los servicios sin abrir almacenes ni red.
func New(build config.BuildConfig, root string) *App { return WithClock(build, root, Now) }

// WithClock es New con el reloj dado.
func WithClock(build config.BuildConfig, root string, clock Clock) *App {
	retireLegacyLicenseFiles(build, root, clock)
	return &App{config: build, root: root, http: services.NewHTTP(), clock: clock, openBrowser: browser.Open}
}

// Close suelta almacenes, puerto de acceso y conexiones.
func (a *App) Close() {
	if a.account != nil {
		a.account.CancelLogin()
	}
	for _, store := range []services.Store{a.store, a.roadmapStore, a.reportStore} {
		if store != nil {
			store.Close()
		}
	}
	if a.pilot != nil {
		a.pilot.Close()
	}
	a.http.Close()
}

// ConfigureBridge fija el contrato público del puente; no llega por IPC.
func (a *App) ConfigureBridge(c *bridge.Config) error {
	if a.bridge != nil {
		return services.ErrConflict
	}
	if err := c.Validate(); err != nil {
		return err
	}
	a.bridge = c
	return nil
}

// AttachCore entrega el enlace privado con el núcleo.
func (a *App) AttachCore(link ipc.CoreLink) { a.core = &link }

func (a *App) open(context string) (services.Store, error) {
	store, err := license.OpenStore(a.root, context)
	if err != nil {
		return nil, err
	}
	return store, nil
}

func (a *App) channel() string {
	if a.config.Channel == "" {
		return "unknown"
	}
	return a.config.Channel
}

func (a *App) supabase(fallback string) string {
	if a.config.Supabase == nil {
		return fallback
	}
	return a.config.Supabase.String()
}

func (a *App) identity() *account.Identity {
	if a.account == nil {
		return nil
	}
	return a.account.Identity()
}

func policyMessage(policy ipc.Policy) string {
	if message, ok := outcome.PolicyMessage(policy); ok {
		return message
	}
	if policy.State.PermitsAccess() {
		return "Derechos verificados y guardados por el núcleo"
	}
	return "Puedes iniciar sesión o comprobar el acceso para recuperarlo."
}

func failure(message string) ipc.ServicesReply {
	return ipc.ServicesReply{Result: ipc.ServicesReplyError, Message: message}
}

func deviceLimit() ipc.ServicesReply {
	return ipc.ServicesReply{Result: ipc.ServicesReplyDeviceLimit, Message: services.ErrDeviceLimit.Error()}
}

func errorName(err error) string {
	var known services.Error
	if errors.As(err, &known) {
		return known.Name()
	}
	var core services.CoreError
	if errors.As(err, &core) {
		names := [...]string{"Timeout", "Disconnected", "Eof", "PeerGone", "Transport", "Unavailable",
			"UnknownLegacy", "Identity", "CommandNotAllowed", "Protocol", "Version", "InvalidCredential", "Rejected"}
		return "Core(" + names[core.Failure] + ")"
	}
	return "Storage"
}

func diagnosticOperation(command string) string {
	switch command {
	case ipc.ServicesCommandTriagePrepare:
		return "triage-prepare"
	case ipc.ServicesCommandTriageSend:
		return "triage-send"
	case ipc.ServicesCommandTestingRefresh, ipc.ServicesCommandTestingAnswer, ipc.ServicesCommandTestingContribute:
		return "participation"
	case ipc.ServicesCommandReportSend:
		return "report-send"
	}
	return "request"
}

// Handle atiende una orden y siempre responde.
func (a *App) Handle(command ipc.ServicesCommand) ipc.ServicesReply {
	name := command.Command
	if name == ipc.ServicesCommandAccountEmail {
		return a.emailAccount(&command.Action)
	}
	reportSend := name == ipc.ServicesCommandReportSend || name == ipc.ServicesCommandTriageSend
	accountAction := false
	switch name {
	case ipc.ServicesCommandAccountBegin, ipc.ServicesCommandAccountCancel, ipc.ServicesCommandAccountCopyLink,
		ipc.ServicesCommandAccountPoll, ipc.ServicesCommandAccountRenew, ipc.ServicesCommandAccountProfileRefresh,
		ipc.ServicesCommandLogout:
		accountAction = true
	}
	automatic := name == ipc.ServicesCommandLicenseRenewAutomatic
	renewing := automatic || name == ipc.ServicesCommandLicenseRenew
	login := name == ipc.ServicesCommandAccountBegin
	if login {
		fmt.Fprintln(os.Stderr, "account-login: begin")
	}
	reply, err := a.execute(command)
	if renewing {
		result := "Ok(())"
		if err != nil {
			result = "Err(" + errorName(err) + ")"
		}
		fmt.Fprintln(os.Stderr, "account-rights: renewal-result="+result)
	}
	if login && err != nil {
		fmt.Fprintln(os.Stderr, "account-login: failed "+errorName(err))
	}
	if name != ipc.ServicesCommandStatus && name != ipc.ServicesCommandProbe {
		if now, clockErr := a.clock(); clockErr == nil {
			a.triage.Record(now, err != nil, diagnosticOperation(name))
		}
	}
	if renewing && err != nil {
		return a.renewalFailure(err, automatic)
	}
	if err == nil {
		a.observeUsage(reply, reportSend)
		return reply
	}
	// Un 401 del envío invalida el bearer de datos aún vigente.
	if reportSend && errors.Is(err, services.ErrAuthentication) {
		a.dataSession = nil
	}
	switch {
	case accountAction && a.account != nil:
		return a.accountErrorReply(err, name == ipc.ServicesCommandAccountProfileRefresh)
	case errors.Is(err, services.ErrDeviceLimit):
		return deviceLimit()
	case reportSend && errors.Is(err, services.ErrDenied):
		return failure("Tu cuenta aún no está habilitada para enviar reportes. El borrador se conserva; solicita a Isaac el rol tester.")
	}
	return failure(err.Error())
}

func (a *App) observeUsage(reply ipc.ServicesReply, reportSend bool) {
	if reply.Result == ipc.ServicesReplyAccount && reply.SignedIn && !reply.Pending && reply.Error == nil && a.account != nil {
		if now, err := a.clock(); err == nil {
			if _, err := a.account.Bearer(now); err == nil {
				diagnostics.RecordOnce(diagnostics.Usage{Event: diagnostics.AccountSignedIn})
			}
		}
	}
	feature := ""
	switch {
	case reply.Result == ipc.ServicesReplyCheckout:
		feature = "checkout_opened"
	case reply.Result == ipc.ServicesReplyReportReceipt && reportSend:
		feature = "report_sent"
	}
	if feature != "" {
		diagnostics.Record(diagnostics.Usage{Event: diagnostics.FeatureUsed, Feature: feature})
	}
}

func (a *App) statusReply() ipc.ServicesReply {
	configured := a.config.NativeOAuth != nil
	message := "servicio no configurado"
	if configured {
		message = "servicio disponible"
	}
	return ipc.ServicesReply{Result: ipc.ServicesReplyStatus, AccountConfigured: configured, Message: message}
}

func (a *App) execute(command ipc.ServicesCommand) (ipc.ServicesReply, error) {
	var none ipc.ServicesReply
	switch command.Command {
	case ipc.ServicesCommandMailConsentGet, ipc.ServicesCommandMailConsentSet:
		return a.mailReply(command)
	case ipc.ServicesCommandPilotLoad, ipc.ServicesCommandPilotSave, ipc.ServicesCommandPilotSync:
		return a.pilotReply(command)
	case ipc.ServicesCommandStatus, ipc.ServicesCommandProbe:
		return a.statusReply(), nil
	case ipc.ServicesCommandShutdown:
		return ipc.ServicesReply{Result: ipc.ServicesReplyClosed}, nil
	case ipc.ServicesCommandReportPrepare, ipc.ServicesCommandReportSend:
		// Falla antes de abrir almacén o red; guardar el borrador sigue disponible.
		if a.bridge == nil {
			return none, services.ErrBridgeUnconfigured
		}
		return a.reportReply(command)
	case ipc.ServicesCommandDraftLoad, ipc.ServicesCommandDraftSave, ipc.ServicesCommandDraftDiscard,
		ipc.ServicesCommandReportCapture, ipc.ServicesCommandReportRemoveScreenshot, ipc.ServicesCommandReportRetryPrepare:
		return a.reportReply(command)
	case ipc.ServicesCommandCalendarRefresh:
		return a.calendarReply()
	case ipc.ServicesCommandRoadmapCached, ipc.ServicesCommandRoadmapRefresh:
		return a.roadmapReply(command.Command == ipc.ServicesCommandRoadmapRefresh)
	case ipc.ServicesCommandTestingRefresh, ipc.ServicesCommandTestingAnswer, ipc.ServicesCommandTestingCredit,
		ipc.ServicesCommandTestingNoticeRead, ipc.ServicesCommandTestingContribute:
		return a.testingReply(command)
	case ipc.ServicesCommandTriagePrepare, ipc.ServicesCommandTriageSend:
		return a.triageReply(command)
	case ipc.ServicesCommandPurchase:
		return a.purchaseReply(command.Product)
	case ipc.ServicesCommandCloudAccount:
		return a.cloudReply(a.cloudGet()), nil
	case ipc.ServicesCommandCloudAccountDelete:
		return a.cloudReply(a.cloudDelete(command.ConfirmEmail)), nil
	case ipc.ServicesCommandBillingPortal:
		return a.billingPortal()
	case ipc.ServicesCommandLicenseStatus, ipc.ServicesCommandLicenseRenew, ipc.ServicesCommandLicenseRenewAutomatic,
		ipc.ServicesCommandDeviceReset:
		return a.licenseReply(command.Command)
	case ipc.ServicesCommandLogout:
		return a.logoutReply()
	case ipc.ServicesCommandAccountCancel:
		return a.cancelAccountAttempt()
	case ipc.ServicesCommandAccountCopyLink:
		if a.account == nil {
			return none, services.ErrCanceled
		}
		link, err := a.account.LoginLink()
		if err != nil {
			return none, err
		}
		return ipc.ServicesReply{Result: ipc.ServicesReplyAccountLink, AccountLinkURL: ipc.LoginLink(link)}, nil
	case ipc.ServicesCommandAccountPoll:
		return a.pollAccount()
	case ipc.ServicesCommandAccountRenew:
		if err := a.ensureAccount(); err != nil {
			return none, err
		}
		now, err := a.clock()
		if err != nil {
			return none, err
		}
		if err := a.refreshOAuth(now, false); err != nil {
			return none, err
		}
		return a.accountReply(nil), nil
	case ipc.ServicesCommandAccountProfileRefresh:
		return a.profileRefresh()
	case ipc.ServicesCommandAccountBegin:
		if err := a.ensureAccount(); err != nil {
			return none, err
		}
		if err := beginLogin(a.account, a.openBrowser); err != nil {
			return none, err
		}
		return a.accountReply(nil), nil
	}
	return none, services.ErrProtocol
}

// retireLegacyLicenseFiles aparta por nombre las cachés de licencia antiguas,
// sin descifrarlas ni instalarlas. Un fallo no impide arrancar.
func retireLegacyLicenseFiles(build config.BuildConfig, root string, clock Clock) {
	a := &App{config: build, root: root}
	context := "license-v1|" + a.supabase("unconfigured") + "|" + a.channel()
	namespace := filepath.Join(root, services.ContentHash([]byte(context)))
	var present []string
	for _, name := range []string{"license-candidate", "license-transfer-pending"} {
		if _, err := os.Lstat(filepath.Join(namespace, name+".dpapi")); err == nil {
			present = append(present, name)
		}
	}
	if len(present) == 0 {
		return
	}
	incomplete := func() { fmt.Fprintln(os.Stderr, "license-retirement-incomplete") }
	store, err := a.open(context)
	if err != nil {
		incomplete()
		return
	}
	defer store.Close()
	now, _ := clock()
	for _, name := range present {
		if store.QuarantineDated(name, now*1000) != nil {
			incomplete()
		}
	}
}
