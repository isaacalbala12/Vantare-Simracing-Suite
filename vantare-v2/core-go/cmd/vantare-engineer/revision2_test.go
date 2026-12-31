//go:build windows

package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"vantare/core/internal/domain"
	"vantare/core/internal/ipc/pipe"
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

// Un disco que no deja guardar el cursor no calla la radio: avisa, reintenta y
// lo guarda cuando vuelve.
func TestAnUnsavableCursorDoesNotStopTheEngineer(t *testing.T) {
	f := &fakeRights{answered: true}
	f.granted.Store(true)
	grant(t, f)
	image := self(t)
	w := startWorker(t, image, func(pipe.Peer) bool { return true })
	w.confirmed()
	// Una carpeta en su sitio: renombrar encima falla.
	if err := os.Remove(w.cursor); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(w.cursor, "ocupado"), 0o700); err != nil {
		t.Fatal(err)
	}
	// La foto inicial ya se dijo: cada bandera nueva se espera antes de la siguiente.
	eventually(t, "no habla al empezar", func() bool { return strings.Count(w.out.String(), spoken) >= 1 })
	for laps := uint32(1); laps <= 2; laps++ {
		// Amarilla y azul se turnan: un aviso nuevo cada vez.
		w.flag = []domain.FlagKindTag{domain.FlagKindYellow, domain.FlagKindBlue}[laps%2]
		w.publish(laps)
		eventually(t, "la radio calló", func() bool { return strings.Count(w.out.String(), spoken) >= int(laps)+1 })
	}
	eventually(t, "sin aviso", func() bool { return strings.Contains(w.out.String(), "cursor sin guardar") })
	if err := os.RemoveAll(w.cursor); err != nil {
		t.Fatal(err)
	}
	w.confirmed()
}
