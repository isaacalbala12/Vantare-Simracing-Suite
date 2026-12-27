package triage

import (
	"encoding/json"
	"strings"
	"testing"

	"vantare/core/internal/ipc"
	"vantare/core/internal/jsonx"
	"vantare/core/internal/services"
)

func TestThereIsNoPreviewWithoutConsent(t *testing.T) {
	triage := Triage{observe: seen}
	if _, err := triage.Prepare("testers", Input{}, 100); err != services.ErrDenied {
		t.Fatal(err)
	}
}

func TestThePacketHasNoSessionIDAndFewOverlays(t *testing.T) {
	triage := Triage{observe: seen}
	preview, err := triage.Prepare("testers", Input{Consent: true}, 100)
	if err != nil || !strings.Contains(string(preview.Packet.Context), `"posthog_session_id":null`) {
		t.Fatal(err, string(preview.Packet.Context))
	}
	many := []any{"OBS", "OBS", "SimHub", "Vantare", "CrewChief", "Streamlabs", "OBS"}
	if got := System(map[string]any{"overlays_active": many})["overlays_active"].([]any); len(got) != 5 {
		t.Fatal(got)
	}
}

// Una ruta con el usuario de Windows, venga por donde venga, no llega al sobre.
func TestNoWindowsUserPathReachesTheEnvelope(t *testing.T) {
	const path = `C:\Users\Ada\AppData\Local\Vantare`
	version := path
	triage := Triage{observe: func(bool) (observed, error) {
		return observed{Game: "lmu", GameVersion: &version, System: map[string]any{
			"os":              map[string]any{"name": path, "version": path, "build": path, "home": path},
			"cpu":             map[string]any{"name": path, "cores": json.Number("8")},
			"gpu":             []any{map[string]any{"name": path, "driver_version": path}},
			"overlays_active": []any{path, "OBS"}, "path": path,
		}}, nil
	}}
	triage.Record(100, true, path)
	report := map[string]string{"kind": "bug"}
	build := func(p *ipc.TriagePacket) (ipc.ReportV2, error) {
		return Envelope(p, "testers", LocalText, LocalText, report)
	}
	packet, err := triage.Collect("testers", ReportItems, 100, build)
	if err != nil {
		t.Fatal(err)
	}
	envelope, err := build(&packet)
	if err != nil {
		t.Fatal(err)
	}
	data, err := jsonx.Marshal(envelope)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	for _, private := range []string{"Ada", "Users", "AppData"} {
		if strings.Contains(text, private) {
			t.Error(private, text)
		}
	}
	// Lleva algo de verdad: si no, la prueba no diría nada.
	if len(packet.Attachments) != 1 || !strings.Contains(text, "OBS") || !strings.Contains(text, "ServicesCommandFailure") {
		t.Fatal(text)
	}
}
