package flows

// Junto a cada grabación nueva va un archivo base+RecordingInfoSuffix. Su
// presencia dice que los tiempos salen de un cronómetro (las grabaciones sin él
// traen la estimación por posición). Rust no lo mira.
//
// Además permite demostrar que una base sigue como se creó, sin una sola
// muestra: guarda su tamaño, su fecha y el tamaño de su WAL recién creada. La
// nota no basta por sí sola: si no se pudo cambiar, la base ya no coincide.
// Ante cualquier duda la base no es vacía.

import (
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"strings"
	"syscall"
)

const (
	RecordingInfoSuffix = ".info"
	recordingEmpty      = "empty"
	recordingHasData    = "data"
)

// fingerprint pregunta por el archivo abierto: la entrada de la carpeta puede ir
// atrasada mientras storage lo tiene abierto. Solo pide atributos, así que no
// choca con quien lo retenga.
func fingerprint(path string) (size, written int64, err error) {
	const readAttributes = 0x80
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return 0, 0, err
	}
	handle, err := syscall.CreateFile(name, readAttributes,
		syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE|syscall.FILE_SHARE_DELETE, nil, syscall.OPEN_EXISTING,
		syscall.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return 0, 0, &fs.PathError{Op: "stat", Path: path, Err: err}
	}
	defer syscall.CloseHandle(handle)
	var d syscall.ByHandleFileInformation
	if err := syscall.GetFileInformationByHandle(handle, &d); err != nil {
		return 0, 0, err
	}
	return int64(d.FileSizeHigh)<<32 | int64(d.FileSizeLow), d.LastWriteTime.Nanoseconds(), nil
}

func emptyNote(database string) (string, error) {
	size, written, err := fingerprint(database)
	if err != nil {
		return "", err
	}
	wal, _, err := fingerprint(database + ".wal")
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	return fmt.Sprintf("%s %d %d %d", recordingEmpty, size, written, wal), nil
}

func writeNote(database, content string) {
	if err := os.WriteFile(database+RecordingInfoSuffix, []byte(content), 0o666); err != nil {
		log.Printf("anotar grabación: %v", err)
	}
}

// NoteNewRecording anota una base recién creada, antes de escribir en ella.
func NoteNewRecording(database string) {
	note, err := emptyNote(database)
	if err != nil {
		log.Printf("anotar grabación: %v", err)
		return
	}
	writeNote(database, note)
}

// noteData va antes de enviar el primer bloque.
func noteData(database string) { writeNote(database, recordingHasData) }

// NotedEmpty dice que quien creó la base no llegó a anotar muestras. Solo vale
// para la base propia, con la cuenta de lo publicado a mano.
func NotedEmpty(database string) bool {
	b, err := os.ReadFile(database + RecordingInfoSuffix)
	return err == nil && strings.HasPrefix(string(b), recordingEmpty+" ")
}

// NeverSampled demuestra ahora que la base sigue como se creó.
func NeverSampled(database string) bool {
	b, err := os.ReadFile(database + RecordingInfoSuffix)
	if err != nil {
		return false
	}
	now, err := emptyNote(database)
	return err == nil && string(b) == now
}
