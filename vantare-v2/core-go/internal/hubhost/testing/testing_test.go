package testing

import (
	"encoding/json"
	"strings"
	"testing"

	"vantare/core/internal/hubhost/corpustest"
	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/ipc"
	"vantare/core/internal/services"
)

const uuid = "15350000-0000-0000-0000-000000000001"

var hex64 = strings.Repeat("a", 64)

var center = &Module{log: func(p *ipc.TriagePreview) (string, error) {
	if p.Packet.ID != uuid {
		return "", module.ErrRejected
	}
	return "registro validado", nil
}}

func TestCorpus(t *testing.T) {
	for _, m := range corpustest.Messages(t, "testing") {
		var target any
		switch {
		case m.Where == "failure" && m.Name == "draftConflict":
			target = &conflict{}
		case m.Where == "failure":
			continue
		case m.Where == "request":
			if _, err := decode(m.Name, m.Body); err != nil {
				t.Errorf("%s: %v %s", m.Name, err, m.Body)
			}
			continue
		case m.Name == "report.send":
			target = &module.Value[ReceiptView]{}
		case m.Name == "report.prepare" || m.Name == "report.retryPrepare":
			target = &module.Value[PreviewView]{}
		case m.Name == "report.capture" || m.Name == "report.removeScreenshot" || strings.HasPrefix(m.Name, "draft."):
			target = &module.Value[DraftView]{}
		case strings.HasPrefix(m.Name, "testing."):
			target = &module.Value[View]{}
		default:
			t.Errorf("sin tipo Go: %s %s", m.Where, m.Name)
			continue
		}
		corpustest.Roundtrip(t, m.Where+" "+m.Name, m.Body, target)
	}
}

func access(tester bool) module.AccessView {
	return module.AccessView{Verified: true, Tester: tester}
}

var blocked = module.AccessView{Verified: true, Blocked: true}

func note(s string) json.RawMessage { b, _ := json.Marshal(s); return b }

func TestMalformedIdentifiersAreRejected(t *testing.T) {
	for _, id := range []string{"", strings.Repeat("a", ipc.MaxFrame), strings.ToUpper("aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa"), "../report"} {
		for _, method := range []string{"testing.answer", "testing.credit", "testing.noticeRead"} {
			_, err := intent(method, params{ID: id, Score: 3, Note: note(""), Consent: true, UpdatedAt: "2026-11-10T12:00:00Z"}, access(true), nil)
			if err != module.ErrRejected {
				t.Error(method, len(id), err)
			}
		}
	}
	for _, v := range []string{hex64[1:], strings.Repeat("A", 64), strings.Repeat("g", 64), strings.Repeat("a", ipc.MaxFrame)} {
		if _, err := intent("report.send", params{PreviewID: v, Consent: true}, access(false), nil); err != module.ErrRejected {
			t.Error(err)
		}
	}
	for _, at := range []string{"", strings.Repeat("x", UpdatedAtMaxBytes+1), "2026-11-10\n", "ñ"} {
		if _, err := intent("testing.noticeRead", params{ID: uuid, UpdatedAt: at}, access(true), nil); err != module.ErrRejected {
			t.Error(at, err)
		}
	}
	if !PreviewID(hex64) || !ID(uuid) || !updatedAt("2026-11-10T12:00:00Z") {
		t.Error("válidos")
	}
}

func TestRoleAndAccessForEveryOperation(t *testing.T) {
	valid := params{ID: uuid, Score: 3, Note: note(""), Consent: true, UpdatedAt: "2026-11-10T12:00:00Z", PreviewID: hex64,
		Fields: ipc.ReportFields{Module: "hub"}}
	for _, method := range []string{"testing.refresh", "testing.answer", "testing.credit", "testing.noticeRead"} {
		if _, err := intent(method, valid, access(false), nil); err != module.ErrDenied {
			t.Error(method, err)
		}
		if _, err := intent(method, valid, access(true), nil); err != nil {
			t.Error(method, err)
		}
	}
	if _, err := intent("testing.contribute", valid, access(false), nil); err != nil {
		t.Error(err)
	}
	if _, err := intent("testing.contribute", valid, access(true), nil); err != module.ErrDenied {
		t.Error(err)
	}
	for _, method := range (&Module{}).Methods() {
		for _, denied := range []module.AccessView{{}, blocked, {Verified: true, Blocked: true, Tester: true}, {Tester: true}} {
			if _, err := intent(method, valid, denied, nil); err != module.ErrDenied {
				t.Error(method, denied, err)
			}
		}
	}
	for _, tester := range []bool{false, true} {
		for _, method := range []string{"draft.load", "draft.discard", "report.prepare", "report.retryPrepare", "report.send"} {
			if _, err := intent(method, valid, access(tester), nil); err != nil {
				t.Error(method, err)
			}
		}
	}
}

