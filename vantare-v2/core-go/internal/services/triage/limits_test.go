package triage

import (
	"strings"
	"testing"

	"vantare/core/internal/services"
	. "vantare/core/internal/services/servicestest"
)

func TestTesterTextAndLocalLogAreBounded(t *testing.T) {
	triage := Triage{observe: seen}
	_, err := triage.Prepare("testers", Input{Consent: true, Title: strings.Repeat("ñ", 120), Body: strings.Repeat("ñ", 1000)}, 100)
	if err != nil {
		t.Fatal(err)
	}
	for _, in := range []Input{{Body: strings.Repeat("a", 1001)}, {Title: "a\x00"}, {Body: "\x00"}} {
		in.Consent = true
		_, err := triage.Prepare("testers", in, 100)
		IsErr(t, err, services.ErrProtocol)
	}
	for range logLimit + 1 {
		triage.Record(100, false, "request")
	}
	if len(triage.logs) != 2000 {
		t.Fatal(len(triage.logs))
	}
	triage.Record(100+1800, false, "request")
	triage.Record(100+1801, false, "request")
	if len(triage.logs) != 2 || len(triage.recent(100+1800+1801)) != 1 {
		t.Fatal("media hora", len(triage.logs))
	}
}

func TestObservationIsAClosedSmallShape(t *testing.T) {
	long := strings.Repeat("v", 121)
	for name, o := range map[string]observed{
		"sistema grande": {Game: "none", System: strings.Repeat("a", 4096)},
		"juego ajeno":    {Game: "iracing"},
		"versión larga":  {Game: "lmu", GameVersion: &long},
	} {
		if o.valid() == nil {
			t.Error(name)
		}
	}
	if err := (observed{Game: "acc"}).valid(); err != nil {
		t.Fatal(err)
	}
	for _, v := range []string{"1.0.0-ada", "1.0.0+ada"} {
		if Version(v) != other {
			t.Error(v)
		}
	}
	clean := System(map[string]any{"os": map[string]any{"name": "Ada OS", "build": "ada-pc"}})["os"].(map[string]any)
	if clean["name"] != other || clean["build"] != other {
		t.Fatal(clean)
	}
}
