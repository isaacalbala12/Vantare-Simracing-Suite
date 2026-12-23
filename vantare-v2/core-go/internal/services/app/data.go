package app

import (
	"errors"
	"strings"
	"time"

	"vantare/core/internal/hubhost/strict"
	"vantare/core/internal/ipc"
	"vantare/core/internal/services"
	"vantare/core/internal/services/billing"
	"vantare/core/internal/services/calendar"
	"vantare/core/internal/services/participation"
	"vantare/core/internal/services/pilot"
	"vantare/core/internal/services/report"
	"vantare/core/internal/services/roadmap"
	"vantare/core/internal/services/triage"
)

// dataRequest abre (o reutiliza) la sesión de datos.
func (a *App) dataRequest() (uint64, error) {
	now, err := a.clock()
	if err != nil {
		return 0, err
	}
	return now, a.ensureData(now)
}

func (a *App) rpcChannel() (string, error) {
	if a.config.Channel == "" {
		return "", services.ErrUnconfigured
	}
	return report.RPCChannel(a.config.Channel), nil
}

func (a *App) purchaseReply(product ipc.BillingProduct) (ipc.ServicesReply, error) {
	var none ipc.ServicesReply
	now, err := a.clock()
	if err != nil {
		return none, err
	}
	if err := a.ensureOAuth(now, false); err != nil {
		return none, err
	}
	if a.store == nil {
		return none, services.ErrStorage
	}
	url, err := billing.Purchase(a.http, a.config, a.account, now, a.store, product, services.BillingEnvironment)
	if err != nil {
		return none, err
	}
	return ipc.ServicesReply{Result: ipc.ServicesReplyCheckout, URL: url}, nil
}

func (a *App) calendarReply() (ipc.ServicesReply, error) {
	var none ipc.ServicesReply
	backup, err := services.ParseURL(calendar.RaceControlURL)
	if err != nil {
		return none, services.ErrUnconfigured
	}
	now, err := a.clock()
	if err != nil {
		return none, err
	}
	schedule, fallback, err := calendar.Refresh(a.http, a.config, backup, time.Unix(int64(now), 0).UTC())
	if err != nil {
		return none, err
	}
	return ipc.ServicesReply{Result: ipc.ServicesReplyCalendar, Schedule: schedule, Fallback: fallback}, nil
}

func (a *App) roadmapReply(refresh bool) (ipc.ServicesReply, error) {
	var none ipc.ServicesReply
	base := a.config.Supabase
	if base == nil {
		return none, services.ErrUnconfigured
	}
	if a.roadmap == nil {
		store, err := a.open("roadmap-v1|" + base.String() + "|" + a.channel())
		if err != nil {
			return none, err
		}
		now, err := a.clock()
		var restored *roadmap.Roadmap
		if err == nil {
			restored, err = roadmap.Restore(store, now*1000)
		}
		if err != nil {
			store.Close()
			return none, err
		}
		a.roadmap, a.roadmapStore = restored, store
	}
	outcome := error(services.ErrOffline)
	if refresh {
		if a.config.AnonKey == "" {
			outcome = services.ErrUnconfigured
		} else {
			now, err := a.clock()
			if err != nil {
				return none, err
			}
			outcome = a.roadmap.Refresh(a.http, base, a.config.AnonKey, now, a.roadmapStore)
		}
	}
	reply := ipc.ServicesReply{
		Result: ipc.ServicesReplyRoadmap, Publication: a.roadmap.Publication(), FetchedAt: a.roadmap.FetchedAt(),
		Stale: outcome != nil, Message: "Publicación actualizada",
	}
	switch {
	case errors.Is(outcome, services.ErrOffline) && !refresh:
		reply.Message = "Última publicación guardada; puede actualizarla manualmente"
	case outcome != nil:
		reply.Message = outcome.Error()
	}
	return reply, nil
}

