package updates

import (
	"context"
	"encoding/json"
	"os"
	"slices"
	"testing"
)

func (i installation) progress(t *testing.T) (state string) {
	t.Helper()
	raw, err := os.ReadFile(i.path("update-progress.json"))
	var document struct {
		State     string
		CheckedAt int64
	}
	if err != nil || json.Unmarshal(raw, &document) != nil || document.CheckedAt == 0 {
		t.Fatalf("%s %v", raw, err)
	}
	return document.State
}

func TestGameOpenHoldsTheDownloadUntilAskedFor(t *testing.T) {
	i := install(t)
	s := i.serve(t, 0, nextVersion, nextVersion)
	i.GameOpen = func() bool { return true }
	held, err := i.stage(context.Background(), i.root, false)
	if err != nil || !held {
		t.Fatal(held, err)
	}
	// Se ha mirado qué hay, pero no se ha pedido el paquete.
	if got := s.requests(); slices.Contains(got, assetPath(nextVersion, packageName)) {
		t.Fatal(got)
	}
	requireAbsent(t, i.path("staging", "pending.json"))
	if state := i.progress(t); state != "available" {
		t.Fatal(state)
	}
	if held, err := i.stage(context.Background(), i.root, true); err != nil || held {
		t.Fatal(held, err)
	}
	if state := i.progress(t); state != "ready" {
		t.Fatal(state)
	}
	if _, err := os.Stat(i.path("staging", "pending.json")); err != nil {
		t.Fatal(err)
	}
	// Con LMU abierto lo preparado se queda sin instalar.
	if code, err := i.Apply(i.root); code != 0 || err != nil {
		t.Fatal(code, err)
	}
	if _, err := os.Stat(i.path("staging", "pending.json")); err != nil {
		t.Fatal(err)
	}
}

// Con una versión ya preparada no se busca: la última búsqueda sigue siendo la
// de antes.
func TestAReadyVersionKeepsTheLastSearch(t *testing.T) {
	i := install(t)
	i.serve(t, 0, nextVersion, nextVersion)
	if _, err := i.stage(context.Background(), i.root, false); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(i.path("update-progress.json"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := i.stage(context.Background(), i.root, false); err != nil {
		t.Fatal(err)
	}
	if after, err := os.ReadFile(i.path("update-progress.json")); err != nil || string(after) != string(before) {
		t.Fatal(string(before), string(after), err)
	}
}

func TestRequestIsTakenOnce(t *testing.T) {
	path := t.TempDir() + `\update-request.json`
	for body, want := range map[string]string{
		`{"action":"search"}`:   "search",
		`{"action":"download"}`: "download",
		`{"action":"borrar"}`:   "",
		`nada`:                  "",
	} {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := takeRequest(path); got != want {
			t.Fatal(body, got)
		}
		requireAbsent(t, path)
	}
}
