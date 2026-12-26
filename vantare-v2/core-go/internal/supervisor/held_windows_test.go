package supervisor

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// El antivirus retiene de verdad el ejecutable: CreateProcess falla con 32 hasta
// que se suelta. No gasta reinicios, ni siquiera con un presupuesto de uno.
func TestAHeldExecutableIsAwaitedNotCounted(t *testing.T) {
	program := self("exit", "0")
	image, err := os.ReadFile(program.Path)
	if err != nil {
		t.Fatal(err)
	}
	program.Path = filepath.Join(t.TempDir(), "retenido.exe")
	if err := os.WriteFile(program.Path, image, 0o700); err != nil {
		t.Fatal(err)
	}
	name, err := windows.UTF16PtrFromString(program.Path)
	if err != nil {
		t.Fatal(err)
	}
	lock, err := windows.CreateFile(name, windows.GENERIC_READ, 0, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	released := make(chan struct{})
	time.AfterFunc(1500*time.Millisecond, func() { windows.CloseHandle(lock); close(released) })
	defer func() { <-released }()
	code, err := supervise([]Service{{Name: "núcleo", Program: program, Policy: CorePolicy(1)}}, nil, 0, 0, 0, time.Second, nil, nil)
	if code != 0 || err != nil {
		t.Fatalf("código %d, error %v: un archivo retenido 1,5 s cerró Vantare", code, err)
	}
}

func TestHeldCodes(t *testing.T) {
	for _, err := range []error{windows.ERROR_ACCESS_DENIED, windows.ERROR_SHARING_VIOLATION, windows.ERROR_LOCK_VIOLATION} {
		if !heldError(&os.PathError{Op: "fork/exec", Err: err}) {
			t.Error(err)
		}
	}
	if heldError(windows.ERROR_FILE_NOT_FOUND) || heldExit(1) || heldExit(0) {
		t.Error("un fallo corriente se toma por un archivo retenido")
	}
	for _, code := range []uint32{0xC0000022, 0xC0000043, 0xC0000054} {
		if !heldExit(int(code)) {
			t.Errorf("salida %#x", code)
		}
	}
}
