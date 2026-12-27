// Package testing es el Testing Center: informes, borrador y participación. La
// persistencia es de los servicios; aquí solo entra lo que la pantalla pinta.
package testing

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/hubhost/strict"
	"vantare/core/internal/ipc"
	"vantare/core/internal/services"
)

// Límites, iguales a los del contrato de servicios.
const (
	ScreenshotsAvailable = false // contenido hasta que el servidor valide las capturas
	AnswerNoteMaxChars   = 1000
	PreviewIDLength      = 64
	UpdatedAtMaxBytes    = 128
	ScreenshotJpegMax    = (10*1024 + 2) / 3 * 4
	ScreenshotSideMax    = 1920
	ScreenshotBytesMax   = 400 * 1024
	ScreenshotCountMax   = 3
	receiptLegacyPrefix  = "report_"
)

// FieldLimits son los bytes máximos de los cuatro textos.
var FieldLimits = [4]int{2048, 2048, 2048, 4096}

var modules = []string{"unknown", "hub", "launcher", "settings", "overlay_studio", "overlay_runtime", "telemetry",
	"telemetry_analysis", "engineer", "strategy", "calendar", "billing", "account", "updater", "testing_center"}

var reportStates = []string{"received", "reviewing", "accepted", "declined", "spam", "fixed"}

var (
	errEvidence = &module.Error{Kind: "evidencePending"}
	errShape    = errors.New("testing: petición inválida")
)

func lowerHex(v string, length int) bool {
	return len(v) == length && strings.Trim(v, "0123456789abcdef") == ""
}

