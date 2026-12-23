//go:build windows

package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Abierto desde el Explorador no hay consola: los ejecutables publicados son
// windowsgui y heredan un stdout nulo. Rust lo trata como un sumidero.
func TestRevision2TheEngineerRunsWithoutAConsole(t *testing.T) {
	grant(t, &fakeRights{answered: true})
	t.Setenv("VANTARE_NATIVE_DATA_ROOT", t.TempDir())
	input, stdin := io.Pipe()
	done := make(chan error, 1)
	go func() {
		done <- run([]string{"--pipe", "--cursor", filepath.Join(t.TempDir(), "c.json"), "--pipe-name",
			fmt.Sprintf("vantare-rev2-%d", os.Getpid()), "--core-image", self(t)}, input, os.NewFile(0, "stdout"), io.Discard)
	}()
	select {
	case err := <-done:
		stdin.Close()
		t.Fatalf("el Ingeniero termina solo: %v", err)
	case <-time.After(2 * time.Second):
		stdin.Close()
		<-done
	}
}
