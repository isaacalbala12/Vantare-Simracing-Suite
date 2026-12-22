package lmu

import (
	"bytes"
	"errors"
)

const objectOutSize = 324820

var (
	errUnstable     = errors.New("el snapshot de LMU no se estabilizó")
	errSnapshotSize = errors.New("buffers de tamaño distinto al layout de LMU")
)

func readStable(destination, scratch []byte, snapshot func([]byte) error) error {
	if len(destination) != objectOutSize || len(scratch) != objectOutSize {
		return errSnapshotSize
	}
	if err := snapshot(destination); err != nil {
		return err
	}
	for range 3 {
		if err := snapshot(scratch); err != nil {
			return err
		}
		if bytes.Equal(destination, scratch) {
			return nil
		}
		copy(destination, scratch)
	}
	return errUnstable
}
