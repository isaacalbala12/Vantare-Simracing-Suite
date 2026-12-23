package launcher

import (
	"errors"
	"path/filepath"

	"vantare/core/internal/ipc/files"
)

// Store es el documento y los bytes que el siguiente guardado debe encontrar.
type Store struct {
	Warning  string
	Document Document
	Path     string
	saved    []byte // nil: el archivo no existe
}

func checkStorePath(path string) error {
	if filepath.IsAbs(path) && !IsLocalPath(path) {
		return errors.New("Launcher requiere un archivo de disco local")
	}
	return nil
}

// StoreFromObserved parte de bytes ya leídos: no siembra, archiva ni repara.
func StoreFromObserved(path string, data []byte) (*Store, error) {
	if err := checkStorePath(path); err != nil {
		return nil, err
	}
	if len(data) > maxDocument {
		return nil, errors.New("Launcher demasiado grande")
	}
	document, err := DocumentFromBytes(data)
	if err != nil {
		return nil, err
	}
	return &Store{Document: document, Path: path, saved: data}, nil
}

// Replace confirma en memoria solo después de escribir.
func (s *Store) Replace(document Document) error {
	if err := document.Validate(); err != nil {
		return err
	}
	data, err := document.Bytes()
	if err != nil {
		return err
	}
	if err := files.Save(s.Path, data, files.Observed(s.saved), files.DefaultOptions()); err != nil {
		return err
	}
	s.Document, s.saved = document, data
	return nil
}
