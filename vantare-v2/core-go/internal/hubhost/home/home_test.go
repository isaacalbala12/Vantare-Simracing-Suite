package home

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
	"vantare/core/internal/hubhost/module"

	"vantare/core/internal/hubhost/analysis"
	"vantare/core/internal/hubhost/corpustest"
	"vantare/core/internal/ipc"
	"vantare/core/internal/launcher"
)

func TestCorpus(t *testing.T) {
	for _, m := range corpustest.Messages(t, "home") {
		if m.Where == "request" {
			corpustest.Roundtrip(t, m.Name, m.Body, &struct{}{})
			continue
		}
		// El mismo contrato lleva las marcas, que las atiende Análisis.
		if m.Name == "homeMarks" {
			corpustest.Roundtrip(t, m.Name, m.Body, &module.Value[analysis.MarksView]{})
			continue
		}
		corpustest.Roundtrip(t, m.Name, m.Body, &module.Value[View]{})
	}
}

func TestViewOfAFreshHub(t *testing.T) {
	dir := t.TempDir()
	r := Reader{Launcher: filepath.Join(dir, "launcher.json"), Layout: filepath.Join(dir, "layout.json"),
		Document: func(string) (map[string]json.RawMessage, bool, error) { return nil, false, nil }}
	v := r.View(Sim{})
	if v.Protected || len(v.Profiles) != 0 || v.Favorite != nil || v.Layout.State != "missing" || v.Launch.Kind != "idle" {
		t.Fatalf("%+v", v)
	}
	now := time.Now()
	if r.Changed(true, now, Sim{}) == nil || r.Changed(true, now.Add(time.Second), Sim{}) != nil {
		t.Fatal("avisos")
	}
	if r.Changed(true, now.Add(2*time.Second), Sim{Connected: true}) == nil {
		t.Fatal("cambio de simulador")
	}
	if err := os.WriteFile(r.Launcher, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if !r.View(Sim{}).Protected {
		t.Fatal("documento dañado")
	}
}

func TestFavoriteByName(t *testing.T) {
	d := launcher.Document{}
	for _, p := range []struct {
		id, name string
		favorite bool
	}{{"other", "A", false}, {"second", "Z", true}, {"first", "B", true}} {
		profile := launcher.NewProfile(p.id, p.name)
		profile.Favorite = p.favorite
		d.Profiles = append(d.Profiles, profile)
	}
	if got := Favorite(&d); got == nil || *got != "first" {
		t.Fatal(got)
	}
}

func TestLayoutBoxes(t *testing.T) {
	view, ok := project(map[string]json.RawMessage{
		"canvasResolution": json.RawMessage(`{"width":2560,"height":1440}`),
		"instances": json.RawMessage(`[{"x":1.5,"y":-2,"opacity":0.5,"settings":{"kind":"delta"},"geometry":{"size":{"width":10,"height":20}}},
			{"x":0,"y":0,"visible":false,"settings":{"kind":"delta"}},{"x":99999,"y":0,"settings":{"kind":"delta"}},{"bad":1}]`),
	})
	if !ok || view.Width != 2560 || len(view.Widgets) != 1 || view.Widgets[0] != (Widget{"delta", 2, -2, 10, 20, 50}) {
		t.Fatalf("%v %+v", ok, view)
	}
	if _, ok := project(map[string]json.RawMessage{}); ok {
		t.Fatal("sin instancias")
	}
}

type photos struct {
	demands []ipc.Demand
	fail    bool
}

func (p *photos) SetDemand(d ipc.Demand) error {
	p.demands = append(p.demands, d)
	if p.fail {
		return errors.New("no")
	}
	return nil
}
func (*photos) NextPhoto() *ipc.Photo { return nil }

func TestDemandRetriesAndLeaves(t *testing.T) {
	p, w, now := &photos{fail: true}, watcher{}, time.Now()
	w.status(p, true, false, now)
	w.status(p, true, false, now.Add(499*time.Millisecond))
	p.fail = false
	w.status(p, true, false, now.Add(500*time.Millisecond))
	w.status(p, true, false, now.Add(time.Second))
	w.status(p, true, true, now.Add(time.Second))
	if len(p.demands) != 3 || p.demands[1].IsEmpty() || !p.demands[2].IsEmpty() {
		t.Fatal(p.demands)
	}
}

func TestAnOldPhotoSaysNothing(t *testing.T) {
	now := time.Now()
	w := watcher{demand: demand{active: true}, sim: Sim{Connected: true}, lastPhoto: now}
	for age, connected := range map[time.Duration]bool{photoFresh - time.Millisecond: true, photoFresh: false} {
		if got := w.status(&photos{}, true, false, now.Add(age)); got.Connected != connected {
			t.Error(age, got)
		}
	}
}

func TestMoreProfilesThanTheLimitAreProtected(t *testing.T) {
	path := filepath.Join(t.TempDir(), "launcher.json")
	for count, protected := range map[int]bool{128: false, 129: true} {
		d := launcher.DefaultDocument()
		d.Profiles = nil
		for i := range count {
			d.Profiles = append(d.Profiles, launcher.NewProfile(fmt.Sprintf("p%d", i), "P"))
		}
		data, err := json.Marshal(d)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
		var v View
		if profiles(path, &v); v.Protected != protected {
			t.Error(count, v.Protected)
		}
	}
}
