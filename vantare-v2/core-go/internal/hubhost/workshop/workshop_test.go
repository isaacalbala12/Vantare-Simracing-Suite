package workshop

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"vantare/core/internal/hubhost/corpustest"
	"vantare/core/internal/jsonx"
)

const fixtures = "../../../../native/ui/fixtures"

func TestCorpus(t *testing.T) {
	// El catálogo de las escenas de Rust, byte a byte equivalente al corpus.
	got, err := jsonx.Marshal(catalogReply{Load(fixtures, func([]byte) bool { return true }).Widgets()})
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range corpustest.Messages(t, "workshop") {
		if m.Where != "response" {
			corpustest.Roundtrip(t, m.Name, m.Body, &struct{}{})
			continue
		}
		var reply catalogReply
		corpustest.Roundtrip(t, m.Name, m.Body, &reply)
		if _, err := os.Stat(fixtures); err == nil {
			corpustest.Equal(t, "catálogo", m.Body, got)
		}
	}
}

func TestSceneID(t *testing.T) {
	for id, ok := range map[string]bool{
		"standings-default": true, strings.Repeat("a", 96): true,
		"": false, "../a": false, "a/b": false, `a\b`: false, "Upper": false, "a\n": false, strings.Repeat("a", 97): false,
	} {
		if ValidSceneID(id) != ok {
			t.Errorf("%q", id)
		}
	}
}

func TestOnlyValidFramesAreServed(t *testing.T) {
	root := t.TempDir()
	scene := `{"widget":"delta","label":"L","frames":[{"snapshot":{"a":1},"caption":"uno"},{"snapshot":{"a":2}}]}`
	if err := os.WriteFile(filepath.Join(root, "delta-a.scene.json"), []byte(scene), 0o600); err != nil {
		t.Fatal(err)
	}
	s := Load(root, func([]byte) bool { return true })
	data, err := s.Snapshot("delta", "delta-a", 1)
	if err != nil || string(data) != `{"a":2}` {
		t.Fatal(string(data), err)
	}
	if _, err := s.Snapshot("delta", "delta-a", 2); err != ErrInvalid {
		t.Fatal(err)
	}
	if _, err := Load("", nil).Snapshot("delta", "delta-a", 0); err != ErrNoDemo {
		t.Fatal(err)
	}
	for _, w := range s.Widgets() {
		if w.Kind == "delta" && (len(w.Scenes) != 1 || len(w.Scenes[0].Captions) != 0 || w.Scenes[0].Frames != 2) {
			t.Fatalf("%+v", w.Scenes)
		}
	}
	if len(Load(root, func([]byte) bool { return false }).entries) != 0 {
		t.Fatal("foto no válida aceptada")
	}
}

// Si al abrirlo ya es otro archivo que el comprobado, no se lee.
func TestAFileSwappedWhileOpeningIsRefused(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"a", "b"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(name), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if data, ok := readFixture(root, "a"); !ok || string(data) != "a" {
		t.Fatal(ok)
	}
	openFixture = func(string) (*os.File, error) { return os.Open(filepath.Join(root, "b")) }
	defer func() { openFixture = os.Open }()
	if data, ok := readFixture(root, "a"); ok {
		t.Fatal(string(data))
	}
}
