package engineer

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"vantare/core/internal/flows"
	"vantare/core/internal/ipc/files"
)

// El punto de control es `[época,índice]`, como en el cable.
const checkpointLimit = 128

// errDamagedCheckpoint: el archivo se lee, pero no dice nada válido.
var errDamagedCheckpoint = errors.New("checkpoint inválido")

// LoadCursor devuelve nil si no hay punto de control.
func LoadCursor(path string) (*flows.Cursor, error) {
	file, err := files.OpenShared(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, checkpointLimit+1))
	if err != nil {
		return nil, err
	}
	if len(data) > checkpointLimit {
		return nil, fmt.Errorf("%w: demasiado grande", errDamagedCheckpoint)
	}
	var fields []*uint64
	if err := json.Unmarshal(data, &fields); err != nil {
		return nil, fmt.Errorf("%w: %w", errDamagedCheckpoint, err)
	}
	if len(fields) != 2 || fields[0] == nil || fields[1] == nil || *fields[1] == ^uint64(0) {
		return nil, errDamagedCheckpoint
	}
	return &flows.Cursor{Epoch: *fields[0], Index: *fields[1]}, nil
}

// saveCursor usa un temporal exclusivo: un resto huérfano no impide guardar y
// solo se borra el propio.
func saveCursor(path string, cursor flows.Cursor) (err error) {
	file, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*.checkpoint.tmp")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			file.Close()
			os.Remove(file.Name())
		}
	}()
	if _, err = fmt.Fprintf(file, "[%d,%d]", cursor.Epoch, cursor.Index); err != nil {
		return err
	}
	if err = file.Sync(); err != nil {
		return err
	}
	if err = file.Close(); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}
