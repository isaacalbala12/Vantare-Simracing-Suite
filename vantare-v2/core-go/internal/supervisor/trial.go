package supervisor

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// unconfirmed: el instalador aún no ha dado por buena la versión de root. Es el
// único sitio que lo decide. Mientras hay prueba está el marcador que se escribe
// para los lanzadores anteriores; confirmar es quitarlo, y un lanzador Rust no
// hace más. Con él, lo dice install.json si se entiende. En la duda, no.
func unconfirmed(root string) bool {
	if _, err := os.Stat(filepath.Join(root, "boot-pending.json")); err != nil {
		return false
	}
	var document struct {
		Active      string
		Generations map[string]struct{ Status string }
	}
	if raw, err := os.ReadFile(filepath.Join(root, "install.json")); err == nil && json.Unmarshal(raw, &document) == nil {
		return document.Generations[document.Active].Status == "trial"
	}
	return true
}
