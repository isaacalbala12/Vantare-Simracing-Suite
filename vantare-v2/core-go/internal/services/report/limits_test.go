package report

import (
	"encoding/json"
	"strings"
	"testing"

	"vantare/core/internal/ipc"
	"vantare/core/internal/services"
	. "vantare/core/internal/services/servicestest"
)

func TestDraftLimits(t *testing.T) {
	ok := ipc.ReportDraft{SchemaVersion: 1, IdempotencyKey: "draft_" + strings.Repeat("a", 64), Fields: fields}
	shot := ipc.ScreenshotPreview{ID: "a", Jpeg: "x", Width: 1, Height: 1, ByteSize: 1}
	if err := draftValid(ok, true); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		change func(*ipc.ReportDraft)
		want   error
	}{
		"nul":          {func(d *ipc.ReportDraft) { d.Fields.ContextText = "\x00" }, services.ErrTooLarge},
		"campo":        {func(d *ipc.ReportDraft) { d.Fields.ContextText = strings.Repeat("a", 4097) }, services.ErrTooLarge},
		"esquema":      {func(d *ipc.ReportDraft) { d.SchemaVersion = 2 }, services.ErrProtocol},
		"en blanco":    {func(d *ipc.ReportDraft) { d.Fields.ObservedText = " \n" }, services.ErrProtocol},
		"cuatro fotos": {func(d *ipc.ReportDraft) { d.Screenshots = []ipc.ScreenshotPreview{shot, shot, shot, shot} }, services.ErrTooLarge},
		"documento": {func(d *ipc.ReportDraft) {
			big := shot
			big.Jpeg = strings.Repeat("a", 14*1024)
			d.Screenshots = []ipc.ScreenshotPreview{big, big, big}
			d.Fields.ContextText = strings.Repeat("\x01", 4096)
		}, services.ErrTooLarge},
	} {
		d := ok
		c.change(&d)
		if err := draftValid(d, true); err != c.want {
			t.Error(name, err)
		}
	}
}

func TestConsentIsForThatPreviewThatAccountAndThatReport(t *testing.T) {
	s, store := Start(t, Reply{200, granted}, Reply{503, "{}"}), NewStore()
	q := request(t, s)
	r := restored(t, store)
	d := draft(t, store, fields)
	prepare(t, r, q, d)
	_, _, err := r.Send(q, "otra-vista", store)
	IsErr(t, err, services.ErrCanceled)
	late := prepare(t, r, q, d)
	if left := r.consent.deadline; left.IsZero() || consentLifetime.Minutes() != 3 {
		t.Fatal("plazo")
	}
	r.consent.deadline = r.consent.deadline.Add(-consentLifetime)
	_, _, err = r.Send(q, late.ID, store)
	IsErr(t, err, services.ErrCanceled)
	// Otra cuenta no envía ni corrige el intento pendiente.
	preview := prepare(t, r, q, d)
	r.consent.attempt.AccountID = "15350000-0000-0000-0000-000000000009"
	_, _, err = r.Send(q, preview.ID, store)
	IsErr(t, err, services.ErrCanceled)
	preview = prepare(t, r, q, d)
	r.consent.generation++
	_, _, err = r.Send(q, preview.ID, store)
	IsErr(t, err, services.ErrCanceled)
	_, _, err = r.Send(q, prepare(t, r, q, d).ID, store)
	IsErr(t, err, services.ErrUncertain)
	r.attempt.AccountID = "15350000-0000-0000-0000-000000000009"
	_, err = r.Prepare(q, d, env, nil, nil)
	IsErr(t, err, services.ErrAuthentication)
	// Lo confirmado no se vuelve a enviar.
	r.attempt.AccountID = accountID
	r.attempt.Phase = phase{confirmed, &ipc.ReportReceipt{}}
	_, err = r.Prepare(q, d, env, nil, nil)
	IsErr(t, err, services.ErrConflict)
	if len(s.Requests()) != 2 {
		t.Fatal("un solo envío", len(s.Requests()))
	}
}

func TestEnvironmentAndReceiptAreClosed(t *testing.T) {
	d := ipc.ReportDraft{SchemaVersion: 1, IdempotencyKey: "draft_" + strings.Repeat("a", 64), Fields: fields}
	for _, e := range []Environment{{Channel: "master", AppVersion: "1", OSVersion: "11"},
		{Channel: "testers", AppVersion: strings.Repeat("1", 33), OSVersion: "11"},
		{Channel: "testers", AppVersion: "1", OSVersion: strings.Repeat("1", 65)}} {
		_, err := newSubmission(d, e)
		IsErr(t, err, services.ErrDenied)
	}
	var got ipc.ReportReceipt
	json.Unmarshal([]byte(receipt[1:len(receipt)-1]), &got)
	if !validReceipt(&got) {
		t.Fatal("válido")
	}
	got.CreatedAt = "2026-10-14T00:00:00." + strings.Repeat("0", 60) + "Z"
	if validReceipt(&got) {
		t.Fatal("fecha sin tope")
	}
}
