package triage

import (
	"strings"
	"testing"

	"vantare/core/internal/ipc"
	"vantare/core/internal/services"
	"vantare/core/internal/services/bridge"
	. "vantare/core/internal/services/servicestest"
	"vantare/core/internal/services/servicestest/fixture"
)

func TestTesterTextAndLocalLogAreBounded(t *testing.T) {
	triage := Triage{observe: seen}
	_, err := triage.Prepare("a", "testers", Input{Consent: true, Title: strings.Repeat("ñ", 120), Body: strings.Repeat("ñ", 1000)}, 100)
	if err != nil {
		t.Fatal(err)
	}
	for _, in := range []Input{{Body: strings.Repeat("a", 1001)}, {Title: "a\x00"}, {Body: "\x00"}} {
		in.Consent = true
		_, err := triage.Prepare("a", "testers", in, 100)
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
		if version(v) != other {
			t.Error(v)
		}
	}
	clean := system(map[string]any{"os": map[string]any{"name": "Ada OS", "build": "ada-pc"}})["os"].(map[string]any)
	if clean["name"] != other || clean["build"] != other {
		t.Fatal(clean)
	}
}

func TestAPreviewOnlyServesItsAccount(t *testing.T) {
	const account = `{"version":1,"account_id":"15350000-0000-0000-0000-000000000002","data_access_token":"data-fixture","expires_at":160}`
	s := Start(t, Reply{200, account})
	a, h := fixture.Account(t, s), HTTP(t)
	authorize, _ := services.ParseURL(s.URL("functions/v1/native-account-authorize"))
	cfg := &bridge.Config{Authorize: authorize, Supabase: s.Base, AnonKey: "public-fixture"}
	session, err := cfg.Open(h, a, 100)
	if err != nil {
		t.Fatal(err)
	}
	triage := Triage{observe: seen}
	preview, err := triage.Prepare("otra-cuenta", "testers", Input{Consent: true, Selection: ipc.TriageSelection{}}, 100)
	if err != nil {
		t.Fatal(err)
	}
	_, err = triage.Send(session.Request(h, cfg, a, 100), "testers", preview.ID, 100)
	IsErr(t, err, services.ErrConflict)
	if len(s.Requests()) != 1 {
		t.Fatal("nada enviado")
	}
}
