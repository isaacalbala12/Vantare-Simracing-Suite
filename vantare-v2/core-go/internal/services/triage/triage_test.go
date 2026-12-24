package triage

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"vantare/core/internal/ipc"
	"vantare/core/internal/jsonx"
	"vantare/core/internal/services"
	"vantare/core/internal/services/bridge"
	. "vantare/core/internal/services/servicestest"
	"vantare/core/internal/services/servicestest/fixture"
)

func TestEmbeddedCopiesMatchTheSources(t *testing.T) {
	for source, embedded := range map[string][]byte{
		"../../../../native/services/src/triage/capture.ps1":  script,
		"../../../../../tools/triage/structured-catalog.json": catalogJSON,
	} {
		data, err := os.ReadFile(source)
		if err != nil {
			t.Fatal(err)
		}
		clean := func(b []byte) string { return strings.ReplaceAll(string(b), "\r\n", "\n") }
		if clean(data) != clean(embedded) {
			t.Error(source)
		}
	}
}

func seen(system bool) (observed, error) {
	o := observed{System: map[string]any{}, Game: "none"}
	if system {
		o.System = map[string]any{"os": map[string]any{"name": "Windows", "version": "10.0.1", "user": "private"},
			"cpu": map[string]any{"cores": json.Number("8"), "name": "private"}, "gpu": []any{map[string]any{"driver_version": "private"}},
			"overlays_active": []any{"OBS", "private"}, "hostname": "private"}
	}
	return o, nil
}

var everything = ipc.TriageSelection{Items: []ipc.TriageItem{ipc.TriageItemSystem, ipc.TriageItemSession, ipc.TriageItemAppLog}}

func TestPacketKeepsProseAndUnknownValuesLocal(t *testing.T) {
	triage := Triage{observe: seen}
	for i := range 2100 {
		triage.Record(1000+uint64(i/10), i%2 == 0, "triage-prepare")
	}
	if len(triage.logs) > logLimit {
		t.Fatal("sin tope")
	}
	preview, err := triage.Prepare("account", "testers", Input{Title: "private title", Body: "private body", Selection: everything, Consent: true}, 1300)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := jsonx.Marshal(preview)
	text := string(data)
	if strings.Contains(text, "private") || preview.Packet.Title != localTextLabel || !strings.Contains(text, `"version":"10.0.1"`) ||
		!strings.Contains(text, `"overlays_active":["OBS"]`) || !strings.Contains(text, `"accepted_at":"1970-01-01T00:21:40+00:00"`) {
		t.Fatal(text)
	}
	body, _ := report(&preview.Packet, "testers")
	wire, _ := jsonx.Marshal(body)
	if len(wire) > services.RequestLimit || len(preview.Packet.Attachments) != 1 ||
		preview.Packet.Attachments[0].Sha256 != services.ContentHash([]byte(preview.Packet.Attachments[0].Content)) {
		t.Fatal(len(wire))
	}
	for _, c := range []struct {
		channel string
		input   Input
		want    error
	}{{"testers", Input{}, services.ErrDenied}, {"master", Input{Consent: true}, services.ErrDenied},
		{"testers", Input{Consent: true, Title: strings.Repeat("a", 121)}, services.ErrProtocol}} {
		_, err := triage.Prepare("account", c.channel, c.input, 1300)
		IsErr(t, err, c.want)
	}
}

func TestOversizedAttachmentKeepsItsTail(t *testing.T) {
	packet := ipc.TriagePacket{ID: "15940000-0000-4000-8000-000000000001", Title: "t", Body: "t", Context: []byte(`{}`),
		Attachments: []ipc.TriageAttachment{{Kind: "app_log", Content: strings.Repeat("ñ\n", 60_000) + "FIN"}}}
	if err := fitHTTPBudget(&packet, "testers"); err != nil {
		t.Fatal(err)
	}
	body, _ := report(&packet, "testers")
	wire, _ := jsonx.Marshal(body)
	a := packet.Attachments[0]
	if len(wire) > services.RequestLimit || len(wire) < services.RequestLimit-8 || !strings.HasSuffix(a.Content, "FIN") ||
		a.Sha256 != services.ContentHash([]byte(a.Content)) {
		t.Fatal(len(wire))
	}
}

func TestSendRepeatsTheExactPacket(t *testing.T) {
	const account = `{"version":1,"account_id":"15350000-0000-0000-0000-000000000002","data_access_token":"data-fixture","expires_at":160}`
	s := Start(t, Reply{200, account}, Reply{503, "{}"}, Reply{200, "null"}, Reply{200, `{"questionnaires":[],"contributions":[]}`})
	a, h := fixture.Account(t, s), HTTP(t)
	authorize, _ := services.ParseURL(s.URL("functions/v1/native-account-authorize"))
	cfg := &bridge.Config{Authorize: authorize, Supabase: s.Base, AnonKey: "public-fixture"}
	session, err := cfg.Open(h, a, 100)
	if err != nil {
		t.Fatal(err)
	}
	request := session.Request(h, cfg, a, 100)
	triage := Triage{observe: seen}
	preview, err := triage.Prepare(session.AccountID(), "testers", Input{Consent: true}, 100)
	if err != nil {
		t.Fatal(err)
	}
	_, err = triage.Send(request, "nightly", preview.ID, 100)
	IsErr(t, err, services.ErrConflict)
	_, err = triage.Send(request, "testers", preview.ID, 100+previewTTL)
	IsErr(t, err, services.ErrConflict)
	_, err = triage.Send(request, "testers", preview.ID, 100)
	IsErr(t, err, services.ErrOffline)
	if _, err = triage.Send(request, "testers", preview.ID, 101); err != nil {
		t.Fatal(err)
	}
	if sent := s.Requests(); sent[1].Body != sent[2].Body || !strings.Contains(sent[1].Body, `"variant":"triage"`) {
		t.Fatal("reintento exacto")
	}
	_, err = triage.Send(request, "testers", preview.ID, 101)
	IsErr(t, err, services.ErrConflict)
}

func TestChildProcess(t *testing.T) {
	switch os.Getenv("VANTARE_TRIAGE_PROCESS_FIXTURE") {
	case "":
		return
	case "blocked":
		time.Sleep(time.Minute)
	case "large":
		os.Stdout.Write(bytes.Repeat([]byte("x"), 1<<20))
	case "success":
		data, _ := io.ReadAll(os.Stdin)
		os.Stdout.WriteString("got:" + string(data))
	}
	os.Exit(0)
}

func TestProcessBoundaries(t *testing.T) {
	child := func(mode string) func(context.Context) *exec.Cmd {
		return func(ctx context.Context) *exec.Cmd {
			c := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestChildProcess$")
			c.Env = append(os.Environ(), "VANTARE_TRIAGE_PROCESS_FIXTURE="+mode)
			return c
		}
	}
	_, err := run(child("large"), bytes.Repeat([]byte("i"), 1<<20), 30*time.Second)
	IsErr(t, err, services.ErrTooLarge)
	_, err = run(child("blocked"), bytes.Repeat([]byte("i"), 1<<20), time.Second)
	IsErr(t, err, services.ErrOffline)
	out, err := run(child("success"), []byte("synthetic"), 30*time.Second)
	if err != nil || string(out) != "got:synthetic\n" {
		t.Fatal(string(out), err)
	}
}