func (a *App) testingReply(command ipc.ServicesCommand) (ipc.ServicesReply, error) {
	var none ipc.ServicesReply
	now, err := a.dataRequest()
	if err != nil {
		return none, err
	}
	channel, err := a.rpcChannel()
	if err != nil {
		return none, err
	}
	data, err := participation.Execute(a.dataSession.Request(a.http, a.bridge, a.account, now), channel, command)
	if err != nil {
		return none, err
	}
	return ipc.ServicesReply{Result: ipc.ServicesReplyTesting, Data: data}, nil
}

func (a *App) triageReply(command ipc.ServicesCommand) (ipc.ServicesReply, error) {
	var none ipc.ServicesReply
	now, err := a.dataRequest()
	if err != nil {
		return none, err
	}
	channel, err := a.rpcChannel()
	if err != nil {
		return none, err
	}
	if command.Command == ipc.ServicesCommandTriagePrepare {
		preview, err := a.triage.Prepare(a.dataSession.AccountID(), channel, triage.Input{
			Title: command.Title, Body: command.Body, Selection: command.Selection, Consent: command.Consent,
		}, now)
		if err != nil {
			return none, err
		}
		return ipc.ServicesReply{Result: ipc.ServicesReplyTriagePreview, TriagePreviewPreview: preview}, nil
	}
	data, err := a.triage.Send(a.dataSession.Request(a.http, a.bridge, a.account, now), channel, command.PreviewID, now)
	if err != nil {
		return none, err
	}
	return ipc.ServicesReply{Result: ipc.ServicesReplyTesting, Data: data}, nil
}

func (a *App) ensureReports() error {
	if a.reports != nil {
		return nil
	}
	store, err := a.open("report-v1|" + a.supabase("unconfigured") + "|" + a.channel())
	if err != nil {
		return err
	}
	now, err := a.clock()
	var reports *report.Reports
	if err == nil {
		reports, err = report.Restore(store, now*1000)
	}
	if err != nil {
		store.Close()
		return err
	}
	a.reports, a.reportStore = reports, store
	return nil
}

func draftReply(draft *ipc.ReportDraft, message string) ipc.ServicesReply {
	reply := ipc.ServicesReply{Result: ipc.ServicesReplyDraft, Draft: draft, Message: message}
	if draft != nil {
		revision := report.DraftRevision(*draft)
		reply.DraftRevision = &revision
	}
	return reply
}

// staleDraft es el control de dos Hubs: la revisión esperada debe ser la actual.
func (a *App) staleDraft(expected *string) (*ipc.ServicesReply, error) {
	if expected != nil && (len(*expected) != 32 || strings.Trim(*expected, "0123456789abcdef") != "") {
		return nil, services.ErrProtocol
	}
	draft, err := report.LoadDraft(a.reportStore)
	if err != nil {
		return nil, err
	}
	var actual *string
	if draft != nil {
		revision := report.DraftRevision(*draft)
		actual = &revision
	}
	if (actual == nil) == (expected == nil) && (actual == nil || *actual == *expected) {
		return nil, nil
	}
	return &ipc.ServicesReply{Result: ipc.ServicesReplyDraftConflict, Draft: draft, Message: services.ErrConflict.Error()}, nil
}

