package settings

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"vantare/core/internal/hubhost/onboarding"
)

// Los bytes congelados que también compara Rust.
func frozen(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile("../../../../native/hub-host/fixtures/writer-bytes/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestSettingsAndAppearanceBytes(t *testing.T) {
	r := newRig(t)
	want := frozen(t, "hub-settings.json")
	r.write("hub-settings.json", strings.NewReplacer(`"zoom": 125`, `"zoom": 100`, `"contrast": 110`, `"contrast": 100`).Replace(want))
	s := r.load()
	for _, p := range []Patch{patch(t, "zoom", "125"), patch(t, "contrast", "110")} {
		if _, err := s.Update(p, s.View().Revision); err != nil {
			t.Fatal(err)
		}
	}
	if got := r.read("hub-settings.json"); got != want {
		t.Error(got)
	}
	if got := r.read("appearance.json"); got != frozen(t, "appearance.json") {
		t.Error(got)
	}
}

func TestOnboardingLayoutBytes(t *testing.T) {
	var factory struct {
		Widgets map[string]struct{ Settings json.RawMessage }
	}
	data, err := os.ReadFile("../../../../native/hub-host/data/widget-defaults.json")
	if err != nil || json.Unmarshal(data, &factory) != nil {
		t.Fatal(err)
	}
	r := newRig(t)
	r.write("layout.json", `{"version":1,"instances":[]}`)
	s := r.load()
	s.widgets = func(kind string) (json.RawMessage, bool) {
		w, ok := factory.Widgets[kind]
		return w.Settings, ok
	}
	_, revision := s.Layout()
	if done, err := s.applyKit([]onboarding.WidgetKind{"pedals"}, "balanced", revision); !done || err != nil {
		t.Fatal(done, err)
	}
	if got := r.read("layout.json"); got != frozen(t, "onboarding-layout.json") {
		t.Error(got)
	}
}
