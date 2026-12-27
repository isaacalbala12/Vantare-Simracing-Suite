package license

import (
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// Un archivo ocupado un momento no es un almacén roto: se lee, se sustituye y se
// borra en cuanto lo sueltan.
func TestAFileHeldForAMomentIsNotAFailure(t *testing.T) {
	store, err := OpenStore(t.TempDir(), "busy")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	path, err := store.path("authority")
	if err != nil {
		t.Fatal(err)
	}
	for name, op := range map[string]func() error{
		"leer":      func() error { _, err := store.Load("authority"); return err },
		"sustituir": func() error { return store.Save("authority", 2) },
		"borrar":    func() error { return store.Remove("authority") },
	} {
		if err := store.Save("authority", 1); err != nil {
			t.Fatal(err)
		}
		pointer, err := privateName(path)
		if err != nil {
			t.Fatal(err)
		}
		handle, err := windows.CreateFile(pointer, windows.GENERIC_READ, 0, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
		if err != nil {
			t.Fatal(err)
		}
		released := time.AfterFunc(20*time.Millisecond, func() { _ = windows.CloseHandle(handle) })
		if err := op(); err != nil {
			t.Error(name, err)
		}
		if released.Stop() {
			_ = windows.CloseHandle(handle)
		}
	}
}
