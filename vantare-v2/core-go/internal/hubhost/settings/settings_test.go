package settings

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"vantare/core/internal/hubhost/corpustest"
	"vantare/core/internal/hubhost/filestest"
	"vantare/core/internal/hubhost/module"
)

func TestCorpus(t *testing.T) {
	seen := 0
	for _, m := range corpustest.Messages(t, "settings") {
		seen++
		switch {
		case m.Where == "request" && m.Name == "settings.update":
			corpustest.Roundtrip(t, m.Name, m.Body, &UpdateParams{})
		case m.Where == "request":
			corpustest.Roundtrip(t, m.Name, m.Body, &struct{}{})
		case m.Where == "response":
			corpustest.Roundtrip(t, m.Name, m.Body, &module.Value[View]{})
		case m.Where == "failure" && m.Name == "conflict":
			corpustest.Roundtrip(t, m.Name, m.Body, &Current{})
		default:
			t.Errorf("sin tipo Go: %s %s", m.Where, m.Name)
		}
	}
	if seen < 20 {
		t.Fatal(seen)
	}
}

type rig struct {
	t     *testing.T
	env   module.Env
	files *filestest.Files
}

func newRig(t *testing.T) *rig {
	dir := t.TempDir()
	return &rig{t, module.Env{DataDir: dir, Layout: filepath.Join(dir, "layout.json")}, &filestest.Files{}}
}

func (r *rig) write(name, content string) {
	r.t.Helper()
	if err := os.WriteFile(filepath.Join(r.env.DataDir, name), []byte(content), 0o644); err != nil {
		r.t.Fatal(err)
	}
}

func (r *rig) read(name string) string {
	data, _ := os.ReadFile(filepath.Join(r.env.DataDir, name))
	return string(data)
}

func (r *rig) load() *Settings {
	return Load(r.files, r.env, "1.0.0", nil, func(kind string) (json.RawMessage, bool) {
		return json.RawMessage(`{"kind":"` + kind + `"}`), kind == "delta"
	})
}

func patch(t *testing.T, field, value string) Patch {
	t.Helper()
	var p Patch
	if err := json.Unmarshal([]byte(`{"field":"`+field+`","value":`+value+`}`), &p); err != nil {
		t.Fatal(err)
	}
	return p
}

func kind(err error) string {
	var e *module.Error
	if errors.As(err, &e) {
		return e.Kind
	}
	return ""
}

func TestFreshInstallAndExistingInstallDiffer(t *testing.T) {
	r := newRig(t)
	view := r.load().View()
	if view.General.OnboardingCompleted || !view.General.Toasts || view.Zoom != 100 || view.Revision == "" {
		t.Fatalf("%+v", view)
	}
	r = newRig(t)
	r.write("layout.json", `{"version":1,"instances":[]}`)
	if !r.load().View().General.OnboardingCompleted {
		t.Fatal("an existing layout is an existing install")
	}
}

func TestMigrationFromTheOldDocuments(t *testing.T) {
	r := newRig(t)
	r.write("general.json", `{"density":"compact","startup":true,"onboarding_automatic":1}`)
	r.write("appearance.json", `{"palette":"vantare","contrast":200,"future":1}`)
	r.write("hub-zoom.json", `77`)
	view := r.load().View()
	if view.General.Density != "compact" || view.General.Toasts || view.Appearance.Palette != "classic" ||
		view.Appearance.Contrast != 120 || view.Zoom != 100 || !view.Warning {
		t.Fatalf("%+v", view)
	}
	if r.read("hub-zoom.json.invalid") != "77" || !strings.HasPrefix(r.read("hub-settings.json"), "{\n  \"version\": 2,\n  \"general\": {") {
		t.Fatal(r.read("hub-settings.json"))
	}
}

func TestUnknownFieldsSurviveASave(t *testing.T) {
	r := newRig(t)
	r.write("hub-settings.json", `{"version":3,"zoom":100,"later":{"z":1,"a":2},"general":{"future":true,"startup":true},"appearance":{"glow":[1.50]}}`)
	s := r.load()
	view := s.View()
	if view.Protected || view.General.Toasts {
		t.Fatalf("%+v", view)
	}
	view, err := s.Update(patch(t, "density", `"compact"`), view.Revision)
	if err != nil || view.General.Density != "compact" {
		t.Fatal(err)
	}
	text := r.read("hub-settings.json")
	for _, want := range []string{`"version": 3`, `"future": true`, `"startup": true`, `"glow": [`, `1.50`, "\"later\": {\n    \"a\": 2,\n    \"z\": 1\n  }"} {
		if !strings.Contains(text, want) {
			t.Error(want, text)
		}
	}
}

