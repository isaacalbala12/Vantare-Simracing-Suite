//go:build r14fallos

package updates

import (
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"

	"vantare/core/internal/guard"
)

// El paquete log de Go se queda con la salida que había al arrancar: lo que el
// lanzador escribe por él, como un pánico recogido, no llega al registro.
func TestR14FalloLosPanicosDelLanzadorNoLleganAlRegistro(t *testing.T) {
	stdout, stderr := os.Stdout, os.Stderr
	handle, err := windows.GetStdHandle(windows.STD_ERROR_HANDLE)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if os.Stderr != stderr {
			os.Stderr.Close()
		}
		os.Stdout, os.Stderr = stdout, stderr
		windows.SetStdHandle(windows.STD_ERROR_HANDLE, handle)
	}()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, ".vantare-native"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	// La salida que no sirve de un programa de ventana, puesta también en log como
	// en un arranque de verdad.
	_, dead, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	dead.Close()
	previous := log.Writer()
	log.SetOutput(dead)
	defer log.SetOutput(previous)
	os.Stderr = dead
	keepLog(root, "1.2.3")
	logf("directo")
	func() {
		defer guard.Catch("consulta de actualizaciones", nil)
		panic("de prueba")
	}()
	raw, err := os.ReadFile(filepath.Join(root, "logs", "vantare.log"))
	if err != nil || !strings.Contains(string(raw), "directo") {
		t.Fatal(err, string(raw))
	}
	if !strings.Contains(string(raw), "pánico") {
		t.Fatalf("el pánico no está en el registro:\n%s", raw)
	}
}
