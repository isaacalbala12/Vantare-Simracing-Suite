package account

import (
	"strings"
	"testing"

	"vantare/core/internal/jsonx"
)

// La interfaz distingue a la persona por esta huella: sale solo con una sesión y
// solo si el núcleo la tiene.
func TestViewCarriesThePersonOnlyWithASession(t *testing.T) {
	print := strings.Repeat("a", 64)
	for _, c := range []struct {
		name, person string
		signedIn     bool
		want         string
	}{
		{"con sesión", print, true, print},
		{"núcleo relanzándose", "", true, ""},
		{"sin sesión", print, false, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			m, h := start(t)
			observe(&m.state.reducer, out)
			if c.signedIn {
				observe(&m.state.reducer, in)
			}
			h.status.Person = c.person
			v := m.view(h)
			if v.Person != c.want {
				t.Fatalf("huella %q, se esperaba %q", v.Person, c.want)
			}
			data, err := jsonx.Marshal(v)
			must(t, err)
			if strings.Contains(string(data), `"person"`) != (c.want != "") {
				t.Fatal(string(data))
			}
		})
	}
}
