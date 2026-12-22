// Package filestest es un module.Files sencillo sobre el disco, para pruebas.
package filestest

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"vantare/core/internal/hubhost/module"
)

// Files cumple module.Files sin cerrojos entre procesos.
type Files struct {
	// Fail, si no es nil, sustituye el resultado del siguiente Save.
	Fail error
}

func (*Files) ReadOptional(path string, limit int64) ([]byte, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err == nil && int64(len(data)) > limit {
		err = module.ErrFileInvalid
	}
	if err != nil {
		return nil, err
	}
	if data == nil {
		data = []byte{}
	}
	return data, nil
}

func (f *Files) Save(path string, data, expected []byte, options module.SaveOptions) error {
	if err := f.Fail; err != nil {
		f.Fail = nil
		return err
	}
	if int64(len(data)) > options.Limit {
		return module.ErrFileInvalid
	}
	current, err := f.ReadOptional(path, options.Limit)
	if err != nil {
		return err
	}
	if (current == nil) != (expected == nil) || !bytes.Equal(current, expected) {
		return module.ErrFileConflict
	}
	if options.Backup && current != nil {
		if err := os.WriteFile(path+".bak", current, 0o644); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

func (f *Files) Open(path string, limit int64, parse func([]byte) error) ([]byte, string) {
	data, err := f.ReadOptional(path, limit)
	if err != nil {
		return nil, err.Error()
	}
	if data == nil {
		return nil, ""
	}
	if err := parse(data); err != nil {
		if errors.Is(err, module.ErrFileUnsupported) || os.WriteFile(path+".invalid", data, 0o644) != nil {
			return nil, err.Error()
		}
		return data, err.Error()
	}
	return data, ""
}
