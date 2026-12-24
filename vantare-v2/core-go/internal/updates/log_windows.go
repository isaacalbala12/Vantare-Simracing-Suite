package updates

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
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
	file := &logFile{folder: filepath.Join(root, "logs")}
	_ = os.MkdirAll(file.folder, 0o700) // si no se puede, se sigue probando al escribir
	pump, err := startPump(personal(shortPath), file.append)
	if err != nil {
		return
	}
	pump.use()
	logf("=== Vantare %s", version)
	file.lastCrash()
	current = pump
}

// current es la tubería de este proceso, si tiene.
var current *logPump

// FlushLog espera a que esté escrito lo pendiente: se llama justo antes de salir.
func FlushLog() {
	if current != nil {
		current.flush()
	}
}

// relayLog pone a la sesión su propia tubería, que pasa las líneas a la salida
// que le dio la raíz. Sin raíz que escuche se pierden, pero sus hijos siguen.
// La salida del sistema no cambia: por ella salen los pánicos de la sesión.
func relayLog() {
	kind, err := windows.GetFileType(windows.Handle(os.Stderr.Fd()))
	if err != nil || kind != windows.FILE_TYPE_PIPE && kind != windows.FILE_TYPE_DISK {
		return
	}
	pump, err := startPump(nil, relay(os.Stderr))
	if err != nil {
		return
	}
	pump.use()
	current = pump
}

func relay(to io.Writer) sink {
	return func(lines []string) { _, _ = io.WriteString(to, strings.Join(lines, "\n")+"\n") }
}

// logFile es vantare.log. Se abre y se cierra en cada escritura: otro lanzador
// puede estar en él, y así cualquiera de los dos puede girarlo.
type logFile struct {
	folder string
	lost   int // líneas que no se pudieron escribir
}

func (l *logFile) append(lines []string) {
	at := time.Now().Format("2006-01-02 15:04:05 ")
	var text strings.Builder
	if l.lost > 0 {
		text.WriteString(at + fmt.Sprintf("vantare: registro: %d líneas sin escribir (disco lleno o archivo ocupado)\n", l.lost))
	}
	for _, line := range lines {
		text.WriteString(at + line + "\n")
	}
	if l.put(text.String()) != nil {
		l.lost += len(lines)
		return
	}
	l.lost = 0
}

func (l *logFile) put(text string) error {
	path := filepath.Join(l.folder, "vantare.log")
	if info, err := os.Stat(path); err == nil && info.Size()+int64(len(text)) > logLimit {
		// Con otro programa mirándolo no se puede girar: se sigue añadiendo, pero
		// el tope manda.
		if err := os.Rename(path, filepath.Join(l.folder, "vantare.1.log")); err != nil && info.Size() > 2*logLimit {
			return err
		}
	}
	file, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if os.IsNotExist(err) && os.MkdirAll(l.folder, 0o700) == nil {
		file, err = os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	}
	if err != nil {
		return err
	}
	_, err = file.WriteString(text)
	if closed := file.Close(); err == nil {
		err = closed
	}
	return err
}

// lastCrash: un pánico sin recoger mata al lanzador antes de que pueda vaciar su
// tubería. Go lo deja en un archivo aparte y el arranque siguiente lo pasa aquí.
func (l *logFile) lastCrash() {
	path := filepath.Join(l.folder, "vantare.panic")
	if raw, err := ReadLimited(path, 256<<10); err == nil && len(raw) > 0 {
		logf("el lanzador se cerró por un fallo la vez anterior:\n%s", raw)
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	// Abierto mientras viva el proceso: Go escribe en este identificador al caer.
	_ = windows.SetStdHandle(windows.STD_ERROR_HANDLE, windows.Handle(file.Fd()))
	crashFile = file
}

// crashFile evita que el recolector cierre el archivo.
var crashFile *os.File

func shortPath(path string) string {
	long, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return ""
	}
	var short [windows.MAX_PATH]uint16
	n, err := windows.GetShortPathName(long, &short[0], uint32(len(short)))
	if err != nil || n == 0 || int(n) > len(short) {
		return ""
	}
	return windows.UTF16ToString(short[:n])
}
