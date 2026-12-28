package acc

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"vantare/core/internal/hubhost/corpustest"
	"vantare/core/internal/hubhost/module"
)

func TestCorpus(t *testing.T) {
	for _, m := range corpustest.Messages(t, "acc") {
		switch m.Where {
		case "request":
			corpustest.Roundtrip(t, m.Name, m.Body, &struct{}{})
		case "response":
			corpustest.Roundtrip(t, m.Name, m.Body, &module.Value[View]{})
		default:
			t.Errorf("sin tipo Go: %s %s", m.Where, m.Name)
		}
	}
}

func ask(t *testing.T, m *Module, method string) View {
	t.Helper()
	reply, err := m.Request(nil, 1, method, json.RawMessage(`{"method":"`+method+`"}`))
	if err != nil {
		t.Fatal(method, err)
	}
	return reply.(module.Value[View]).Value
}

func TestNothingIsWrittenWithoutAccInstalledAndClosed(t *testing.T) {
	path := filepath.Join(t.TempDir(), "broadcasting.json")
	const original = `{"updListenerPort":0,"connectionPassword":""}`
	if err := os.WriteFile(path, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	installed, open := false, false
	var failure error
	m := &Module{
		Installed: func() bool { return installed },
		GameOpen:  func() (bool, error) { return open, failure },
		Path:      func() (string, error) { return path, nil },
	}
	untouched := func(why string) {
		t.Helper()
		if b, _ := os.ReadFile(path); string(b) != original {
			t.Fatal(why, "escribió")
		}
	}
	if v := ask(t, m, "acc.get"); v.State != "absent" {
		t.Fatal(v)
	}
	ask(t, m, "acc.enable")
	untouched("sin ACC")
	installed = true
	if v := ask(t, m, "acc.get"); v.State != "off" || !v.Port || !v.Password {
		t.Fatal(v)
	}
	untouched("al mirar")
	open = true
	if v := ask(t, m, "acc.enable"); v.State != "off" || !v.GameOpen {
		t.Fatal(v)
	}
	untouched("con ACC abierto")
	open, failure = false, errors.New("sin lista de procesos")
	ask(t, m, "acc.enable")
	untouched("sin saber si está abierto")
	failure = nil
	on := ask(t, m, "acc.enable")
	if on.State != "byVantare" {
		t.Fatal(on)
	}
	// La contraseña no viaja a la interfaz.
	b, _ := os.ReadFile(path)
	var written struct{ ConnectionPassword string }
	if err := json.Unmarshal(b, &written); err != nil {
		written.ConnectionPassword = ""
	}
	wire, _ := json.Marshal(on)
	if written.ConnectionPassword != "" && strings.Contains(string(wire), written.ConnectionPassword) {
		t.Fatal("la contraseña sale")
	}
	open = true
	ask(t, m, "acc.disable")
	if v := ask(t, m, "acc.get"); v.State != "byVantare" {
		t.Fatal("quitó con ACC abierto", v)
	}
	open = false
	if v := ask(t, m, "acc.disable"); v.State != "off" {
		t.Fatal(v)
	}
	untouched("al quitar")
}
