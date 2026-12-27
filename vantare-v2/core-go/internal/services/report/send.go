package report

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"vantare/core/internal/hubhost/strict"
	"vantare/core/internal/ipc"
	"vantare/core/internal/jsonx"
	"vantare/core/internal/license"
	"vantare/core/internal/services"
	"vantare/core/internal/services/account"
	"vantare/core/internal/services/bridge"
	"vantare/core/internal/services/reportv2"
	"vantare/core/internal/services/triage"
)

const consentLifetime = 3 * time.Minute

// Environment son los metadatos visibles en la vista previa.
type Environment struct {
	Channel, AppVersion, OSVersion string
	Installation                   *string
}

// RPCChannel: la beta usa la membresía de testers del contrato.
func RPCChannel(channel string) string {
	if channel == "beta" {
		return "testers"
	}
	return channel
}

// Orden y nombres del contrato; la huella del intento depende de ellos.
type submission struct {
	ContractVersion   string  `json:"p_contract_version"`
	Channel           string  `json:"p_channel"`
	ActionText        string  `json:"p_action_text"`
	ExpectedText      string  `json:"p_expected_text"`
	ObservedText      string  `json:"p_observed_text"`
	ContextText       string  `json:"p_context_text"`
	AppVersion        string  `json:"p_app_version"`
	OSFamily          string  `json:"p_os_family"`
	OSVersion         string  `json:"p_os_version"`
	Module            string  `json:"p_module"`
	IncludeDiagnostic bool    `json:"p_include_diagnostic"`
	IncludeLogs       bool    `json:"p_include_logs"`
	DiagnosticPayload *string `json:"p_diagnostic_payload"`
	DiagnosticDigest  *string `json:"p_diagnostic_digest"`
	IdempotencyKey    string  `json:"p_idempotency_key"`
	// Vacío en los intentos anteriores a que se enviara.
	Kind string `json:"p_kind,omitempty" strict:"default"`
}

const (
	osFamily = "windows"
	// Lo que mandaban los clientes anteriores en lugar del texto.
	actionFixed = "Informe estructurado"
	reviewFixed = "Revisión humana pendiente"
)

// kindOf lee el tipo elegido, que el borrador guarda al principio del contexto;
// del resto del texto no sale nada.
func kindOf(context string) string {
	switch {
	case strings.HasPrefix(context, "Tipo: Algo falla\n"):
		return "bug"
	case strings.HasPrefix(context, "Tipo: Sugerencia\n"):
		return "idea"
	}
	return ""
}

// newSubmission lleva lo que ha escrito el tester en ActionText (título) y
// ObservedText (cuerpo). Va solo a nuestro servidor.
func newSubmission(draft ipc.ReportDraft, env Environment) (submission, error) {
	var none submission
	if err := draftValid(draft, true); err != nil {
		return none, err
	}
	if !env.valid() {
		return none, services.ErrDenied
	}
	title, body, err := sentText(draft.Fields)
	if err != nil {
		return none, err
	}
	return submission{
		ContractVersion: "testing-center.v1", Channel: env.Channel, ActionText: title,
		ObservedText: body, AppVersion: env.AppVersion, OSFamily: osFamily,
		OSVersion: env.OSVersion, Module: draft.Fields.Module, IdempotencyKey: draft.IdempotencyKey,
		Kind: kindOf(draft.Fields.ContextText),
	}, nil
}

func (e Environment) valid() bool {
	return (e.Channel == "nightly" || e.Channel == "testers") && e.AppVersion != "" && len(e.AppVersion) <= 32 &&
		e.OSVersion != "" && len(e.OSVersion) <= 64
}

// withoutText reconoce un intento guardado por un cliente anterior.
func (s *submission) withoutText() bool {
	return s.ActionText == actionFixed && s.ExpectedText == reviewFixed && s.ObservedText == reviewFixed
}

