package module

import "errors"

// Files es el escritor común de documentos (ipc/files de Rust): acotado, con
// exclusión y reemplazo atómico. Lo enlaza el binario.
type Files interface {
	// ReadOptional devuelve nil, nil si el archivo no existe.
	ReadOptional(path string, limit int64) ([]byte, error)
	// Save escribe solo si el archivo contiene expected (nil: no debe existir).
	// backup conserva antes una copia .bak. lockBase, si no está vacía, es la
	// ruta cuyo cerrojo comparten varios escritores.
	Save(path string, data, expected []byte, options SaveOptions) error
	// Open lee y valida. Un documento dañado se conserva como .invalid y sus
	// bytes quedan observados; uno ilegible, de una versión futura
	// (ErrFileUnsupported) o sin copia posible devuelve observed nil y aviso.
	Open(path string, limit int64, parse func([]byte) error) (observed []byte, warning string)
}

// SaveOptions acota un guardado.
type SaveOptions struct {
	Limit    int64
	Backup   bool
	LockBase string
}

// Clases de fallo de Files; cualquier otro error es de E/S.
var (
	ErrFileConflict    = errors.New("el documento cambió; cargar antes de guardar")
	ErrFileBusy        = errors.New("ya hay un guardado en curso")
	ErrFileInvalid     = errors.New("documento no válido")
	ErrFileUnsupported = errors.New("versión no compatible; original protegido")
)

// FileError traduce un fallo de Files al que ve el Hub.
func FileError(err error) *Error {
	switch {
	case errors.Is(err, ErrFileBusy):
		return ErrBusy
	case errors.Is(err, ErrFileInvalid), errors.Is(err, ErrFileUnsupported):
		return ErrProtected
	}
	return ErrIO
}