func TestFutureAndDamagedDocumentsAreNeverOverwritten(t *testing.T) {
	for name, content := range map[string]string{
		"future": `{"version":4}`,
		"text":   `{"version":"2"}`,
	} {
		r := newRig(t)
		r.write("hub-settings.json", content)
		s := r.load()
		view := s.View()
		if name == "future" {
			if !view.Protected {
				t.Fatal(name)
			}
			if _, err := s.Update(patch(t, "zoom", "90"), view.Revision); kind(err) != "protected" {
				t.Fatal(err)
			}
			if r.read("hub-settings.json") != content {
				t.Fatal("overwritten")
			}
		} else if view.Protected || r.read("hub-settings.json.invalid") != content {
			t.Fatal("damaged documents are archived and replaced", view.Protected)
		}
	}
}

func TestAnInvalidZoomIsRepairedWithACopy(t *testing.T) {
	r := newRig(t)
	broken := `{"version":2,"general":{},"appearance":{},"zoom":33}`
	r.write("hub-settings.json", broken)
	s := r.load()
	if view := s.View(); view.Zoom != 100 || !view.Warning {
		t.Fatalf("%+v", view)
	}
	if _, err := s.Update(patch(t, "zoom", "125"), s.View().Revision); err != nil || r.read("hub-settings.json.bak") != broken {
		t.Fatal(err)
	}
}

func TestAConflictKeepsTheEditAndRetryAppliesOnlyIt(t *testing.T) {
	r := newRig(t)
	s := r.load()
	revision := s.View().Revision
	other := r.load()
	if _, err := other.Update(patch(t, "minimized", "true"), revision); err != nil {
		t.Fatal(err)
	}
	_, err := s.Update(patch(t, "density", `"compact"`), revision)
	if kind(err) != "conflict" || !s.View().CanRetry || !s.View().General.Minimized {
		t.Fatal(err, s.View())
	}
	view, err := s.Retry()
	if err != nil || view.General.Density != "compact" || !view.General.Minimized || view.CanRetry {
		t.Fatal(err, view)
	}
	if _, err := s.Update(patch(t, "density", `"balanced"`), revision); kind(err) != "conflict" {
		t.Fatal("stale revision", err)
	}
}

func TestAppearanceIsMirrored(t *testing.T) {
	r := newRig(t)
	s := r.load()
	view, err := s.Update(patch(t, "contrast", "200"), s.View().Revision)
	if err != nil || view.Appearance.Contrast != 120 {
		t.Fatal(err)
	}
	if mirror := r.read("appearance.json"); !strings.HasPrefix(mirror, "{\n  \"paletteVersion\": 1,\n  \"palette\": \"vantare\"") {
		t.Fatal(mirror)
	}
}

func TestTheLayoutKeepsWhatItDoesNotOwn(t *testing.T) {
	r := newRig(t)
	r.write("layout.json", `{"version":2,"instances":[ {"id":"a"} ],"other":{ "x" : 1.50 }}`)
	s := r.load()
	view, err := s.Update(patch(t, "performance", `"economy"`), s.View().Revision)
	if err != nil || view.Track.Level != "economy" || !view.Track.Exists {
		t.Fatal(err, view.Track)
	}
	view, err = s.Update(patch(t, "hideOffTrack", "true"), view.Revision)
	if err != nil || !view.Track.HideOffTrack {
		t.Fatal(err)
	}
	const want = `{"hideOffTrack":true,"instances":[ {"id":"a"} ],"other":{ "x" : 1.50 },"performance":{"level":"economy"},"version":2}`
	if got := r.read("layout.json"); got != want {
		t.Fatal(got)
	}
	// Sin reducedMotion en la disposición, el movimiento es un ajuste del Hub.
	view, err = s.Update(patch(t, "reducedMotion", "true"), view.Revision)
	if err != nil || !view.Appearance.ReducedMotion || r.read("layout.json") != want {
		t.Fatal(err)
	}
}

func TestUnusableLayoutsAreProtected(t *testing.T) {
	for _, content := range []string{"broken", `{"version":9,"instances":[]}`, `{"version":1,"instances":[],"reducedMotion":true}`,
		`{"version":2,"instances":[],"version":2}`, `{"version":2,"instances":[],"performance":{"widgets":{"a":7}}}`} {
		r := newRig(t)
		r.write("layout.json", content)
		s := r.load()
		view := s.View()
		if !view.Track.Protected || !view.Track.Exists {
			t.Error(content)
		}
		if _, err := s.Update(patch(t, "performance", `"high"`), view.Revision); kind(err) != "protected" || r.read("layout.json") != content {
			t.Error(content, err)
		}
	}
}