func (a *App) draftCommand(command ipc.ServicesCommand) (ipc.ServicesReply, error) {
	var none ipc.ServicesReply
	store := a.reportStore
	switch command.Command {
	case ipc.ServicesCommandDraftLoad:
		draft, err := report.LoadDraft(store)
		if err != nil {
			return none, err
		}
		return draftReply(draft, "Borrador local; no se ha enviado"), nil
	case ipc.ServicesCommandDraftSave:
		if conflict, err := a.staleDraft(command.DraftSaveExpectedRevision); err != nil || conflict != nil {
			return deref(conflict), err
		}
		a.reports.CancelPreview()
		draft, err := report.SaveDraft(store, command.Fields)
		if err != nil {
			return none, err
		}
		return draftReply(&draft, "Borrador protegido guardado; no se ha enviado"), nil
	case ipc.ServicesCommandDraftDiscard:
		if conflict, err := a.staleDraft(command.DraftDiscardExpectedRevision); err != nil || conflict != nil {
			return deref(conflict), err
		}
		a.reports.CancelPreview()
		for _, name := range []string{"report-draft", "report-images"} {
			if err := store.Remove(name); err != nil {
				return none, err
			}
		}
		return draftReply(nil, "Borrador eliminado; cualquier intento previo sigue pendiente de revisión"), nil
	case ipc.ServicesCommandReportCapture:
		// La captura está desactivada (report.ScreenshotsAvailable).
		return none, services.ErrEvidencePending
	}
	a.reports.CancelPreview()
	if _, err := report.SaveDraft(store, command.Fields); err != nil {
		return none, err
	}
	draft, err := report.RemoveImage(store, command.ID)
	if err != nil {
		return none, err
	}
	return draftReply(&draft, "Revisa la captura antes de consentir el envío. Puedes quitarla; todavía no se ha subido."), nil
}

func deref(reply *ipc.ServicesReply) ipc.ServicesReply {
	if reply == nil {
		return ipc.ServicesReply{}
	}
	return *reply
}

func (a *App) reportReply(command ipc.ServicesCommand) (ipc.ServicesReply, error) {
	var none ipc.ServicesReply
	if err := a.ensureReports(); err != nil {
		return none, err
	}
	switch command.Command {
	case ipc.ServicesCommandDraftLoad, ipc.ServicesCommandDraftSave, ipc.ServicesCommandDraftDiscard,
		ipc.ServicesCommandReportCapture, ipc.ServicesCommandReportRemoveScreenshot:
		return a.draftCommand(command)
	case ipc.ServicesCommandReportRetryPrepare:
		if receipt := a.reports.Receipt(); receipt != nil {
			state, err := a.reports.ConfirmedState(a.reportStore)
			if err != nil {
				state = ipc.DraftStateCleanupPending
			}
			return ipc.ServicesReply{Result: ipc.ServicesReplyReportReceipt, Receipt: *receipt, DraftState: state}, nil
		}
	}
	now, err := a.dataRequest()
	if err != nil {
		return none, err
	}
	request := a.dataSession.Request(a.http, a.bridge, a.account, now)
	var preview ipc.ReportPreview
	switch command.Command {
	case ipc.ServicesCommandReportPrepare:
		draft, err := report.LoadDraft(a.reportStore)
		if err != nil {
			return none, err
		}
		if draft == nil {
			return none, services.ErrNotFound
		}
		if a.config.Channel == "" {
			return none, services.ErrUnconfigured
		}
		environment, err := report.LocalEnvironment(a.config.Channel)
		if err != nil {
			return none, err
		}
		images, err := report.LoadImages(a.reportStore, *draft)
		if err != nil {
			return none, err
		}
		if preview, err = a.reports.Prepare(request, *draft, environment, images); err != nil {
			return none, err
		}
	case ipc.ServicesCommandReportRetryPrepare:
		channel, err := a.rpcChannel()
		if err != nil {
			return none, err
		}
		if preview, err = a.reports.PrepareRetry(request, channel); err != nil {
			return none, err
		}
	case ipc.ServicesCommandReportSend:
		receipt, state, err := a.reports.Send(request, command.PreviewID, a.reportStore)
		if err != nil {
			return none, err
		}
		return ipc.ServicesReply{Result: ipc.ServicesReplyReportReceipt, Receipt: receipt, DraftState: state}, nil
	default:
		return none, services.ErrProtocol
	}
	return ipc.ServicesReply{Result: ipc.ServicesReplyReportPreview, Preview: preview}, nil
}

