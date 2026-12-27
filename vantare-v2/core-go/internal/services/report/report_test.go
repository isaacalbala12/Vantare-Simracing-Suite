package report

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"vantare/core/internal/ipc"
	"vantare/core/internal/services"
	"vantare/core/internal/services/bridge"
	. "vantare/core/internal/services/servicestest"
	"vantare/core/internal/services/servicestest/fixture"
)

const (
	accountID = "15350000-0000-0000-0000-000000000002"
	granted   = `{"version":1,"account_id":"` + accountID + `","data_access_token":"data-fixture","expires_at":160}`
	receipt   = `[{"report_id":"18960000-0000-4000-8000-000000000001","report_state":"received","idempotent":false,"created_at":"2026-10-14T00:00:00Z"}]`
)

var (
	env    = Environment{Channel: "testers", AppVersion: "1.2.3", OSVersion: "Windows 11"}
	fields = ipc.ReportFields{ActionText: "prosa privada A", ExpectedText: "prosa privada B", ObservedText: "prosa privada C", ContextText: "prosa privada D", Module: "hub"}
)

func request(t *testing.T, s *Server) *bridge.Request {
	a, h := fixture.Account(t, s), HTTP(t)
	authorize, _ := services.ParseURL(s.URL("functions/v1/native-account-authorize"))
	cfg := &bridge.Config{Authorize: authorize, Supabase: s.Base, AnonKey: "public-fixture"}
	session, err := cfg.Open(h, a, 100)
	if err != nil {
		t.Fatal(err)
	}
	return session.Request(h, cfg, a, 100)
}

