package updates

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"vantare/core/internal/hubhost/module"

	"vantare/core/internal/hubhost/corpustest"
)

func TestCorpus(t *testing.T) {
	for _, m := range corpustest.Messages(t, "updates") {
		var v any
		switch {
		case m.Where == "request":
			v = &struct{}{}
		case m.Name == "updates.restart":
			v = &accepted{}
		case m.Where == "response":
			v = &module.Value[View]{}
		case m.Name == "updates":
			v = &module.Value[View]{}
		default:
			t.Errorf("sin tipo Go: %s %s", m.Where, m.Name)
			continue
		}
		corpustest.Roundtrip(t, m.Name, m.Body, v)
	}
}

func TestEmbeddedNewsMatchNative(t *testing.T) {
	want, err := os.ReadFile("../../../../native/resources/customer-news.json")
	if err != nil {
		t.Skip("native retirado")
	}
	if !bytes.Equal(bytes.ReplaceAll(want, []byte("\r"), nil), bytes.ReplaceAll(customerNews, []byte("\r"), nil)) {
		t.Fatal("customer-news.json distinto")
	}
}

func TestReadyOnlyForAnotherVersion(t *testing.T) {
	s := BetaStatus{Schema: 1, State: "ready", Version: "0.0.989"}
	if !s.readyFor("0.0.988") || s.readyFor("0.0.989") {
		t.Fatal("versión")
	}
	for _, state := range []string{"rollback", "current", "error", "applied"} {
		s.State = state
		if s.readyFor("0.0.988") {
			t.Fatal(state)
		}
	}
}

func TestNewsRespectTheChannel(t *testing.T) {
	if len(news("nightly")) == 0 {
		t.Fatal("sin noticias")
	}
	for _, channel := range []string{"master", "development", "unknown"} {
		for _, n := range news(channel) {
			if n.Channel != "master" {
				t.Fatal(channel)
			}
		}
	}
	for _, channel := range []string{"testers", "beta"} {
		for _, n := range news(channel) {
			if n.Channel == "nightly" {
				t.Fatal(channel)
			}
		}
	}
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestRestartNeedsActiveGenerationAndSameRoot(t *testing.T) {
	root := t.TempDir()
	id := strings.Repeat("a", 32)
	pkg := filepath.Join(root, "generations", id)
	executable := filepath.Join(pkg, "bin", "vantare-hub.exe")
	write(t, executable, "inert")
	if err := os.Mkdir(filepath.Join(pkg, "data"), 0o700); err != nil {
		t.Fatal(err)
	}
	m := fmt.Sprintf(`{"schema":1,"product":"vantare-native","candidate":true,"architecture":"windows-x64","version":"0.0.988","channel":"testers","data_schema":"opaque-v1","source_sha":"%s","source_dirty":false,"build_profile":"Debug","files":[{"path":"bin/vantare-hub.exe","size":0,"sha256":"%s"}]}`,
		strings.Repeat("a", 40), strings.Repeat("b", 64))
	write(t, filepath.Join(pkg, "manifest.json"), m)
	state := map[string]any{"schema": 1, "product": "vantare-native", "channel": "testers", "previous": nil,
		"active": map[string]any{"generation": id, "manifest_sha256": fmt.Sprintf("%x", sha256.Sum256([]byte(m)))}}
	saveState := func() {
		data, _ := json.Marshal(state)
		write(t, filepath.Join(root, "state.json"), string(data))
	}
	saveState()
	const staged = `{"schema":1,"state":"ready","message":"QA staged","version":"0.0.989","notes":"QA"}`
	write(t, filepath.Join(root, "update-status.json"), staged)
	r := NewReader(executable, root, "0.0.0", "development")
	if v := r.View(); v.Installation != Installed || !v.RestartAvailable || v.Version != "0.0.988" {
		t.Fatalf("%+v", v)
	}
	other := filepath.Join(root, "unbound")
	write(t, filepath.Join(other, "update-status.json"), staged)
	r.betaRoot = other
	if r.View().RestartAvailable {
		t.Fatal("raíz ajena")
	}
	write(t, filepath.Join(pkg, "bin", "extra.dll"), "x")
	if NewReader(executable, root, "0.0.0", "development").View().Installation != Invalid {
		t.Fatal("archivo no enumerado")
	}
	if err := os.Remove(filepath.Join(pkg, "bin", "extra.dll")); err != nil {
		t.Fatal(err)
	}
	state["active"].(map[string]any)["generation"] = strings.Repeat("b", 32)
	saveState()
	if NewReader(executable, root, "0.0.0", "development").View().RestartAvailable {
		t.Fatal("generación cambiada")
	}
}

type restartHost struct {
	module.Host
	session, closing bool
	posted           int
	observed         module.Observed
}

func (h *restartHost) Status() module.CoreStatus    { return module.CoreStatus{Session: h.session} }
func (h *restartHost) Closing() bool                { return h.closing }
func (h *restartHost) Post(func(module.Host) error) { h.posted++ }
func (h *restartHost) Observed() *module.Observed   { return &h.observed }

// Ni con una sesión en marcha, tampoco en el garaje, ni con un cierre pendiente se pide el reinicio.
func TestRestartIsRefusedOnTrackOrClosing(t *testing.T) {
	m := &Module{Open: func() *Reader { return &Reader{view: View{RestartAvailable: true}} }}
	for name, c := range map[string]struct {
		host   restartHost
		posted int
	}{
		"parado":   {posted: 1},
		"garaje":   {host: restartHost{session: true}},
		"cerrando": {host: restartHost{closing: true}},
	} {
		h := c.host
		reply, err := m.Request(&h, 1, "updates.restart", json.RawMessage(`{"method":"updates.restart"}`))
		if err != nil || h.posted != c.posted || reply != (accepted{c.posted == 1}) {
			t.Error(name, h.posted, reply, err)
		}
	}
}