// El perfil vive solo en este PC (#1612): la sincronización está desactivada y
// ninguna orden de perfil descubre ni renueva OAuth.
func (a *App) pilotReply(command ipc.ServicesCommand) (ipc.ServicesReply, error) {
	var none ipc.ServicesReply
	identity := a.identity()
	changed := (identity == nil) != (a.pilotIdentity == nil) || identity != nil && *identity != *a.pilotIdentity
	if a.pilot == nil || changed {
		// Libera el escritor anterior antes de abrir otro namespace.
		if a.pilot != nil {
			a.pilot.Close()
			a.pilot = nil
		}
		var issuer, subject string
		if identity != nil {
			issuer, subject = identity.Issuer, identity.Subject
		}
		context, err := pilot.Context(issuer, subject)
		if err != nil {
			return none, err
		}
		store, err := a.open(context)
		if err != nil {
			return none, err
		}
		local, err := pilot.Open(store)
		if err != nil {
			return none, err
		}
		a.pilot, a.pilotIdentity = local, identity
	}
	if command.Command == ipc.ServicesCommandPilotSave {
		if err := a.pilot.Save(command.Profile, command.ExpectedRevision); err != nil {
			return none, err
		}
	}
	state := a.pilot.State()
	message := "Perfil cargado en este equipo; solo tú puedes verlo"
	switch {
	case state.Revision == 0:
		message = "Aún no tienes un perfil guardado. Completa tus datos y pulsa Guardar perfil."
	case command.Command == ipc.ServicesCommandPilotSave:
		message = "Perfil guardado en este equipo; solo tú puedes verlo"
	}
	return ipc.ServicesReply{Result: ipc.ServicesReplyPilot, State: state, Message: message}, nil
}

type mailAck struct {
	Version  uint32  `json:"version"`
	OK       bool    `json:"ok"`
	Consent  bool    `json:"consent"`
	Locale   *string `json:"locale"`
	Revision uint64  `json:"revision"`
}

// mailConsent: el permiso de correo solo vale con ACK remoto; nunca se guarda local.
func mailConsent(h *services.Http, build *App, token string, command ipc.ServicesCommand) (ipc.ServicesReply, error) {
	var none ipc.ServicesReply
	var body any = map[string]any{"version": 1, "action": "get"}
	set := command.Command == ipc.ServicesCommandMailConsentSet
	if set {
		body = map[string]any{"version": 1, "action": "set", "consent": command.Consent, "locale": "es", "source": command.Source}
	}
	if build.config.Supabase == nil {
		return none, services.ErrUnconfigured
	}
	u, err := services.Join(build.config.Supabase, "functions/v1/native-mail-consent")
	if err != nil {
		return none, err
	}
	response, err := h.PostJSON(u, body, token, "")
	if err != nil {
		return none, err
	}
	switch response.Status {
	case 403:
		var rejected map[string]any
		if err := response.JSON(&rejected); err != nil {
			return none, err
		}
		if rejected["error"] == "verified_email_required" {
			return none, services.ErrMailVerificationRequired
		}
		return none, services.ErrDenied
	case 409:
		return none, services.ErrMailErasurePending
	case 429:
		return none, services.ErrRateLimited
	}
	if err := response.Success(); err != nil {
		return none, err
	}
	var ack mailAck
	if strict.Unmarshal(response.Body, &ack) != nil || ack.Version != 1 || !ack.OK ||
		ack.Locale != nil && *ack.Locale != "es" && *ack.Locale != "en" && *ack.Locale != "it" && *ack.Locale != "pt-BR" ||
		set && command.Consent != ack.Consent {
		return none, services.ErrProtocol
	}
	return ipc.ServicesReply{Result: ipc.ServicesReplyMailConsent, Consent: ack.Consent, Locale: ack.Locale, Revision: ack.Revision}, nil
}

func (a *App) mailReply(command ipc.ServicesCommand) (ipc.ServicesReply, error) {
	var none ipc.ServicesReply
	now, err := Now()
	if err != nil {
		return none, err
	}
	if err := a.ensureOAuth(now, false); err != nil {
		return none, err
	}
	bearer, err := a.account.Bearer(now)
	var reply ipc.ServicesReply
	if err == nil {
		reply, err = mailConsent(a.http, a, bearer, command)
	}
	if errors.Is(err, services.ErrAuthentication) {
		return a.logoutReply()
	}
	return reply, err
}
