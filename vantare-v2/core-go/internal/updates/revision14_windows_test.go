package updates

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// Dos lanzadores a la vez sobre el mismo registro, ya pasado de tamaño: el que
// lo tiene abierto impide girarlo, pero no se pierde ni se mezcla una línea.
func TestR14DosLanzadoresNoSePisanElRegistro(t *testing.T) {
	folder := t.TempDir()
	path := filepath.Join(folder, "vantare.log")
	if err := os.WriteFile(path, append(bytes.Repeat([]byte("v"), logLimit), "\n"...), 0o600); err != nil {
		t.Fatal(err)
	}
	var files [2]*os.File
	for i := range files {
		if err := os.Rename(path, filepath.Join(folder, "vantare.1.log")); err == nil && i > 0 {
			t.Fatal("gira un registro abierto por otro")
		}
		file, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		files[i] = file
	}
	var wait sync.WaitGroup
	for i, file := range files {
		wait.Go(func() {
			for range 2000 {
				file.WriteString(strings.Repeat(string(rune('a'+i)), 80) + "\n")
			}
		})
	}
	wait.Wait()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	for _, line := range lines {
		if len(line) != 80 || strings.Trim(line, line[:1]) != "" {
			t.Fatalf("línea mezclada: %q", line)
		}
	}
	if len(lines) != 4000 {
		t.Fatalf("%d líneas de 4000", len(lines))
	}
}
