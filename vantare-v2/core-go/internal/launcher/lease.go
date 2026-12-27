package launcher

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

// StartKind clasifica por qué no arrancó una cadena.
type StartKind int

const (
	StartBusy StartKind = iota + 1
	StartInvalid
	StartIO
)

// StartError es el rechazo al arrancar una cadena.
type StartError struct {
	Kind    StartKind
	Message string
}

func (e *StartError) Error() string { return e.Message }

// Lease es la exclusión de cadena de un documento, entre procesos. Es distinta
// del bloqueo de guardado y el sistema borra su archivo al cerrarse el handle.
type Lease struct{ handle windows.Handle }

func (l *Lease) Close() error { return windows.CloseHandle(l.handle) }

// AcquireLease toma el bloqueo de cadena del documento settings.
func AcquireLease(settings string) (*Lease, error) {
	path := strings.TrimSuffix(settings, filepath.Ext(settings)) + ".chain-lock"
	name, err := windows.UTF16PtrFromString(path)
	var handle windows.Handle
	if err == nil {
		handle, err = windows.CreateFile(name, windows.GENERIC_READ|windows.GENERIC_WRITE|windows.DELETE, 0, nil,
			windows.OPEN_ALWAYS, windows.FILE_FLAG_DELETE_ON_CLOSE|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	}
	if err != nil {
		kind := StartIO
		if errors.Is(err, windows.ERROR_SHARING_VIOLATION) || errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
			kind = StartBusy
		}
		return nil, &StartError{kind, fmt.Sprintf("bloquear cadena Launcher: %v", err)}
	}
	return &Lease{handle}, nil
}
