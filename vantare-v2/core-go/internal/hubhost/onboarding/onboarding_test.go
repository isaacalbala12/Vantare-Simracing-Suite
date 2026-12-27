package onboarding

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"unicode/utf16"

	"vantare/core/internal/hubhost/corpustest"
	"vantare/core/internal/hubhost/module"
)

func TestCorpus(t *testing.T) {
	for _, m := range corpustest.Messages(t, "onboarding") {
		var v any
		switch {
		case m.Name == "onboarding.finish" && m.Where == "request":
			v = &Finish{}
		case m.Where == "request":
			v = &struct{}{}
		case m.Name == "onboardingConflict":
			v = &conflict{}
		case m.Name == "onboarding.get", m.Name == "onboarding.finish":
			v = &module.Value[View]{}
		default:
			v = &accepted{}
		}
		corpustest.Roundtrip(t, m.Name, m.Body, v)
	}
}

func TestFinishNeedsNullableLayoutRevision(t *testing.T) {
	text := `{"kit":["delta"],"level":"balanced","show":false,"baseRevision":"x","layoutRevision":null}`
	if err := module.Decode([]byte(text), &Finish{}); err != nil {
		t.Fatal(err)
	}
	if module.Decode([]byte(strings.Replace(text, `,"layoutRevision":null`, "", 1)), &Finish{}) == nil {
		t.Fatal("aceptada sin layoutRevision")
	}
}

func TestKit(t *testing.T) {
	all := []WidgetKind{}
	free := 0
	for _, w := range Widgets {
		all = append(all, w.Kind)
		if w.Free {
			free++
		}
	}
	if ValidKit(nil) || !ValidKit(all) || ValidKit([]WidgetKind{"delta", "delta"}) || free != 4 {
		t.Fatal("kit")
	}
}

func TestPrivateExitNeedsTheLastWriteToFail(t *testing.T) {
	ready := Consent{CrashesDecided: true, UsageDecided: true}
	var p PrivateExit
	if p.skip(true) {
		t.Fatal("sin fallo")
	}
	for _, e := range []error{module.ErrIO, module.ErrProtected, module.ErrBusy} {
		p.Record(e)
		if !p.canSkip(true) || p.canSkip(false) || p.canFinish(ready) {
			t.Fatal(e)
		}
	}
	for _, e := range []error{module.ErrDenied, &module.Error{Kind: "privacyConflict"}, nil} {
		p.Record(e)
		if p.canSkip(true) {
			t.Fatal(e)
		}
	}
	if !p.canFinish(ready) {
		t.Fatal("finish")
	}
	p.Record(module.ErrIO)
	p.refresh(ready, false)
	if !p.canFinish(ready) {
		t.Fatal("refresh")
	}
	p.Record(module.ErrIO)
	if !p.skip(true) || p.canFinish(ready) || p.skip(true) {
		t.Fatal("skip")
	}
	for _, c := range []Consent{{CrashesDecided: true}, {true, true, true, false, false}, {true, true, false, true, false}, {true, true, false, false, true}} {
		if c.Ready() {
			t.Fatalf("%+v", c)
		}
	}
}

func TestRecommendation(t *testing.T) {
	n := func(v uint32) *uint32 { return &v }
	for i, c := range []struct {
		e    Equipment
		want PerformanceLevel
	}{
		{Equipment{ramBytes: 8<<30 - 1, RAMGb: n(8)}, Economy},
		{Equipment{Cores: n(4), RAMGb: n(32)}, Economy},
		{Equipment{Cores: n(5), RAMGb: n(7)}, Economy},
		{Equipment{Cores: n(5), RAMGb: n(8)}, Balanced},
		{Equipment{}, Balanced},
	} {
		if c.e.RecommendedLevel() != c.want {
			t.Errorf("caso %d", i)
		}
	}
}