func TestPatchesAreClosed(t *testing.T) {
	for _, text := range []string{`{"field":"density","value":"x"}`, `{"field":"zoom","value":-1}`, `{"field":"contrast","value":256}`,
		`{"field":"minimized","value":null}`, `{"field":"nope","value":true}`, `{"field":"minimized"}`, `{"field":"minimized","value":true,"x":1}`} {
		var p UpdateParams
		if module.Decode([]byte(`{"patch":`+text+`,"baseRevision":""}`), &p) == nil {
			t.Error(text)
		}
	}
}

type fakeAutostartMotor struct {
	t                 *testing.T
	root              string
	enabled, known    bool
	readErr, writeErr error
	writes            int
}

func (m *fakeAutostartMotor) Autostart(root string) (bool, bool, error) {
	if root != m.root {
		m.t.Fatalf("raíz de lectura = %q", root)
	}
	return m.enabled, m.known, m.readErr
}

func (m *fakeAutostartMotor) SetAutostart(root string, enabled bool) error {
	if root != m.root {
		m.t.Fatalf("raíz de escritura = %q", root)
	}
	m.writes++
	if m.writeErr != nil {
		return m.writeErr
	}
	m.enabled = enabled
	return nil
}

func TestInstalledStartup(t *testing.T) {
	r := newRig(t)
	motor := &fakeAutostartMotor{t: t, root: t.TempDir(), known: true}
	if InstalledStartup("relative", motor) != nil {
		t.Fatal("se habilitó el arranque sin raíz de instalación absoluta")
	}
	s := Load(r.files, r.env, "1.0.0", InstalledStartup(motor.root, motor), nil)
	if got := s.View().Startup; got != (StartupView{Supported: true}) {
		t.Fatal(got)
	}
	const document = "hub-settings.json"
	before := r.read(document)
	for i, value := range []string{"true", "false"} {
		view, err := s.Update(patch(t, "startup", value), s.View().Revision)
		if err != nil || view.Startup != (StartupView{Supported: true, Enabled: value == "true"}) || motor.writes != i+1 {
			t.Fatalf("arranque %s: %+v, %v, %d escrituras", value, view.Startup, err, motor.writes)
		}
	}
	motor.writeErr = errors.New("registro inaccesible")
	if _, err := s.Update(patch(t, "startup", "true"), s.View().Revision); !errors.Is(err, module.ErrIO) {
		t.Fatal(err)
	}
	motor.readErr = errors.New("motor inaccesible")
	if got := s.View().Startup; got != (StartupView{}) {
		t.Fatal(got)
	}
	if _, err := s.Update(patch(t, "startup", "true"), s.View().Revision); !errors.Is(err, module.ErrUnsupported) || motor.writes != 3 {
		t.Fatalf("%v, %d escrituras", err, motor.writes)
	}
	if got := r.read(document); got != before {
		t.Fatalf("el arranque modificó %s: %s", document, got)
	}
}

// Un documento con la apariencia por migrar no se reescribe desde los ajustes.
func TestAPendingSectionIsProtected(t *testing.T) {
	r := newRig(t)
	content := `{"version":3,"zoom":100,"general":{},"appearance":{},"migrationPending":["appearance"]}`
	r.write("hub-settings.json", content)
	s := r.load()
	if _, err := s.Update(patch(t, "contrast", "110"), s.View().Revision); kind(err) != "protected" || r.read("hub-settings.json") != content {
		t.Fatal(err)
	}
}

// El espejo que se vio ilegible sigue sin tocarse tras un conflicto, y lo
// pendiente sobrevive a una relectura.
func TestAConflictKeepsTheProtectedMirrorAndThePendingEdit(t *testing.T) {
	r := newRig(t)
	r.load()
	r.write("appearance.json", `{"paletteVersion":2}`)
	s := r.load()
	revision := s.View().Revision
	const restored = `{"paletteVersion":1}`
	r.write("appearance.json", restored)
	other := r.load()
	if _, err := other.Update(patch(t, "minimized", "true"), revision); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Update(patch(t, "contrast", "110"), revision); kind(err) != "conflict" {
		t.Fatal(err)
	}
	if !s.Refresh().CanRetry {
		t.Fatal("la relectura olvidó lo pendiente")
	}
	if view, err := s.Retry(); err != nil || view.Appearance.Contrast != 110 || r.read("appearance.json") != restored {
		t.Fatal(err, r.read("appearance.json"))
	}
}
