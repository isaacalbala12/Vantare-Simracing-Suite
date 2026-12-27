package supervisor

import (
	"os"
	"path/filepath"
	"testing"
)

// Revisión 12 (#3049). Tras pasar el Setup sobre una beta Rust, la primera sesión
// la lleva su lanzador, que confirma quitando boot-pending.json y no conoce
// install.json. Confirmada, los overlays y el Hub ya no son imprescindibles: que
// fallen no puede cerrar la grabación.
func TestRevision12AVersionConfirmedByTheRustLauncherIsNotOnTrial(t *testing.T) {
	root := t.TempDir()
	id := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	document := `{"schema":1,"active":"` + id + `","generations":{"` + id + `":{"status":"trial"}}}`
	if err := os.WriteFile(filepath.Join(root, "install.json"), []byte(document), 0o600); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(root, "boot-pending.json")
	if err := os.WriteFile(marker, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if !unconfirmed(root) {
		t.Fatal("a prueba")
	}
	if err := os.Remove(marker); err != nil {
		t.Fatal(err)
	}
	if unconfirmed(root) {
		t.Fatal("el lanzador Rust la confirmó y la sesión la sigue tratando como a prueba")
	}
}