func TestConsentFieldsAndRevisions(t *testing.T) {
	for method, p := range map[string]params{
		"testing.contribute": {ID: uuid}, "report.send": {PreviewID: hex64},
		"testing.answer": {ID: uuid, Score: 6, Note: note("")}, "report.removeScreenshot": {ID: "x", Fields: ipc.ReportFields{Module: "hub"}},
	} {
		if _, err := intent(method, p, access(method == "testing.answer"), nil); err != module.ErrRejected {
			t.Error(method, err)
		}
	}
	fields := ipc.ReportFields{Module: "hub", ActionText: strings.Repeat("ñ", FieldLimits[0]/2)}
	if _, err := draftSave(access(false), fields, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := draftSave(module.AccessView{}, fields, nil); err != module.ErrDenied {
		t.Error(err)
	}
	for _, bad := range []ipc.ReportFields{{Module: "hub", ActionText: fields.ActionText + "ñ"}, {Module: "arbitrary"},
		{Module: "hub", ContextText: "a\r"}} {
		if _, err := draftSave(access(false), bad, nil); err != module.ErrRejected {
			t.Error(bad.Module, err)
		}
	}
	for _, revision := range []string{"", "a", strings.Repeat("a", 31), strings.Repeat("a", 33), strings.Repeat("G", 32)} {
		for _, method := range []string{"draft.save", "draft.discard"} {
			p := params{Fields: ipc.ReportFields{Module: "hub"}, ExpectedRevision: &revision}
			if _, err := intent(method, p, access(false), nil); err != module.ErrRejected {
				t.Error(method, revision, err)
			}
		}
	}
	if _, err := intent("report.capture", params{Fields: ipc.ReportFields{Module: "hub"}}, access(false), nil); err != error(errEvidence) {
		t.Error(err)
	}
}

func TestAnswerNotes(t *testing.T) {
	previous := "Anterior"
	for want, raw := range map[string]json.RawMessage{"Nueva": note("Nueva"), "": note(""), "Anterior": nil} {
		c, err := intent("testing.answer", params{ID: uuid, Score: 4, Note: raw}, access(true), &previous)
		if err != nil || c.Note != want {
			t.Error(want, c.Note, err)
		}
	}
	for _, raw := range []json.RawMessage{nil, []byte("null"), []byte("1"), note(strings.Repeat("a", 1001)), note("a\x00b")} {
		if _, err := intent("testing.answer", params{ID: uuid, Score: 4, Note: raw}, access(true), nil); err != module.ErrRejected {
			t.Error(string(raw)[:min(len(raw), 8)], err)
		}
	}
	var n notes
	view := View{Questionnaires: []Questionnaire{{ID: "qa", Note: &previous}}}
	n.pending = "a"
	n.observe("a", view)
	if v := n.previous("a", "qa"); v == nil || *v != previous {
		t.Fatal(v)
	}
	if n.previous("b", "qa") != nil || n.previous("", "qa") != nil || n.previous("a", "missing") != nil {
		t.Error("otra sesión")
	}
	n.observe("b", view)
	if n.previous("b", "qa") != nil {
		t.Error("generación no pedida")
	}
}

func TestRepliesAreClosed(t *testing.T) {
	for _, text := range []string{"operación cancelada", "private arbitrary text"} {
		for _, method := range []string{"report.send", "draft.load"} {
			if _, err := center.complete(method, ipc.ServicesReply{Result: ipc.ServicesReplyError, Message: text}); err != module.ErrRejected {
				t.Error(err)
			}
		}
	}
	for method, reply := range map[string]ipc.ServicesReply{
		"draft.load":      {Result: ipc.ServicesReplyClosed},
		"report.send":     {Result: ipc.ServicesReplyDraft},
		"draft.save":      {Result: ipc.ServicesReplyTesting},
		"testing.refresh": {Result: ipc.ServicesReplyTesting, Data: ipc.Participation{Contributions: []ipc.Contribution{{State: "owner"}}}},
		"report.prepare":  {Result: ipc.ServicesReplyReportPreview, Preview: ipc.ReportPreview{Payload: "{}"}},
	} {
		if _, err := center.complete(method, reply); err != module.ErrRejected {
			t.Error(method, err)
		}
	}
}

func saved() *ipc.ReportDraft {
	return &ipc.ReportDraft{SchemaVersion: 1, IdempotencyKey: "draft_" + hex64, Fields: ipc.ReportFields{ActionText: "A", Module: "hub"}}
}

func TestDraftConflictAndRevision(t *testing.T) {
	for _, method := range []string{"draft.save", "draft.discard"} {
		_, err := center.complete(method, ipc.ServicesReply{Result: ipc.ServicesReplyDraftConflict, Draft: saved()})
		failure, ok := err.(*module.Error)
		if !ok || failure.Kind != "draftConflict" {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(failure)
		if strings.Contains(string(raw), "idempotency") || strings.Contains(string(raw), "draft_a") ||
			!strings.Contains(string(raw), services.ContentHash([]byte("draft_" + hex64))[:32]) {
			t.Error(string(raw))
		}
	}
	for _, method := range []string{"draft.load", "report.send"} {
		if _, err := center.complete(method, ipc.ServicesReply{Result: ipc.ServicesReplyDraftConflict, Draft: saved()}); err != module.ErrRejected {
			t.Error(err)
		}
	}
	revision, bad := "0123456789abcdef0123456789abcdef", "malformed"
	for _, c := range []struct {
		draft    *ipc.ReportDraft
		revision *string
	}{{saved(), nil}, {nil, &revision}, {saved(), &bad}} {
		if _, err := center.complete("draft.load", ipc.ServicesReply{Result: ipc.ServicesReplyDraft, Draft: c.draft, DraftRevision: c.revision}); err != module.ErrRejected {
			t.Error(err)
		}
	}
	payload, err := center.complete("report.capture", ipc.ServicesReply{Result: ipc.ServicesReplyDraft, Message: "El borrador se conserva"})
	if v := payload.(module.Value[DraftView]).Value; err != nil || v.Exists || v.Message != "El borrador se conserva" || v.Fields.Module != "unknown" {
		t.Error(v, err)
	}
}

func TestProjectionsHidePrivateData(t *testing.T) {
	data := ipc.Participation{Contributions: []ipc.Contribution{{ID: "qa", Title: "t", Body: "private body", State: "received"}},
		Questionnaires: []ipc.Questionnaire{{ID: uuid, Note: "Comentario\ncon ñ"}}}
	view := participation(&data)
	raw, _ := json.Marshal(view)
	if strings.Contains(string(raw), "private body") || *view.Questionnaires[0].Note != "Comentario\ncon ñ" {
		t.Error(string(raw))
	}
	p := map[string]string{"p_module": "hub", "p_action_text": "a", "p_expected_text": "e", "p_observed_text": "o",
		"p_context_text": "c", "p_app_version": "QA", "p_os_version": "Windows", "p_idempotency_key": "private key"}
	body, _ := json.Marshal(p)
	preview := ipc.ReportPreview{ID: hex64, Digest: hex64, AccountID: "private account", Channel: "nightly", Payload: string(body)}
	out, err := center.previewView(&preview)
	raw, _ = json.Marshal(out)
	if err != nil || strings.Contains(string(raw), "private") {
		t.Fatal(err, string(raw))
	}
	preview.Screenshots = []ipc.ScreenshotPreview{{ID: hex64, Jpeg: "/9j/", Width: 1, Height: 1, ByteSize: 3}}
	if _, err := center.previewView(&preview); err != error(errEvidence) {
		t.Error(err)
	}
	ok := preview.Screenshots[0]
	ok.Width, ok.Height, ok.ByteSize = 1920, 1080, ScreenshotBytesMax
	if !validScreenshots([]ipc.ScreenshotPreview{ok}) || validScreenshots([]ipc.ScreenshotPreview{ok, ok, ok, ok}) {
		t.Error("límites")
	}
	for _, change := range []func(*ipc.ScreenshotPreview){
		func(s *ipc.ScreenshotPreview) { s.Jpeg = strings.Repeat("a", ScreenshotJpegMax+1) },
		func(s *ipc.ScreenshotPreview) { s.Width = ScreenshotSideMax + 1 },
		func(s *ipc.ScreenshotPreview) { s.Height = 0 },
		func(s *ipc.ScreenshotPreview) { s.ByteSize = ScreenshotBytesMax + 1 },
		func(s *ipc.ScreenshotPreview) { s.ID = strings.Repeat("A", 64) },
	} {
		bad := ok
		change(&bad)
		if validScreenshots([]ipc.ScreenshotPreview{bad}) {
			t.Error("aceptada")
		}
	}
	receipt := ipc.ReportReceipt{ReportID: uuid, ReportState: "received"}
	legacy := ipc.ReportReceipt{ReportID: "report_" + hex64, ReportState: "submitted"}
	wrong := ipc.ReportReceipt{ReportID: uuid, ReportState: "submitted"}
	if !validReceipt(receipt) || !validReceipt(legacy) || validReceipt(wrong) {
		t.Error("acuses")
	}
}

type host struct {
	module.Host
	status module.CoreStatus
	sent   []*module.Remote
}

func (h *host) Status() module.CoreStatus { return h.status }
func (h *host) Ask(_ uint32, _ string, r *module.Remote) error {
	for _, other := range h.sent {
		if other.Kind == r.Kind {
			return module.ErrBusy
		}
	}
	h.sent = append(h.sent, r)
	return nil
}

func TestOneOperationAtATimeAndNothingSentWhenDenied(t *testing.T) {
	m := New(t.TempDir(), nil)
	h := &host{status: module.CoreStatus{Access: blocked}}
	if _, err := m.Request(h, 1, "draft.load", []byte(`{"method":"draft.load"}`)); err != module.ErrDenied || len(h.sent) != 0 {
		t.Fatal(err)
	}
	h.status.Access = access(false)
	if _, err := m.Request(h, 2, "draft.load", []byte(`{"method":"draft.load"}`)); err != module.ErrLater {
		t.Fatal(err)
	}
	if _, err := m.Request(h, 3, "report.prepare", []byte(`{"method":"report.prepare","log":false}`)); err != module.ErrBusy {
		t.Fatal(err)
	}
	for _, params := range []string{`{"method":"draft.save","fields":{"module":"hub"}}`,
		`{"method":"draft.load","extra":1}`} {
		var head struct{ Method string }
		_ = json.Unmarshal([]byte(params), &head)
		if _, err := m.Request(h, 4, head.Method, []byte(params)); err == nil || err == module.ErrLater {
			t.Error(params, err)
		}
	}
}

// Relanzar el núcleo cambia la generación, no la persona: su nota sigue ahí.
func TestTheAnswerNoteSurvivesACoreRestart(t *testing.T) {
	var n notes
	note := "mi nota"
	first, second := "g1", "g2"
	status := module.CoreStatus{AccountGeneration: &first, Person: "ana"}
	n.pending = status.Owner()
	n.observe(status.Owner(), View{Questionnaires: []Questionnaire{{ID: "q", Note: &note}}})
	if n.previous(module.CoreStatus{}.Owner(), "q") != nil {
		t.Fatal("sin persona no hay nota")
	}
	status.AccountGeneration = &second
	if got := n.previous(status.Owner(), "q"); got == nil || *got != note {
		t.Fatal("se pierde la nota")
	}
}

// El registro pide acceso de tester, y la vista solo enseña uno validado.
func TestTheLogTravelsInsideTheReportPreview(t *testing.T) {
	for tester, want := range map[bool]error{true: nil, false: module.ErrDenied} {
		command, err := intent("report.prepare", params{Log: true}, access(tester), nil)
		if err != want || command.IncludeLog != tester {
			t.Error(tester, command.IncludeLog, err)
		}
	}
	if _, err := decode("report.prepare", []byte(`{"method":"report.prepare"}`)); err == nil {
		t.Error("sin decir si lleva registro")
	}
	body := `{"p_module":"hub","p_action_text":"a","p_expected_text":"e","p_observed_text":"o","p_context_text":"","p_app_version":"QA","p_os_version":"Windows","p_kind":"bug"}`
	reply := func(kind, channel, id string) ipc.ServicesReply {
		return ipc.ServicesReply{Result: ipc.ServicesReplyReportPreview, Preview: ipc.ReportPreview{ID: hex64, Digest: hex64, Channel: "nightly",
			Payload: strings.Replace(body, `"bug"`, `"`+kind+`"`, 1),
			Log:     &ipc.TriagePreview{Channel: channel, Packet: ipc.TriagePacket{ID: id}}}}
	}
	out, err := center.complete("report.prepare", reply("bug", "nightly", uuid))
	if err != nil {
		t.Fatal(err)
	}
	if v := out.(module.Value[PreviewView]).Value; v.Kind != "bug" || v.Log == nil || *v.Log != "registro validado" {
		t.Fatal(v)
	}
	for _, bad := range []ipc.ServicesReply{reply("prosa", "nightly", uuid), reply("bug", "testers", uuid), reply("bug", "nightly", "x")} {
		if _, err := center.complete("report.prepare", bad); err != module.ErrRejected {
			t.Error(err)
		}
	}
}