func (s *submission) valid() bool {
	if s.ContractVersion != "testing-center.v1" || s.OSFamily != osFamily || s.IncludeDiagnostic || s.IncludeLogs ||
		s.DiagnosticPayload != nil || s.DiagnosticDigest != nil || s.ContextText != "" ||
		!s.withoutText() && (s.ExpectedText != "" || !textFits(s.ActionText, s.ObservedText)) ||
		!slices.Contains([]string{"", "bug", "idea"}, s.Kind) {
		return false
	}
	return hexID(s.IdempotencyKey, "draft_") && slices.Contains(modules, s.Module) &&
		Environment{Channel: s.Channel, AppVersion: s.AppVersion, OSVersion: s.OSVersion}.valid()
}

// metadata son los datos del informe que salen, los mismos con y sin registro.
func (s *submission) metadata() map[string]string {
	out := map[string]string{"app_version": s.AppVersion, "os_family": s.OSFamily, "os_version": s.OSVersion, "module": s.Module}
	if s.Kind != "" {
		out["kind"] = s.Kind
	}
	return out
}

func hashOf(value any) (string, error) {
	data, err := jsonx.Marshal(value)
	if err != nil {
		return "", services.ErrProtocol
	}
	return services.ContentHash(data), nil
}

const (
	inFlight  = "InFlight"
	uncertain = "Uncertain"
	rejected  = "Rejected"
	confirmed = "Confirmed"
)

type phase struct {
	State   string             `json:"state"`
	Receipt *ipc.ReportReceipt `json:"receipt,omitempty"`
}

type attempt struct {
	Version      uint8            `json:"version"`
	Identity     account.Identity `json:"identity"`
	AccountID    string           `json:"account_id"`
	Payload      submission       `json:"payload"`
	Phase        phase            `json:"phase"`
	Images       []Screenshot     `json:"images" strict:"default"`
	Installation *string          `json:"installation"`
	// Log viaja en el mismo envío; se guarda para que un reintento sea idéntico.
	Log *ipc.TriagePacket `json:"log,omitempty"`
}

func (a *attempt) valid() bool {
	switch a.Phase.State {
	case confirmed:
		if a.Phase.Receipt == nil || !validReceipt(a.Phase.Receipt) {
			return false
		}
	case inFlight, uncertain, rejected:
		if a.Phase.Receipt != nil || !a.Payload.valid() || a.Log != nil && !validLog(a.Log) {
			return false
		}
	default:
		return false
	}
	return a.Version == 1 && license.UUID(a.AccountID) && validateImages(a.Images) == nil
}

func validLog(p *ipc.TriagePacket) bool {
	return reportv2.ValidID(p.ID) && p.Title == triage.LocalText && p.Body == triage.LocalText &&
		!slices.ContainsFunc(p.Attachments, func(a ipc.TriageAttachment) bool {
			return a.Sha256 != services.ContentHash([]byte(a.Content))
		})
}

func (a *attempt) digest() (string, error) {
	if a.Log != nil {
		return hashOf([]any{a.Payload, a.Log})
	}
	if len(a.Images) == 0 {
		return hashOf(a.Payload)
	}
	var digests []string
	for i := range a.Images {
		data, err := a.Images[i].bytes()
		if err != nil {
			return "", err
		}
		digests = append(digests, services.ContentHash(data))
	}
	return hashOf([]any{a.Payload, digests})
}

type consent struct {
	preview     ipc.ReportPreview
	generation  uint64
	deadline    time.Time
	attempt     attempt
	draftDigest string
}

// Reports guarda el último intento y el consentimiento vivo.
type Reports struct {
	attempt *attempt
	consent *consent
}

func saveAttempt(store services.Store, a attempt) error {
	if a.Images == nil {
		a.Images = []Screenshot{}
	}
	return store.Save("report-attempt", a)
}

