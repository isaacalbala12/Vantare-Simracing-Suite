package install

import (
	"os"
	"path/filepath"
	"strings"
	"time"

	"vantare/core/internal/ipc/files"
)

// logLimit es el tamaño al que rota installer-log.txt.
const logLimit = 64 * 1024

// LogOnce deja en el registro de la instalación lo que la salida de este
// programa no hace llegar a nadie, una sola vez. note no debe nombrar rutas.
func LogOnce(root, note string) {
	path := filepath.Join(root, "installer-log.txt")
	if rejectLinks(path) != nil {
		return
	}
	if info, err := os.Stat(path); err == nil && info.Size() >= logLimit {
		if os.Rename(path, filepath.Join(root, "installer-log.old.txt")) != nil {
			return
		}
	}
	held, _ := files.Read(path, 2*logLimit)
	for _, line := range strings.Split(string(held), "\n") {
		if len(line) > 21 && line[21:] == note {
			return
		}
	}
	file, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer file.Close()
	_, _ = file.WriteString(time.Now().UTC().Format("2006-01-02T15:04:05Z") + " " + note + "\n")
}
