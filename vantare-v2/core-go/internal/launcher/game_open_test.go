package launcher

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// Un ping renombrado hace de ACC: solo cuenta el nombre de la imagen.
func fakeGame(t *testing.T, name string) (stop func()) {
	t.Helper()
	source, err := os.Open(filepath.Join(os.Getenv("SystemRoot"), "System32", "PING.EXE"))
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	path := filepath.Join(t.TempDir(), name)
	target, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(target, source); err != nil {
		t.Fatal(err)
	}
	if err := target.Close(); err != nil {
		t.Fatal(err)
	}
	command := exec.Command(path, "-n", "60", "127.0.0.1")
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	stop = func() { _ = command.Process.Kill(); _ = command.Wait() }
	t.Cleanup(stop)
	return stop
}

func TestACCCountsAsAnOpenGameButDoesNotTriggerLMU(t *testing.T) {
	if lmu, acc, err := RunningGames(DefaultDocument()); err != nil || lmu || acc {
		t.Skip("hay un juego abierto en el equipo", lmu, acc, err)
	}
	if AnyGameOpen() {
		t.Fatal("sin juego")
	}
	stop := fakeGame(t, catalogApp("acc").Executables[0])
	if lmu, acc, err := RunningGames(DefaultDocument()); err != nil || lmu || !acc {
		t.Fatal(lmu, acc, err)
	}
	if !AnyGameOpen() {
		t.Fatal("ACC abierto no cuenta")
	}
	if open, err := LMUOpen(DefaultDocument()); err != nil || open {
		t.Fatal("ACC dispararía «al abrir LMU»", err)
	}
	stop()
	if AnyGameOpen() {
		t.Fatal("cerrado sigue contando")
	}
}

func TestACCWithAManualPathStillSeesTheGameItself(t *testing.T) {
	if lmu, acc, err := RunningGames(DefaultDocument()); err != nil || lmu || acc {
		t.Skip("hay un juego abierto en el equipo", lmu, acc, err)
	}
	document := DefaultDocument()
	manual := filepath.Join(t.TempDir(), "acc.exe")
	document.app("acc").Executable = &manual
	for _, image := range []string{catalogApp("acc").Executables[0], "acc.exe"} {
		stop := fakeGame(t, image)
		if _, acc, err := RunningGames(document); err != nil || !acc {
			t.Fatal(image, "abierto no se detecta", err)
		}
		stop()
	}
}
