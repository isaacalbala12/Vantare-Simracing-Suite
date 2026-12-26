package triage

import (
	"strings"
	"testing"

	"vantare/core/internal/services"
)

func TestAFailedPreparationDropsThePreviousPreview(t *testing.T) {
	triage := Triage{observe: seen}
	if _, err := triage.Prepare("a", "testers", Input{Consent: true}, 100); err != nil {
		t.Fatal(err)
	}
	_, err := triage.Prepare("a", "testers", Input{}, 100)
	if err != services.ErrDenied || triage.prepared != nil {
		t.Fatal("queda una vista previa enviable", err)
	}
}

func TestThePacketHasNoSessionIDAndFewOverlays(t *testing.T) {
	triage := Triage{observe: seen}
	preview, err := triage.Prepare("a", "testers", Input{Consent: true}, 100)
	if err != nil || !strings.Contains(string(preview.Packet.Context), `"posthog_session_id":null`) {
		t.Fatal(err, string(preview.Packet.Context))
	}
	many := []any{"OBS", "OBS", "SimHub", "Vantare", "CrewChief", "Streamlabs", "OBS"}
	if got := System(map[string]any{"overlays_active": many})["overlays_active"].([]any); len(got) != 5 {
		t.Fatal(got)
	}
}
