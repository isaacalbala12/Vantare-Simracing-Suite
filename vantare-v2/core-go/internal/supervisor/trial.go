package supervisor

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// unconfirmed: el instalador aún no ha dado por buena la versión de root. Es el
// único sitio que lo decide: lo dice install.json y, si no está o no se
// entiende, el marcador que se escribe para los lanzadores anteriores. En la
// duda, no.
func unconfirmed(root string) bool {
	var document struct {
		Active      string
		Generations map[string]struct{ Status string }
	}
	if raw, err := os.ReadFile(filepath.Join(root, "install.json")); err == nil && json.Unmarshal(raw, &document) == nil {
		return document.Generations[document.Active].Status == "trial"
	}
	_, err := os.Stat(filepath.Join(root, "boot-pending.json"))
	return err == nil
}
