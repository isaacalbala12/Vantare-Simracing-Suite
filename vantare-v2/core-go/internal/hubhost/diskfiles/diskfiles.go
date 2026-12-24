// Package diskfiles cumple module.Files con el escritor común (ipc/files).
package diskfiles

import (
	"errors"
	"fmt"

	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/ipc/files"
)

// Files es module.Files sobre el disco.
type Files struct{}

func classify(err error) error {
	if err == nil {
		return nil
	}
	var unsupported files.UnsupportedError
	if errors.As(err, &unsupported) {
		return fmt.Errorf("%w: %v", module.ErrFileUnsupported, err)
	}
	switch files.KindOf(err) {
	case files.Conflict:
		return fmt.Errorf("%w: %v", module.ErrFileConflict, err)
	case files.Busy:
		return fmt.Errorf("%w: %v", module.ErrFileBusy, err)
	case files.InvalidInput:
		return fmt.Errorf("%w: %v", module.ErrFileInvalid, err)
	}
	return err
}

// ReadOptional implementa module.Files.
func (Files) ReadOptional(path string, limit int64) ([]byte, error) {
	data, err := files.ReadOptional(path, uint64(limit))
	return data, classify(err)
}

// Save implementa module.Files.
func (Files) Save(path string, data, expected []byte, options module.SaveOptions) error {
	return classify(files.Save(path, data, files.Observed(expected), files.Options{
		Limit: uint64(options.Limit), Backup: options.Backup, SiblingBase: options.LockBase,
	}))
}

// Open implementa module.Files.
func (Files) Open(path string, limit int64, parse func([]byte) error) ([]byte, string) {
	doc := files.OpenOrQuarantine(path, files.Options{Limit: uint64(limit)}, func(data []byte) (struct{}, error) {
		err := parse(data)
		// Una versión futura se conserva intacta: no es un documento dañado.
		if errors.Is(err, module.ErrFileUnsupported) {
			err = files.UnsupportedError{Message: err.Error()}
		}
		return struct{}{}, err
	}, func() struct{} { return struct{}{} })
	return doc.Observed, doc.Warning
}