func TestHardwareLabels(t *testing.T) {
	name := utf16.Encode([]rune("  RTX\n 3070\x7f \x00basura"))
	if got := gpuLabel(0, name); got == nil || *got != "RTX 3070" {
		t.Fatal(got)
	}
	if gpuLabel(2, name) != nil || gpuLabel(6, name) != nil || gpuLabel(0, []uint16{0xd800, 0}) != nil || gpuLabel(0, []uint16{9, 9}) != nil {
		t.Fatal("adaptador")
	}
	for _, s := range []string{"", " ", "\x00\x7f"} {
		if cpuLabel(s) != nil {
			t.Fatal(s)
		}
	}
	if got := cpuLabel(strings.Repeat("a", CPULimit+1)); len(*got) != CPULimit {
		t.Fatal(len(*got))
	}
}

func TestCoreRecords(t *testing.T) {
	b := make([]byte, 96)
	binary.LittleEndian.PutUint32(b[4:], 48)
	binary.LittleEndian.PutUint32(b[52:], 48)
	if got := countCores(b); got == nil || *got != 2 {
		t.Fatal(got)
	}
	if countCores(b[:95]) != nil || countCores(make([]byte, 8)) != nil || countCores(nil) != nil {
		t.Fatal("truncado")
	}
}

type fakeSettings struct{ finished int }

func (*fakeSettings) Onboarding() (bool, string)    { return false, "r" }
func (*fakeSettings) Layout() (bool, *string)       { return false, nil }
func (f *fakeSettings) Finish(Finish) (bool, error) { f.finished++; return false, nil }
func (*fakeSettings) Simulators() ([2]bool, bool)   { return [2]bool{}, false }

type fakePrivacy struct{ consent Consent }

func (p fakePrivacy) Consent() Consent  { return p.consent }
func (fakePrivacy) PrivateActive() bool { return false }
func (fakePrivacy) EnterPrivate() error { return nil }

type fakeHost struct {
	module.Host
	observed module.Observed
}

func (h *fakeHost) Observed() *module.Observed { return &h.observed }

// Sin los dos consentimientos confirmados no se guarda nada.
func TestFinishNeedsConfirmedConsents(t *testing.T) {
	body := json.RawMessage(`{"method":"onboarding.finish","kit":["delta"],"level":"balanced","show":false,"baseRevision":"r","layoutRevision":null}`)
	for name, c := range map[string]struct {
		consent Consent
		saved   int
	}{
		"ninguno":     {},
		"solo uno":    {consent: Consent{CrashesDecided: true}},
		"confirmados": {consent: Consent{CrashesDecided: true, UsageDecided: true}, saved: 1},
	} {
		s := &fakeSettings{}
		m := &Module{Settings: s, Privacy: fakePrivacy{c.consent}, Launcher: s}
		_, err := m.Request(&fakeHost{}, 1, "onboarding.finish", body)
		if s.finished != c.saved || (err == nil) != (c.saved == 1) {
			t.Error(name, s.finished, err)
		}
	}
}

// Un valor de más no es un rechazo que se conteste: cierra la sesión, como en Rust.
func TestAnUnknownValueClosesTheSession(t *testing.T) {
	for _, body := range []string{
		`{"method":"onboarding.finish","kit":["delta"],"level":"turbo","show":false,"baseRevision":"r","layoutRevision":null}`,
		`{"method":"onboarding.finish","kit":["radar"],"level":"balanced","show":false,"baseRevision":"r","layoutRevision":null}`,
	} {
		s := &fakeSettings{}
		m := &Module{Settings: s, Privacy: fakePrivacy{Consent{CrashesDecided: true, UsageDecided: true}}, Launcher: s}
		_, err := m.Request(&fakeHost{}, 1, "onboarding.finish", json.RawMessage(body))
		var answered *module.Error
		if err == nil || errors.As(err, &answered) || s.finished != 0 {
			t.Error(body, err)
		}
	}
}