// ID dice si v es un UUID en minúsculas.
func ID(v string) bool {
	if len(v) != 36 {
		return false
	}
	for i, c := range []byte(v) {
		if i == 8 || i == 13 || i == 18 || i == 23 {
			if c != '-' {
				return false
			}
		} else if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

// PreviewID dice si v es una huella de vista previa.
func PreviewID(v string) bool { return lowerHex(v, PreviewIDLength) }

func updatedAt(v string) bool {
	if v == "" || len(v) > UpdatedAtMaxBytes {
		return false
	}
	for _, c := range []byte(v) {
		if c < 0x20 || c >= 0x7f {
			return false
		}
	}
	return true
}

// ValidFields comprueba módulo, tamaños y controles.
func ValidFields(f ipc.ReportFields) bool {
	if !slices.Contains(modules, f.Module) {
		return false
	}
	for i, text := range []string{f.ActionText, f.ExpectedText, f.ObservedText, f.ContextText} {
		if len(text) > FieldLimits[i] || strings.ContainsFunc(text, func(r rune) bool {
			return unicode.IsControl(r) && r != '\n' && r != '\t'
		}) {
			return false
		}
	}
	return true
}

// Report es una contribución enviada.
type Report struct {
	ID           string  `json:"id"`
	Title        string  `json:"title"`
	State        string  `json:"state"`
	Credit       bool    `json:"credit"`
	UpdatedAt    *string `json:"updatedAt" strict:"required"`
	FixedVersion *string `json:"fixedVersion" strict:"required"`
	Notice       bool    `json:"notice"`
}

// Questionnaire es un cuestionario y su respuesta.
type Questionnaire struct {
	ID       string  `json:"id"`
	Version  string  `json:"version"`
	Title    string  `json:"title"`
	Question string  `json:"question"`
	Score    *uint8  `json:"score" strict:"required"`
	Note     *string `json:"note,omitempty"`
}

// View es la participación del tester; no lleva cuerpos privados.
type View struct {
	Reports        []Report        `json:"reports"`
	Questionnaires []Questionnaire `json:"questionnaires"`
}

func participation(data *ipc.Participation) View {
	view := View{Reports: []Report{}, Questionnaires: []Questionnaire{}}
	for _, r := range data.Contributions {
		view.Reports = append(view.Reports, Report{r.ID, r.Title, r.State, r.Credit, r.UpdatedAt, r.FixedVersion, r.Notice})
	}
	for _, q := range data.Questionnaires {
		note := q.Note
		view.Questionnaires = append(view.Questionnaires, Questionnaire{q.ID, q.Version, q.Title, q.Question, q.Score, &note})
	}
	return view
}

// Screenshot es una miniatura local.
type Screenshot struct {
	ID       string `json:"id"`
	Jpeg     string `json:"jpeg"`
	Width    uint32 `json:"width"`
	Height   uint32 `json:"height"`
	ByteSize uint32 `json:"byteSize"`
}

// DraftView es el borrador protegido.
type DraftView struct {
	Legacy      string           `json:"legacy"` // none, imported, importedTrimmed, archived, preserved
	Fields      ipc.ReportFields `json:"fields"`
	Exists      bool             `json:"exists"`
	Revision    *string          `json:"revision" strict:"required"`
	Screenshots []Screenshot     `json:"screenshots"`
	Message     string           `json:"message"`
}

func validScreenshots(values []ipc.ScreenshotPreview) bool {
	if len(values) > ScreenshotCountMax {
		return false
	}
	for _, s := range values {
		if !PreviewID(s.ID) || len(s.Jpeg) > ScreenshotJpegMax ||
			strings.Trim(s.Jpeg, "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/=") != "" ||
			s.Width < 1 || s.Width > ScreenshotSideMax || s.Height < 1 || s.Height > ScreenshotSideMax ||
			s.ByteSize < 1 || s.ByteSize > ScreenshotBytesMax {
			return false
		}
	}
	return true
}

func screenshots(values []ipc.ScreenshotPreview) []Screenshot {
	out := []Screenshot{}
	for _, s := range values {
		out = append(out, Screenshot{s.ID, s.Jpeg, s.Width, s.Height, uint32(min(s.ByteSize, 1<<32-1))})
	}
	return out
}

func draftView(draft *ipc.ReportDraft, revision *string) DraftView {
	view := DraftView{Legacy: legacyNone, Fields: ipc.ReportFields{Module: "unknown"}, Revision: revision, Screenshots: []Screenshot{}}
	if draft != nil {
		view.Fields, view.Exists, view.Screenshots = draft.Fields, true, screenshots(draft.Screenshots)
	}
	return view
}

func validRevision(v *string) bool { return v == nil || lowerHex(*v, 32) }

// PreviewView es lo que se enseña antes de enviar.
type PreviewView struct {
	ID          string           `json:"id"`
	Digest      string           `json:"digest"`
	Fields      ipc.ReportFields `json:"fields"`
	AppVersion  string           `json:"appVersion"`
	OsVersion   string           `json:"osVersion"`
	Channel     string           `json:"channel"`
	Retry       bool             `json:"retry"`
	Screenshots []Screenshot     `json:"screenshots"`
	Kind        string           `json:"kind"` // bug, idea o vacío en envíos anteriores
	Log         *string          `json:"log" strict:"required"`
}

func (m *Module) previewView(value *ipc.ReportPreview) (*PreviewView, error) {
	if !ScreenshotsAvailable && len(value.Screenshots) > 0 {
		return nil, errEvidence
	}
	var payload map[string]any
	if json.Unmarshal([]byte(value.Payload), &payload) != nil {
		return nil, module.ErrRejected
	}
	if inner, present := payload["reporte"]; present {
		payload, _ = inner.(map[string]any)
	}
	kind, _ := payload["p_kind"].(string)
	missing := kind != "" && kind != "bug" && kind != "idea"
	text := func(name string) string {
		s, ok := payload[name].(string)
		missing = missing || !ok || !utf8.ValidString(s)
		return s
	}
	fields := ipc.ReportFields{ActionText: text("p_action_text"), ExpectedText: text("p_expected_text"),
		ObservedText: text("p_observed_text"), ContextText: text("p_context_text"), Module: text("p_module")}
	out := &PreviewView{ID: value.ID, Digest: value.Digest, Fields: fields, AppVersion: text("p_app_version"),
		OsVersion: text("p_os_version"), Channel: value.Channel, Retry: value.Retry, Screenshots: screenshots(value.Screenshots), Kind: kind}
	if missing || !ValidFields(fields) || !PreviewID(value.ID) || !PreviewID(value.Digest) || !validScreenshots(value.Screenshots) {
		return nil, module.ErrRejected
	}
	if value.Log != nil {
		if value.Log.Channel != value.Channel {
			return nil, module.ErrRejected
		}
		log, err := m.log(value.Log)
		if err != nil {
			return nil, err
		}
		out.Log = &log
	}
	return out, nil
}

// ReceiptView es el acuse del servidor.
type ReceiptView struct {
	ID         string `json:"id"`
	State      string `json:"state"`
	CreatedAt  string `json:"createdAt"`
	DraftState string `json:"draftState"` // cleared, preserved, cleanupPending
}

func validReceipt(r ipc.ReportReceipt) bool {
	legacy, isLegacy := strings.CutPrefix(r.ReportID, receiptLegacyPrefix)
	return ID(r.ReportID) && r.ReportState == "received" || isLegacy && PreviewID(legacy) && r.ReportState == "submitted"
}

var draftStates = map[ipc.DraftState]string{
	ipc.DraftStateCleared: "cleared", ipc.DraftStatePreserved: "preserved", ipc.DraftStateCleanupPending: "cleanupPending",
}

// Allowed exige una política verificada y sin bloqueo.
func Allowed(access module.AccessView) bool { return access.Verified && !access.Blocked }

type params struct {
	ID               string           `json:"id" strict:"default"`
	Score            uint8            `json:"score" strict:"default"`
	Note             json.RawMessage  `json:"note" strict:"default"`
	Consent          bool             `json:"consent" strict:"default"`
	UpdatedAt        string           `json:"updatedAt" strict:"default"`
	Fields           ipc.ReportFields `json:"fields" strict:"default"`
	PreviewID        string           `json:"previewId" strict:"default"`
	ExpectedRevision *string          `json:"expectedRevision"`
	Log              bool             `json:"log" strict:"default"`
}

// shapes son los campos de cada método; con ? el que puede faltar.
var shapes = map[string]string{
	"testing.answer": "id score note?", "testing.contribute": "id consent", "testing.credit": "id consent",
	"testing.noticeRead": "id updatedAt", "report.capture": "fields", "report.removeScreenshot": "id fields",
	"report.prepare": "log", "report.send": "previewId consent", "draft.save": "fields expectedRevision?", "draft.discard": "expectedRevision?",
}

// exact lee en v, cuyos campos admiten faltar, una petición que trae
// exactamente los de shape.
func exact(data []byte, v any, shape string) error {
	if err := module.Decode(data, v, "method"); err != nil {
		return err
	}
	present := map[string]bool{}
	if err := strict.Members(data, func(key string, _ json.RawMessage) error {
		present[key] = key != "method"
		return nil
	}); err != nil {
		return err
	}
	delete(present, "method")
	for _, name := range strings.Fields(shape) {
		name, optional := strings.CutSuffix(name, "?")
		if !present[name] && !optional {
			return errShape
		}
		delete(present, name)
	}
	if len(present) > 0 {
		return errShape
	}
	return nil
}

func decode(method string, data []byte) (p params, err error) {
	return p, exact(data, &p, shapes[method])
}

func answerNote(raw json.RawMessage, previous *string) (string, error) {
	note := previous
	if raw != nil {
		var s *string
		if json.Unmarshal(raw, &s) != nil || s == nil {
			return "", module.ErrRejected
		}
		note = s
	}
	if note == nil || utf8.RuneCountInString(*note) > AnswerNoteMaxChars || strings.ContainsRune(*note, 0) {
		return "", module.ErrRejected
	}
	return *note, nil
}

// draftSave es también la orden de la importación antigua.
func draftSave(access module.AccessView, fields ipc.ReportFields, revision *string) (ipc.ServicesCommand, error) {
	if !Allowed(access) {
		return ipc.ServicesCommand{}, module.ErrDenied
	}
	if !ValidFields(fields) || !validRevision(revision) {
		return ipc.ServicesCommand{}, module.ErrRejected
	}
	return ipc.ServicesCommand{Command: ipc.ServicesCommandDraftSave, Fields: fields, DraftSaveExpectedRevision: revision}, nil
}

// intent valida la petición contra los derechos frescos y da la orden.
func intent(method string, p params, access module.AccessView, previousNote *string) (command ipc.ServicesCommand, err error) {
	if !Allowed(access) {
		return command, module.ErrDenied
	}
	if method == "report.capture" && !ScreenshotsAvailable {
		return command, errEvidence
	}
	testerOnly := method == "testing.refresh" || method == "testing.answer" || method == "testing.credit" || method == "testing.noticeRead"
	if (testerOnly || p.Log) && !access.Tester || method == "testing.contribute" && access.Tester {
		return command, module.ErrDenied
	}
	switch {
	case method == "testing.refresh":
		command.Command = ipc.ServicesCommandTestingRefresh
	case method == "testing.answer" && ID(p.ID) && p.Score >= 1 && p.Score <= 5:
		note, err := answerNote(p.Note, previousNote)
		if err != nil {
			return command, err
		}
		command = ipc.ServicesCommand{Command: ipc.ServicesCommandTestingAnswer, ID: p.ID, Score: p.Score, Note: note}
	case method == "testing.contribute" && p.Consent && ID(p.ID):
		command = ipc.ServicesCommand{Command: ipc.ServicesCommandTestingContribute, ID: p.ID,
			Title: "Informe estructurado", Body: "Revisión humana pendiente", Consent: true}
	case method == "testing.credit" && ID(p.ID):
		command = ipc.ServicesCommand{Command: ipc.ServicesCommandTestingCredit, ID: p.ID, Consent: p.Consent}
	case method == "testing.noticeRead" && ID(p.ID) && updatedAt(p.UpdatedAt):
		command = ipc.ServicesCommand{Command: ipc.ServicesCommandTestingNoticeRead, ID: p.ID, UpdatedAt: p.UpdatedAt}
	case method == "draft.load":
		command.Command = ipc.ServicesCommandDraftLoad
	case method == "draft.save":
		return draftSave(access, p.Fields, p.ExpectedRevision)
	case method == "draft.discard" && validRevision(p.ExpectedRevision):
		command = ipc.ServicesCommand{Command: ipc.ServicesCommandDraftDiscard, DraftDiscardExpectedRevision: p.ExpectedRevision}
	case method == "report.capture" && ValidFields(p.Fields):
		command = ipc.ServicesCommand{Command: ipc.ServicesCommandReportCapture, Fields: p.Fields}
	case method == "report.removeScreenshot" && PreviewID(p.ID) && ValidFields(p.Fields):
		command = ipc.ServicesCommand{Command: ipc.ServicesCommandReportRemoveScreenshot, ID: p.ID, Fields: p.Fields}
	case method == "report.prepare":
		command = ipc.ServicesCommand{Command: ipc.ServicesCommandReportPrepare, IncludeLog: p.Log}
	case method == "report.retryPrepare":
		command.Command = ipc.ServicesCommandReportRetryPrepare
	case method == "report.send" && p.Consent && PreviewID(p.PreviewID):
		command = ipc.ServicesCommand{Command: ipc.ServicesCommandReportSend, PreviewID: p.PreviewID}
	default:
		return command, module.ErrRejected
	}
	return command, nil
}

type conflict struct {
	Current DraftView `json:"current"`
}

func oneOf(method string, methods ...string) bool { return slices.Contains(methods, method) }

var viewMethods = []string{"testing.refresh", "testing.answer", "testing.contribute", "testing.credit", "testing.noticeRead"}

// Participation convierte una respuesta Testing en la vista (también la usa triaje).
func Participation(reply ipc.ServicesReply) (View, error) {
	if reply.Result != ipc.ServicesReplyTesting {
		return View{}, module.ErrRejected
	}
	for _, r := range reply.Data.Contributions {
		if !slices.Contains(reportStates, r.State) {
			return View{}, module.ErrRejected
		}
	}
	return participation(&reply.Data), nil
}

// complete convierte la respuesta de servicios en la de la interfaz.
func (m *Module) complete(method string, reply ipc.ServicesReply) (any, error) {
	switch reply.Result {
	case ipc.ServicesReplyTesting:
		view, err := Participation(reply)
		if err != nil || !oneOf(method, viewMethods...) {
			return nil, module.ErrRejected
		}
		return module.ValueOf(view), nil
	case ipc.ServicesReplyDraftConflict:
		if !oneOf(method, "draft.save", "draft.discard") || reply.Draft != nil && !validScreenshots(reply.Draft.Screenshots) {
			return nil, module.ErrRejected
		}
		var revision *string
		if reply.Draft != nil {
			v := services.ContentHash([]byte(reply.Draft.IdempotencyKey))[:32]
			revision = &v
		}
		current := draftView(reply.Draft, revision)
		current.Message = reply.Message
		return nil, &module.Error{Kind: "draftConflict", Data: conflict{current}}
	case ipc.ServicesReplyDraft:
		revision := reply.DraftRevision
		if !validRevision(revision) || (reply.Draft != nil) != (revision != nil) ||
			reply.Draft != nil && !validScreenshots(reply.Draft.Screenshots) ||
			!oneOf(method, "draft.load", "draft.save", "draft.discard", "report.capture", "report.removeScreenshot") {
			return nil, module.ErrRejected
		}
		view := draftView(reply.Draft, revision)
		view.Message = reply.Message
		return module.ValueOf(view), nil
	case ipc.ServicesReplyReportPreview:
		view, err := m.previewView(&reply.Preview)
		if err != nil {
			return nil, err
		}
		if !oneOf(method, "report.prepare", "report.retryPrepare") {
			return nil, module.ErrRejected
		}
		return module.ValueOf(*view), nil
	case ipc.ServicesReplyReportReceipt:
		r := reply.Receipt
		if method == "report.send" && validReceipt(r) {
			return module.ValueOf(ReceiptView{r.ReportID, r.ReportState, r.CreatedAt, draftStates[reply.DraftState]}), nil
		}
	}
	return nil, module.ErrRejected
}
