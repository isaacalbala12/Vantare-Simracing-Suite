package updates

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/windows"
)

// logLimit: al pasarlo, el registro empieza de nuevo y queda el anterior.
const logLimit = 1 << 20

// keepLog guarda en logs\vantare.log lo que el lanzador y todo lo que arranca
// escriben por la salida de errores: un programa de ventana no la tiene y se
// perdería. Si alguien la está leyendo (consola, pruebas), no se toca. Sin
// registro, Vantare abre igual.
func keepLog(root, version string) {
	if _, err := os.Stderr.Stat(); err == nil {
		return
	}
	if found, err := pathExists(filepath.Join(root, ".vantare-native")); err != nil || !found {
		return
	}
	folder := filepath.Join(root, "logs")
	if os.MkdirAll(folder, 0o700) != nil {
		return
	}
	path := filepath.Join(folder, "vantare.log")
	if info, err := os.Stat(path); err == nil && info.Size() > logLimit {
		_ = os.Rename(path, filepath.Join(folder, "vantare.1.log")) // en uso: se sigue añadiendo
	}
	file, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	os.Stdout, os.Stderr = file, file
	_ = windows.SetStdHandle(windows.STD_ERROR_HANDLE, windows.Handle(file.Fd())) // los pánicos de Go
	fmt.Fprintf(file, "\n=== %s · Vantare %s\n", time.Now().Format("2006-01-02 15:04:05"), version)
}
