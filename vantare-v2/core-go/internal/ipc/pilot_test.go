package ipc

import (
	"encoding/json"
	"testing"

	"vantare/core/internal/jsonx"
)

// Los campos de una versión futura sobreviven a editar y guardar el perfil.
func TestPilotProfileKeepsFutureFields(t *testing.T) {
	var state PilotState
	saved := `{"profile":{"team_memberships":["future"],"country":"ES","a_future":{"z":1.50,"big":18446744073709551615,"a":null}},"revision":1,"remote_revision":2,"pending":true}`
	if err := json.Unmarshal([]byte(saved), &state); err != nil {
		t.Fatal(err)
	}
	state.Profile.PublicName = "Piloto"
	data, err := jsonx.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	// Como serde: los campos conocidos primero y los conservados por orden.
	want := `{"profile":{"public_name":"Piloto","description":"","country":"ES","simulators":[],"favorite_car":"","favorite_team":"","photo":null,"a_future":{"a":null,"big":18446744073709551615,"z":1.5},"team_memberships":["future"]},"revision":1,"remote_revision":2,"pending":true}`
	if string(data) != want {
		t.Fatalf("guardado:\n%s\n%s", data, want)
	}
	var again PilotState
	if err := json.Unmarshal(data, &again); err != nil {
		t.Fatal(err)
	}
	if twice, _ := jsonx.Marshal(again); string(twice) != want {
		t.Fatalf("segunda vuelta: %s", twice)
	}
	for name, bad := range map[string]string{
		"nulo en texto":    `{"public_name":null}`,
		"nulo en lista":    `{"simulators":null}`,
		"campo repetido":   `{"country":"ES","country":"FR"}`,
		"foto desconocida": `{"photo":{"jpeg":"a","x":1}}`,
	} {
		var p PilotProfile
		if json.Unmarshal([]byte(bad), &p) == nil {
			t.Errorf("%s: aceptado", name)
		}
	}
	// Un documento nuevo sustituye al anterior entero.
	if err := json.Unmarshal([]byte(`{}`), &again.Profile); err != nil || again.Profile.PublicName != "" || len(again.Profile.Extensions) != 0 {
		t.Errorf("perfil vacío: %+v %v", again.Profile, err)
	}
}