// Restore recupera el intento; no envía nada.
func Restore(store services.Store, atMillis uint64) (*Reports, error) {
	var a attempt
	found, err := services.Recover(store, "report-attempt", atMillis, &a, a.valid)
	if err != nil {
		return nil, err
	}
	r := &Reports{}
	if found {
		if a.Phase.State == confirmed && len(a.Images) > 0 {
			cleaned := a
			cleaned.Images = nil
			if saveAttempt(store, cleaned) == nil {
				a = cleaned
			}
		}
		r.attempt = &a
	}
	_, _ = r.ConfirmedState(store)
	return r, nil
}

// CancelPreview retira el consentimiento.
func (r *Reports) CancelPreview() { r.consent = nil }

func (r *Reports) owns(a *attempt, request *bridge.Request) bool {
	identity, _ := request.Binding()
	return a.AccountID == request.AccountID() && a.Identity == identity
}

// Collect recoge el registro que acompaña al informe, medido dentro de su envío.
type Collect func(triage.Body) (ipc.TriagePacket, error)

// Prepare construye la vista previa exacta de lo que se enviaría; collect es nil
// si el tester no adjunta el registro.
func (r *Reports) Prepare(request *bridge.Request, draft ipc.ReportDraft, env Environment, images []Screenshot, collect Collect) (ipc.ReportPreview, error) {
	var none ipc.ReportPreview
	if err := request.Check(); err != nil {
		return none, err
	}
	if !ScreenshotsAvailable && (len(images) > 0 || len(draft.Screenshots) > 0) {
		return none, services.ErrEvidencePending
	}
	draftDigest, err := hashOf(normalize(draft))
	if err != nil {
		return none, err
	}
	payload, err := newSubmission(draft, env)
	if err != nil {
		return none, err
	}
	identity, _ := request.Binding()
	candidate := attempt{Version: 1, Identity: identity, AccountID: request.AccountID(), Payload: payload,
		Phase: phase{State: inFlight}, Installation: env.Installation}
	if a := r.attempt; a != nil {
		// Un rechazo definitivo permite corregir; un resultado incierto conserva
		// exactamente lo que pudo llegar al servidor.
		if a.Phase.State != confirmed && a.Phase.State != rejected {
			if !r.owns(a, request) {
				return none, services.ErrAuthentication
			}
			// El registro cambia en cada recogida: se revisa el que pudo llegar.
			if a.Payload.IdempotencyKey == payload.IdempotencyKey && (a.Log != nil || collect != nil) {
				return r.PrepareRetry(request, env.Channel)
			}
			if len(a.Images) == 0 {
				before, err1 := a.digest()
				after, err2 := candidate.digest()
				if err1 != nil || err2 != nil || before != after {
					return none, services.ErrConflict
				}
			}
		}
		if a.Phase.State == confirmed && a.Payload.IdempotencyKey == payload.IdempotencyKey {
			return none, services.ErrConflict
		}
	}
	if collect != nil {
		log, err := collect(func(p *ipc.TriagePacket) (ipc.ReportV2, error) {
			return payload.withLog(p)
		})
		if err != nil {
			return none, err
		}
		candidate.Log = &log
	}
	return r.preview(request, candidate, false, draftDigest)
}

// PrepareRetry repite el intento guardado sin cambiarlo.
func (r *Reports) PrepareRetry(request *bridge.Request, channel string) (ipc.ReportPreview, error) {
	var none ipc.ReportPreview
	if err := request.Check(); err != nil {
		return none, err
	}
	a := r.attempt
	switch {
	case a == nil:
		return none, services.ErrNotFound
	case a.Phase.State == confirmed:
		return none, services.ErrConflict
	case !r.owns(a, request) || a.Payload.Channel != channel:
		return none, services.ErrAuthentication
	case !ScreenshotsAvailable && len(a.Images) > 0:
		return none, services.ErrEvidencePending
	}
	return r.preview(request, *a, true, "")
}

