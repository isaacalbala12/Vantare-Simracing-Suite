package report

import (
	"encoding/json"
	"strings"
	"testing"

	"vantare/core/internal/ipc"
	"vantare/core/internal/services"
	. "vantare/core/internal/services/servicestest"
	"vantare/core/internal/services/triage"
)

// Los mismos casos que tests/report-text.test.ts: la pantalla enseña lo que sale.
func TestTheSentTextIsWhatWasWritten(t *testing.T) {
	text := func(action, expected, observed, context string) ipc.ReportFields {
		return ipc.ReportFields{ActionText: action, ExpectedText: expected, ObservedText: observed, ContextText: context, Module: "hub"}
	}
	long := strings.Repeat("palabra ", 20)
	for name, c := range map[string]struct {
		fields      ipc.ReportFields
		title, body string
	}{
		"una caja":         {text("No arranca", "No indicado", "No arranca", "Tipo: Algo falla\n"), "No arranca", "No arranca"},
		"tal cual":         {text("<b>a</b> https://x.invalid", "No indicado", " <b>a</b>\n\nhttps://x.invalid ", ""), "<b>a</b> https://x.invalid", " <b>a</b>\n\nhttps://x.invalid "},
		"título recortado": {text(strings.TrimSpace(long[:80]), "No indicado", long, ""), strings.TrimSpace(long[:80]), long},
		"borrador antiguo": {text("Abrí", "Ver", "No sale", "Tipo: Sugerencia\nDisco D"), "No sale", "No sale\n\nQué hiciste: Abrí\n\nQué esperabas: Ver\n\nContexto: Disco D"},
	} {
		title, body, err := sentText(c.fields)
		if err != nil || title != c.title || body != c.body {
			t.Errorf("%s: %q %q %v", name, title, body, err)
		}
	}
	for name, observed := range map[string]string{"caracteres": strings.Repeat("a", bodyMax+1), "bytes": strings.Repeat("🏁", 513)} {
		if _, _, err := sentText(text("", "", observed, "")); err != services.ErrTooLarge {
			t.Error(name, err)
		}
	}
	if _, _, err := sentText(text("", "", strings.Repeat("ñ", bodyMax), "")); err != nil {
		t.Error(err)
	}
}

// Un intento sin recibo de la versión anterior se repite byte a byte.
func TestAnAttemptSavedWithoutTextIsRetriedUnchanged(t *testing.T) {
	for _, log := range []bool{false, true} {
		s, store := Start(t, Reply{200, granted}, Reply{503, "{}"}, Reply{200, receipt}), NewStore()
		q := request(t, s)
		r := restored(t, store)
		var collect Collect
		if log {
			collect = packets(t)
		}
		preview, err := r.Prepare(q, draft(t, store, fields), env, nil, collect)
		if err != nil {
			t.Fatal(err)
		}
		_, _, err = r.Send(q, preview.ID, store)
		IsErr(t, err, services.ErrUncertain)
		old := *r.attempt
		old.Payload.ActionText, old.Payload.ExpectedText, old.Payload.ObservedText = actionFixed, reviewFixed, reviewFixed
		if err := saveAttempt(store, old); err != nil {
			t.Fatal(err)
		}
		r = restored(t, store)
		retry, err := r.PrepareRetry(q, "testers")
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err = r.Send(q, retry.ID, store); err != nil {
			t.Fatal(err)
		}
		var body struct{ Title, Body string }
		_ = json.Unmarshal([]byte(s.Requests()[2].Body), &body)
		want := [2]string{actionFixed, reviewFixed}
		if log {
			want = [2]string{triage.LocalText, triage.LocalText}
		}
		if [2]string{body.Title, body.Body} != want {
			t.Error(log, body)
		}
	}
}
