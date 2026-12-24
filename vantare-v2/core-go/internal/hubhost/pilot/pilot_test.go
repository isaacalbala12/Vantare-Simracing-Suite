package pilot

import (
	"math"
	"strconv"
	"strings"
	"testing"

	"vantare/core/internal/hubhost/corpustest"
	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/ipc"
)

func TestCorpus(t *testing.T) {
	for _, m := range corpustest.Messages(t, "pilot") {
		var target any
		switch {
		case m.Where == "failure":
			continue
		case m.Where == "request" && m.Name == "pilot.save":
			target = &saveParams{}
		case m.Where == "request":
			target = &struct{}{}
		default:
			target = &module.Value[View]{}
		}
		corpustest.Roundtrip(t, m.Where+" "+m.Name, m.Body, target)
	}
}

func TestSaveNeedsTheLoadedRevision(t *testing.T) {
	m := &Module{}
	state := ipc.PilotState{Revision: math.MaxUint64}
	fields := view(&state).Fields
	fields.PublicName = "QA"
	if _, err := m.save(saveParams{fields, "0"}); err != module.ErrDenied {
		t.Fatal(err)
	}
	m.state = &state
	if _, err := m.save(saveParams{fields, "0"}); err != module.ErrDenied {
		t.Fatal(err)
	}
	c, err := m.save(saveParams{fields, strconv.FormatUint(math.MaxUint64, 10)})
	if err != nil || c.ExpectedRevision != math.MaxUint64 || c.Profile.PublicName != "QA" || m.state.Profile.PublicName != "" {
		t.Fatal(c, err)
	}
	m.Forget()
	if _, err := m.save(saveParams{fields, strconv.FormatUint(math.MaxUint64, 10)}); err != module.ErrDenied {
		t.Fatal("conserva el perfil de otra identidad")
	}
}

func TestLimits(t *testing.T) {
	ok := func(f Fields) bool {
		var p ipc.PilotProfile
		f.apply(&p)
		return valid(p)
	}
	for size, want := range map[int]bool{0: true, 1: false} {
		n := func(limit int) string { return strings.Repeat("ñ", limit+size) }
		for _, f := range []Fields{{PublicName: n(nameLimit)}, {Description: n(descriptionLimit)}, {FavoriteCar: n(favoriteLimit)},
			{FavoriteTeam: n(favoriteLimit)}, {Simulators: []string{n(simulatorLimit)}}} {
			if ok(f) != want {
				t.Error(size, f)
			}
		}
	}
	many := func(n int) (out []string) {
		for i := range n {
			out = append(out, "qa"+strconv.Itoa(i))
		}
		return out
	}
	code := func(c string) Fields { return Fields{Country: &c} }
	photo := func(s string) Fields { return Fields{Photo: &s} }
	for name, c := range map[string]struct {
		f    Fields
		want bool
	}{
		"16": {Fields{Simulators: many(simulatorCount)}, true}, "17": {Fields{Simulators: many(simulatorCount + 1)}, false},
		"repetido": {Fields{Simulators: []string{"LMU", "LMU"}}, false}, "blanco": {Fields{Simulators: []string{" "}}, false},
		"ES": {code("ES"), true}, "AX": {code("AX"), true}, "es": {code("es"), false}, "ZZ": {code("ZZ"), false}, "USA": {code("USA"), false},
		"salto": {Fields{PublicName: "a\n"}, false}, "descripción con salto": {Fields{Description: "a\nb"}, true},
		"foto vacía": {photo(""), false}, "foto": {photo(strings.Repeat("a", maxPhotoBytes*4/3)), true},
		"foto grande": {photo(strings.Repeat("a", maxPhotoBytes*4/3+1)), false},
	} {
		if ok(c.f) != c.want {
			t.Error(name)
		}
	}
}

// Guardar sin foto la borra del perfil.
func TestSavingWithoutAPhotoRemovesIt(t *testing.T) {
	m := &Module{state: &ipc.PilotState{Profile: ipc.PilotProfile{Photo: &ipc.PilotPhoto{Jpeg: "qa"}}}}
	fields := view(m.state).Fields
	fields.Photo = nil
	c, err := m.save(saveParams{fields, "0"})
	if err != nil || c.Profile.Photo != nil {
		t.Fatal(c.Profile.Photo, err)
	}
}