func (r *Reports) preview(request *bridge.Request, a attempt, retry bool, draftDigest string) (ipc.ReportPreview, error) {
	var none ipc.ReportPreview
	id, err := services.RandomID()
	if err != nil {
		return none, err
	}
	digest, err := a.digest()
	if err != nil {
		return none, err
	}
	// serde_json::to_string_pretty.
	var text bytes.Buffer
	compact, err := jsonx.Marshal(a.Payload)
	if err != nil || json.Indent(&text, compact, "", "  ") != nil {
		return none, services.ErrProtocol
	}
	preview := ipc.ReportPreview{ID: id, Digest: digest, Payload: text.String(), AccountID: a.AccountID,
		Channel: a.Payload.Channel, Retry: retry, Screenshots: []ipc.ScreenshotPreview{}}
	if a.Log != nil {
		preview.Log = &ipc.TriagePreview{ID: id, Channel: a.Payload.Channel, Packet: *a.Log}
	}
	_, generation := request.Binding()
	r.consent = &consent{preview, generation, time.Now().Add(consentLifetime), a, draftDigest}
	return preview, nil
}

// Send solo se llama tras el consentimiento explícito sobre esa vista previa.
func (r *Reports) Send(request *bridge.Request, previewID string, store services.Store) (ipc.ReportReceipt, ipc.DraftState, error) {
	var none ipc.ReportReceipt
	fail := func(err error) (ipc.ReportReceipt, ipc.DraftState, error) { return none, "", err }
	if err := request.Check(); err != nil {
		return fail(err)
	}
	c := r.consent
	r.consent = nil
	if c == nil {
		return fail(services.ErrCanceled)
	}
	_, generation := request.Binding()
	if c.preview.ID != previewID || !time.Now().Before(c.deadline) || c.generation != generation || !r.owns(&c.attempt, request) {
		return fail(services.ErrCanceled)
	}
	if !c.preview.Retry {
		if err := unchanged(store, c); err != nil {
			return fail(err)
		}
	}
	a := c.attempt
	a.Phase = phase{State: inFlight}
	// Antes del HTTP: una caída queda como incierto.
	if err := saveAttempt(store, a); err != nil {
		return fail(err)
	}
	r.attempt = &a
	receipt, err := submit(request, &a)
	if err != nil {
		next := a
		next.Phase = phase{State: uncertain}
		for _, definitive := range []services.Error{services.ErrAuthentication, services.ErrDenied, services.ErrTooLarge,
			services.ErrProtocol, services.ErrConflict, services.ErrEvidencePending} {
			if errors.Is(err, definitive) {
				next.Phase.State = rejected
			}
		}
		if saveErr := saveAttempt(store, next); saveErr != nil {
			return fail(saveErr)
		}
		r.attempt = &next
		return fail(err)
	}
	done := a
	done.Phase, done.Images, done.Log = phase{confirmed, &receipt}, nil, nil
	done.Payload.ActionText, done.Payload.ObservedText = "", "" // recibido: no hace falta otra copia
	if err := saveAttempt(store, done); err != nil {
		return fail(err)
	}
	r.attempt = &done
	// El recibo ya es duradero. Solo se limpia el borrador del envío confirmado.
	state, err := r.draftState(store)
	switch {
	case err != nil:
		state = ipc.DraftStateCleanupPending // no borrar un borrador sin identificar
	case state == ipc.DraftStateCleanupPending && store.Remove("report-draft") == nil:
		state = ipc.DraftStateCleared
	}
	if state == ipc.DraftStateCleared {
		if state, err = r.ConfirmedState(store); err != nil {
			state = ipc.DraftStateCleanupPending
		}
	}
	return receipt, state, nil
}

// unchanged comprueba que lo consentido sigue siendo el borrador actual.
func unchanged(store services.Store, c *consent) error {
	draft, err := LoadDraft(store)
	if err != nil {
		return err
	}
	if draft == nil {
		return services.ErrCanceled
	}
	digest, err := hashOf(*draft)
	if err != nil {
		return err
	}
	if digest != c.draftDigest || len(draft.Screenshots) != len(c.attempt.Images) {
		return services.ErrCanceled
	}
	previous := &c.attempt.Payload
	current, err := newSubmission(*draft, Environment{Channel: previous.Channel, AppVersion: previous.AppVersion,
		OSVersion: previous.OSVersion, Installation: c.attempt.Installation})
	if err != nil {
		return err
	}
	after, err1 := hashOf(current)
	before, err2 := hashOf(*previous)
	if err1 != nil || err2 != nil || after != before {
		return services.ErrCanceled
	}
	return nil
}

