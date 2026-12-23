package settings

import (
	"encoding/json"
	"strings"
	"testing"
	"vantare/core/internal/hubhost/filestest"
	"vantare/core/internal/hubhost/module"

	"vantare/core/internal/hubhost/onboarding"
)

func choice(s *Settings, kit ...onboarding.WidgetKind) onboarding.Finish {
	_, revision := s.Onboarding()
	_, layout := s.Layout()
	return onboarding.Finish{Kit: kit, Level: "balanced", Show: true, BaseRevision: revision, LayoutRevision: layout}
}

func TestAnAbsentDesignCompletesWithoutCreatingIt(t *testing.T) {
	r := newRig(t)
	s := r.load()
	c := choice(s, "delta")
	if conflict, err := s.Finish(c); conflict || err != nil {
		t.Fatal(conflict, err)
	}
	if done, _ := s.Onboarding(); !done || r.read("layout.json") != "" || r.read("layout.show.json") != "" {
		t.Fatal("created")
	}
	if _, err := s.Finish(choice(s, "delta")); kind(err) != "denied" {
		t.Fatal("twice", err)
	}
}

func TestTheKitIsAppliedShownAndOnlyThenCompleted(t *testing.T) {
	r := newRig(t)
	r.write("layout.json", `{"version":1,"instances":[]}`)
	s := r.load()
	// Los ajustes aún no dicen nada: con diseño previo ya está completado.
	r.write("hub-settings.json", `{"version":2,"general":{"onboarding_completed":false},"appearance":{}}`)
	r.write("layout.show.json", "broken")
	s = r.load()
	if _, err := s.Finish(choice(s, "delta")); kind(err) != "protected" || r.read("layout.show.json") != "broken" {
		t.Fatal(err)
	}
	if done, _ := s.Onboarding(); done {
		t.Fatal("completed although the presentation failed")
	}
	r.write("layout.show.json", " 1")
	if conflict, err := s.Finish(choice(s, "delta")); conflict || err != nil {
		t.Fatal(conflict, err)
	}
	var saved struct {
		Instances []struct {
			ID      string  `json:"id"`
			Visible bool    `json:"visible"`
			X       float64 `json:"x"`
		} `json:"instances"`
		Performance struct{ Level string } `json:"performance"`
	}
	if err := json.Unmarshal([]byte(r.read("layout.json")), &saved); err != nil || len(saved.Instances) != 1 ||
		saved.Instances[0].ID != "widget-1" || saved.Instances[0].X != 730 || saved.Performance.Level != "balanced" {
		t.Fatal(err, r.read("layout.json"))
	}
	if done, _ := s.Onboarding(); !done || r.read("layout.show.json") != "2" {
		t.Fatal(r.read("layout.show.json"))
	}
}

func TestAMovedDesignIsAConflict(t *testing.T) {
	r := newRig(t)
	r.write("hub-settings.json", `{"version":2,"general":{"onboarding_completed":false},"appearance":{}}`)
	s := r.load()
	c := choice(s, "delta")
	r.write("layout.json", `{"version":2,"instances":[]}`)
	if conflict, err := s.Finish(c); !conflict || err != nil {
		t.Fatal(conflict, err)
	}
	c = choice(s, "delta")
	r.write("layout.json", `{"version":2,"instances":[],"hideOffTrack":true}`)
	if conflict, err := s.Finish(c); !conflict || err != nil {
		t.Fatal(conflict, err)
	}
}

type movedShow struct{ *filestest.Files }

func (m movedShow) Save(path string, data, expected []byte, o module.SaveOptions) error {
	if strings.HasSuffix(path, ".show.json") {
		return module.ErrFileConflict
	}
	return m.Files.Save(path, data, expected, o)
}

// El diseño se guarda con copia; si el aviso a los overlays choca con otro, es un
// conflicto y el primer arranque no queda hecho.
func TestTheLayoutIsBackedUpAndAMovedPresentationIsAConflict(t *testing.T) {
	r := newRig(t)
	const before = `{"version":1,"instances":[]}`
	r.write("layout.json", before)
	r.write("hub-settings.json", `{"version":2,"general":{"onboarding_completed":false},"appearance":{}}`)
	s := Load(movedShow{r.files}, r.env, "1.0.0", nil, r.load().widgets)
	if conflict, err := s.Finish(choice(s, "delta")); !conflict || err != nil {
		t.Fatal(conflict, err)
	}
	if done, _ := s.Onboarding(); done || r.read("layout.json.bak") != before {
		t.Fatal(done, r.read("layout.json.bak"))
	}
}

// El tipo del widget se lee como en Rust: "KIND" no es "kind".
func TestTheWidgetKindKeyIsExact(t *testing.T) {
	for key, ready := range map[string]bool{"kind": true, "KIND": false} {
		r := newRig(t)
		r.write("layout.json", `{"version":1,"instances":[{"id":"a","x":1,"y":2,"settings":{"`+key+`":"delta"}}]}`)
		if got, _ := r.load().Layout(); got != ready {
			t.Error(key, got)
		}
	}
}
