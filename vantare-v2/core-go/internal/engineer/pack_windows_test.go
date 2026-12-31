package engineer

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

// takenByOther hace fallar la apertura como un antivirus que lo tiene en
// exclusiva. Se finge: con privilegios de copia de seguridad os.Open se lo salta.
func takenByOther(t *testing.T, path string) (release func()) {
	t.Helper()
	openPackFile = func(name string) (*os.File, error) {
		return nil, &os.PathError{Op: "open", Path: name, Err: windows.ERROR_SHARING_VIOLATION}
	}
	return func() { openPackFile = os.Open }
}

// lockedByOther deja abrir el archivo pero hace fallar su lectura.
func lockedByOther(t *testing.T, path string) (release func()) {
	t.Helper()
	file, err := os.OpenFile(path, os.O_RDWR, 0)
	check(t, err)
	check(t, windows.LockFileEx(windows.Handle(file.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK, 0, 1<<30, 0, &windows.Overlapped{}))
	return func() { check(t, file.Close()) }
}

// Un fallo pasajero no se guarda como «voz rota»: en cuanto se va, suena, sin
// que el zip cambie de fecha ni de tamaño y sin reiniciar.
func TestAPassingFailureDoesNotSilenceTheVoice(t *testing.T) {
	for name, block := range map[string]func(*testing.T, string) func(){"sin poder abrir": takenByOther, "sin poder leer": lockedByOther} {
		t.Run(name, func(t *testing.T) {
			root := packed(t, voiceSource(t, 320))
			packCache.Lock()
			clear(packCache.byPath) // como un proceso recién abierto
			packCache.Unlock()
			release := block(t, filepath.Join(root, "es.zip"))
			p := NewPacks(root)
			p.Scan()
			_, _, err := resolveClip(root, LocaleEs, Blue, 1)
			release()
			if p.Complete["es"] || err == nil || errorKind(err) == "InvalidData" {
				t.Fatal("con el zip ocupado:", p.Complete["es"], err)
			}
			p.Scan()
			if _, _, err := resolveClip(root, LocaleEs, Blue, 1); err != nil || !p.Complete["es"] {
				t.Fatal("ya libre:", p.Complete["es"], err)
			}
		})
	}
}
