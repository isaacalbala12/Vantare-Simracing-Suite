package pilot

import (
	"errors"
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
			target = &reply{}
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
	if err != nil || c.revision != math.MaxUint64 || c.profile.PublicName != "QA" || m.state.Profile.PublicName != "" {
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

// Cada cuenta tiene su perfil, donde lo dejaba el servicio.
func TestEachIdentityKeepsItsOwnProfile(t *testing.T) {
	t.Setenv("VANTARE_NATIVE_DATA_ROOT", t.TempDir())
	m := &Module{}
	defer m.Close()
	subject := ""
	ask := func(ipc.ServicesCommand) (ipc.ServicesReply, error) {
		reply := ipc.ServicesReply{Result: ipc.ServicesReplyIdentity, Subject: subject}
		if subject != "" {
			reply.Issuer = "https://issuer.test"
		}
		return reply, nil
	}
	run := func(save *change) *ipc.PilotState {
		t.Helper()
		value, err := m.apply(save)(ask)
		state, ok := value.(*ipc.PilotState)
		if err != nil || !ok {
			t.Fatal(value, err)
		}
		return state
	}
	for _, who := range []string{"", "a", "b"} {
		subject = who
		if state := run(nil); state.Revision != 0 {
			t.Fatal(who, "hereda", state)
		}
		run(&change{profile: ipc.PilotProfile{PublicName: "de " + who, Simulators: []string{}}})
	}
	for _, who := range []string{"a", "", "b"} {
		subject = who
		if state := run(nil); state.Profile.PublicName != "de "+who {
			t.Fatal(who, state.Profile.PublicName)
		}
	}
	// Una revisión vieja no pisa lo guardado.
	if value, err := m.apply(&change{profile: ipc.PilotProfile{PublicName: "tarde"}})(ask); value != nil || err != nil {
		t.Fatal(value, err)
	}
	// Sin respuesta del dueño de la cuenta no se toca ningún perfil.
	lost := errors.New("perdido")
	if value, err := m.apply(nil)(func(ipc.ServicesCommand) (ipc.ServicesReply, error) { return ipc.ServicesReply{}, lost }); value != nil || err != lost {
		t.Fatal(value, err)
	}
	if value, _ := m.apply(nil)(func(ipc.ServicesCommand) (ipc.ServicesReply, error) {
		return ipc.ServicesReply{Result: ipc.ServicesReplyError}, nil
	}); value != nil {
		t.Fatal(value)
	}
}
