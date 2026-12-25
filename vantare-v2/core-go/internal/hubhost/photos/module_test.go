package photos

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"vantare/core/internal/hubhost/module"
	engine "vantare/core/internal/launcher"
)

type host struct {
	module.Host
	posted chan func(module.Host) error
	sent   []string
}

func (h *host) Post(f func(module.Host) error) { h.posted <- f }

func (h *host) Send(kind string, payload any) error {
	data, err := json.Marshal(payload)
	h.sent = append(h.sent, kind+" "+string(data))
	return err
}

func (h *host) wait(t *testing.T) {
	t.Helper()
	select {
	case f := <-h.posted:
		if err := f(h); err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("sin respuesta")
	}
}

func TestMessageAnswersTheFolderOnce(t *testing.T) {
	release := make(chan struct{})
	calls := 0
	m := &Module{find: func() string { calls++; <-release; return `C:\Juegos\LMU` }}
	h := &host{posted: make(chan func(module.Host) error, 4)}
	message := json.RawMessage(`{"kind":"photosFolderRequest"}`)
	for range 3 {
		if err := m.Message(h, kind, message); err != nil {
			t.Fatal(err)
		}
	}
	close(release)
	h.wait(t)
	if calls != 1 || len(h.sent) != 1 || h.sent[0] != `photosFolder {"path":"C:\\Juegos\\LMU"}` {
		t.Fatal(calls, h.sent)
	}
	m.find = func() string { panic("sin disco") }
	if err := m.Message(h, kind, message); err != nil {
		t.Fatal(err)
	}
	h.wait(t)
	if h.sent[1] != `photosFolder {"path":null}` {
		t.Fatal(h.sent)
	}
	if err := m.Message(h, kind, json.RawMessage(`{"kind":"photosFolderRequest","path":"x"}`)); err == nil {
		t.Fatal("admite campos de más")
	}
}

func TestInstallDirFromSteamAndAbsent(t *testing.T) {
	root := t.TempDir()
	game := filepath.Join(root, "steamapps", "common", "Le Mans Ultimate")
	if err := os.MkdirAll(game, 0o755); err != nil {
		t.Fatal(err)
	}
	for path, content := range map[string]string{
		filepath.Join(game, "Le Mans Ultimate.exe"):                 "x",
		filepath.Join(root, "steamapps", "appmanifest_2399420.acf"): `"AppState" { "appid" "2399420" "StateFlags" "4" "installdir" "Le Mans Ultimate" }`,
	} {
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	document := filepath.Join(t.TempDir(), "launcher.json")
	steam := func() engine.Sources { return engine.Sources{SteamRoots: []string{root}} }
	if got := installDir(document, steam); got != game {
		t.Fatal(got)
	}
	if got := installDir(document, func() engine.Sources { return engine.Sources{} }); got != "" {
		t.Fatal(got)
	}
	// Buscarla no crea el documento del Lanzador.
	if _, err := os.Stat(document); !os.IsNotExist(err) {
		t.Fatal(err)
	}
}