// ConfirmedState limpia las capturas de un envío ya recibido.
func (r *Reports) ConfirmedState(store services.Store) (ipc.DraftState, error) {
	state, err := r.draftState(store)
	if err != nil {
		return "", err
	}
	if r.Receipt() != nil && state == ipc.DraftStateCleared {
		if len(r.attempt.Images) > 0 {
			cleaned := *r.attempt
			cleaned.Images = nil
			if saveAttempt(store, cleaned) != nil {
				return ipc.DraftStateCleanupPending, nil
			}
		}
		if store.Remove("report-images") != nil {
			return ipc.DraftStateCleanupPending, nil
		}
	}
	return state, nil
}

func (r *Reports) draftState(store services.Store) (ipc.DraftState, error) {
	draft, err := LoadDraft(store)
	switch {
	case err != nil:
		return "", err
	case draft == nil:
		return ipc.DraftStateCleared, nil
	case r.attempt != nil && r.attempt.Payload.IdempotencyKey != draft.IdempotencyKey:
		return ipc.DraftStatePreserved, nil
	}
	return ipc.DraftStateCleanupPending, nil
}

// Receipt es nil si el último intento no se confirmó.
func (r *Reports) Receipt() *ipc.ReportReceipt {
	if r.attempt == nil || r.attempt.Phase.State != confirmed {
		return nil
	}
	return r.attempt.Phase.Receipt
}

// withLog mete el informe y su registro en un solo sobre.
func (s *submission) withLog(p *ipc.TriagePacket) (ipc.ReportV2, error) {
	title, body := s.ActionText, s.ObservedText
	if s.withoutText() {
		title, body = p.Title, p.Body
	}
	return triage.Envelope(p, s.Channel, title, body, s.metadata())
}

// envelope es el único cuerpo que sale: el informe y, si se adjunta, su registro.
func (a *attempt) envelope() (ipc.ReportV2, error) {
	p := &a.Payload
	if a.Log != nil {
		return p.withLog(a.Log)
	}
	id, err := reportv2.IDFromKey(p.IdempotencyKey)
	if err != nil {
		return ipc.ReportV2{}, err
	}
	return reportv2.Build(id, p.Channel, p.ActionText, p.ObservedText, p.IdempotencyKey, p.metadata(), nil, nil)
}

func submit(request *bridge.Request, a *attempt) (ipc.ReportReceipt, error) {
	var none ipc.ReportReceipt
	if len(a.Images) > 0 {
		return none, services.ErrEvidencePending
	}
	if !a.Payload.valid() {
		return none, services.ErrProtocol
	}
	body, err := a.envelope()
	if err != nil {
		return none, err
	}
	// Sin respuesta no se sabe si llegó.
	lost := func(err error) error {
		if errors.Is(err, services.ErrOffline) {
			return services.ErrUncertain
		}
		return err
	}
	response, err := request.Post("functions/v1/testing-report-submit", body)
	if err != nil {
		return none, lost(err)
	}
	if err := response.Success(); err != nil {
		return none, lost(err)
	}
	var rows []ipc.ReportReceipt
	if strict.Unmarshal(response.Body, &rows) != nil || len(rows) != 1 || !validReceipt(&rows[0]) {
		return none, services.ErrUncertain
	}
	return rows[0], nil
}

func validReceipt(r *ipc.ReportReceipt) bool {
	_, err := jsonx.ParseRFC3339(r.CreatedAt)
	return (reportv2.ValidID(r.ReportID) && r.ReportState == "received" ||
		hexID(r.ReportID, "report_") && r.ReportState == "submitted") && len(r.CreatedAt) <= 64 && err == nil
}
