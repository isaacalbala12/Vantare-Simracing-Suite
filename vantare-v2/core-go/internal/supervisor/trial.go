package supervisor

import (
	"os"
	"path/filepath"
)

// unconfirmed: el instalador aún no ha dado por buena la versión de root. Es el
// único sitio que lo decide. En la duda, no.
func unconfirmed(root string) bool {
	_, err := os.Stat(filepath.Join(root, "boot-pending.json"))
	return err == nil
}
