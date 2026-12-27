package updates

import (
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

func TestAWindowedLauncherKeepsItsLogAndItsChildrens(t *testing.T) {
	stdout, stderr, logged := os.Stdout, os.Stderr, log.Writer()
	handle, err := windows.GetStdHandle(windows.STD_ERROR_HANDLE)
	if err != nil {
		t.Fatal(err)
	}
	restore := func() {
		if os.Stderr != stderr {
			os.Stderr.Close()
		}
		os.Stdout, os.Stderr = stdout, stderr
		windows.SetStdHandle(windows.STD_ERROR_HANDLE, handle)
		log.SetOutput(logged)
		if crashFile != nil {
			crashFile.Close()
		}
		current = nil
	}
	defer func() { restore() }()
	root := t.TempDir()
	path := filepath.Join(root, "logs", "vantare.log")
	read := func() string {
		FlushLog()
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	// Con la salida leída por alguien no se toca nada.
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	os.Stderr = writer
	if err := os.WriteFile(filepath.Join(root, ".vantare-native"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	keepLog(root, "1.2.3")
	if os.Stderr != writer {
		t.Fatal("cambia una salida que alguien lee")
	}
	// Un programa de ventana: la salida no sirve.
	writer.Close()
	keepLog(t.TempDir(), "1.2.3")
	if os.Stderr != writer {
		t.Fatal("escribe en una carpeta que no es de Vantare")
	}
	keepLog(root, "1.2.3")
	logf("núcleo en marcha")
	child := exec.Command("cmd.exe", "/c", "echo del hijo 1>&2")
	child.Stdout, child.Stderr = os.Stdout, os.Stderr
	if err := child.Run(); err != nil {
		t.Fatal(err)
	}
	got := read()
	for _, want := range []string{"Vantare 1.2.3", "vantare: núcleo en marcha", "del hijo"} {
		if !strings.Contains(got, want) {
			t.Fatalf("falta %q en %q", want, got)
		}
	}
	// Al pasarse de tamaño empieza otro y queda el anterior.
	restore()
	if err := os.WriteFile(path, make([]byte, logLimit+1), 0o600); err != nil {
		t.Fatal(err)
	}
	os.Stderr = writer
	keepLog(root, "1.2.4")
	if got := read(); len(got) > 100 || !strings.Contains(got, "1.2.4") {
		t.Fatalf("no ha empezado otro: %d bytes", len(got))
	}
	if info, err := os.Stat(filepath.Join(root, "logs", "vantare.1.log")); err != nil || info.Size() != logLimit+1 {
		t.Fatalf("se ha perdido el anterior: %v", err)
	}
}