func restored(t *testing.T, store *Store) *Reports {
	r, err := Restore(store, 1)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func draft(t *testing.T, store *Store, f ipc.ReportFields) ipc.ReportDraft {
	d, err := SaveDraft(store, f)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func prepare(t *testing.T, r *Reports, q *bridge.Request, d ipc.ReportDraft) ipc.ReportPreview {
	p, err := r.Prepare(q, d, env, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// written es el cuerpo que sale de fields.
const written = "prosa privada C\n\nQué hiciste: prosa privada A\n\nQué esperabas: prosa privada B\n\nContexto: prosa privada D"

func TestTheTextIsSentAsReviewedAndReceiptClearsDraft(t *testing.T) {
	s, store := Start(t, Reply{200, granted}, Reply{200, receipt}), NewStore()
	q := request(t, s)
	r := restored(t, store)
	d := draft(t, store, fields)
	preview := prepare(t, r, q, d)
	var shown, sent map[string]any
	if err := json.Unmarshal([]byte(preview.Payload), &shown); err != nil || preview.Retry || preview.AccountID != accountID ||
		shown["p_action_text"] != "prosa privada C" || shown["p_observed_text"] != written {
		t.Fatal(preview.Payload)
	}
	got, state, err := r.Send(q, preview.ID, store)
	if err != nil || state != ipc.DraftStateCleared || got.ReportState != "received" || store.Docs["report-draft"] != nil {
		t.Fatal(state, err)
	}
	body := s.Requests()[1].Body
	if json.Unmarshal([]byte(body), &sent) != nil || sent["title"] != shown["p_action_text"] || sent["body"] != written ||
		strings.Contains(string(store.Docs["report-attempt"]), "privada") || strings.Contains(body, "account_id") || !strings.Contains(body, `"variant":"diagnostic"`) {
		t.Fatal(body)
	}
	if again := restored(t, store); again.Receipt() == nil || again.Receipt().ReportID != got.ReportID {
		t.Fatal("recibo duradero")
	}
	_, _, err = r.Send(q, preview.ID, store)
	IsErr(t, err, services.ErrCanceled)
}

func TestUncertainKeepsTheExactPayload(t *testing.T) {
	s, store := Start(t, Reply{200, granted}, Reply{503, "{}"}, Reply{200, receipt}), NewStore()
	q := request(t, s)
	r := restored(t, store)
	d := draft(t, store, fields)
	_, _, err := r.Send(q, prepare(t, r, q, d).ID, store)
	IsErr(t, err, services.ErrUncertain)
	r = restored(t, store)
	other := fields
	other.Module = "launcher"
	edited := draft(t, store, other)
	_, err = r.Prepare(q, edited, env, nil, nil)
	IsErr(t, err, services.ErrConflict)
	_, err = r.PrepareRetry(q, "nightly")
	IsErr(t, err, services.ErrAuthentication)
	retry, err := r.PrepareRetry(q, "testers")
	if err != nil || !retry.Retry {
		t.Fatal(err)
	}
	_, state, err := r.Send(q, retry.ID, store)
	if err != nil || state != ipc.DraftStatePreserved || s.Requests()[1].Body != s.Requests()[2].Body {
		t.Fatal("reintento exacto, borrador posterior conservado", state, err)
	}
}

func TestDefinitiveRejectionsAllowCorrection(t *testing.T) {
	for _, c := range []struct {
		reply Reply
		want  error
	}{{Reply{401, "{}"}, services.ErrAuthentication}, {Reply{403, "{}"}, services.ErrDenied}, {Reply{409, "{}"}, services.ErrConflict},
		{Reply{429, "{}"}, services.ErrUncertain}, {Reply{200, "[]"}, services.ErrUncertain}, {Reply{200, `[{"report_id":"x","report_state":"received","idempotent":false,"created_at":"x"}]`}, services.ErrUncertain}} {
		s, store := Start(t, Reply{200, granted}, c.reply), NewStore()
		q := request(t, s)
		r := restored(t, store)
		d := draft(t, store, fields)
		_, _, err := r.Send(q, prepare(t, r, q, d).ID, store)
		IsErr(t, err, c.want)
		state := `"state":"Rejected"`
		if c.want == services.ErrUncertain {
			state = `"state":"Uncertain"`
		}
		if store.Docs["report-draft"] == nil || !strings.Contains(string(store.Docs["report-attempt"]), state) {
			t.Fatal(c.reply, string(store.Docs["report-attempt"]))
		}
	}
}

func TestEditsAfterPreviewAndCapturesBlockBeforeHTTP(t *testing.T) {
	s, store := Start(t, Reply{200, granted}), NewStore()
	q := request(t, s)
	r := restored(t, store)
	d := draft(t, store, fields)
	preview := prepare(t, r, q, d)
	other := fields
	other.ActionText = "cambio"
	edited := draft(t, store, other)
	_, _, err := r.Send(q, preview.ID, store)
	IsErr(t, err, services.ErrCanceled)
	if edited.IdempotencyKey == d.IdempotencyKey || store.Docs["report-attempt"] != nil {
		t.Fatal("clave nueva y sin intento")
	}
	// Un borrador con capturas de una versión anterior.
	image := ipc.ScreenshotPreview{ID: strings.Repeat("a", 64), Jpeg: "x", Width: 64, Height: 48, ByteSize: 3}
	edited.Screenshots = []ipc.ScreenshotPreview{image}
	store.Save("report-images", []Screenshot{{image, "AAAA"}})
	store.Save("report-draft", edited)
	images, err := LoadImages(store, edited)
	if err != nil || len(images) != 1 {
		t.Fatal(err)
	}
	_, err = r.Prepare(q, edited, env, images, nil)
	IsErr(t, err, services.ErrEvidencePending)
	removed, err := RemoveImage(store, image.ID)
	if err != nil || len(removed.Screenshots) != 0 || removed.Fields != edited.Fields || removed.IdempotencyKey == edited.IdempotencyKey {
		t.Fatal(err)
	}
	if len(s.Requests()) != 1 {
		t.Fatal("nada subido")
	}
}

func TestLimitsAndOldAttempts(t *testing.T) {
	store := NewStore()
	long := fields
	long.ActionText = strings.Repeat("a", 2049)
	_, err := SaveDraft(store, long)
	IsErr(t, err, services.ErrTooLarge)
	unknown := fields
	unknown.Module = "secret"
	_, err = SaveDraft(store, unknown)
	IsErr(t, err, services.ErrProtocol)
	store.Docs["report-draft"] = []byte(`{"schemaVersion":1,"idempotencyKey":"draft_x","token":"s"}`)
	_, err = LoadDraft(store)
	if !errors.Is(err, services.ErrStorage) || store.Docs["report-draft"] == nil {
		t.Fatal("se conserva", err)
	}
	// Un intento pendiente con campos que no salen de aquí se aparta; no se envía.
	delete(store.Docs, "report-draft")
	store.Docs["report-attempt"] = []byte(fmt.Sprintf(`{"version":1,"identity":{"issuer":"i","subject":"s"},"account_id":%q,"payload":{"p_contract_version":"testing-center.v1","p_channel":"testers","p_action_text":"prosa","p_expected_text":"x","p_observed_text":"x","p_context_text":"","p_app_version":"1","p_os_family":"windows","p_os_version":"11","p_module":"hub","p_include_diagnostic":false,"p_include_logs":false,"p_diagnostic_payload":null,"p_diagnostic_digest":null,"p_idempotency_key":"draft_%s"},"phase":{"state":"Uncertain"}}`, accountID, strings.Repeat("a", 64)))
	if r := restored(t, store); r.attempt != nil || len(store.Aside) != 1 {
		t.Fatal("cuarentena")
	}
}
