package studio

import (
	"encoding/json"
	"testing"
)

func TestOBSStatusAnswers(t *testing.T) {
	m, _ := studioAt(t, fixtureBytes)
	open := false
	m.OBSWindow = func() bool { return open }
	s := &sender{host: newHost(pro)}
	ask := func() {
		t.Helper()
		if err := m.Message(s, obsKind, json.RawMessage(`{"kind":"studioObsRequest"}`)); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("VANTARE_SIN_MOTOR", "")
	ask()
	open = true
	ask()
	// Sin motor no hay ventana que buscar.
	t.Setenv("VANTARE_SIN_MOTOR", "1")
	ask()
	want := []string{
		`studioObs {"running":false,"engine":true}`,
		`studioObs {"running":true,"engine":true}`,
		`studioObs {"running":false,"engine":false}`,
	}
	for i := range want {
		if len(s.sent) != len(want) || s.sent[i] != want[i] {
			t.Fatal(s.sent)
		}
	}
}
