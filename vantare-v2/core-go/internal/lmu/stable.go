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

// eachUsed recorre las zonas de b que lee el traductor, según los coches que
// dice b: la cabecera, las filas de clasificación, la ranura de cada fila de
// telemetría con su compuesto y la fila entera del jugador. Son unos 32 KB con 47
// coches, de los 324 de la imagen. Para si visit devuelve false.
func eachUsed(b []byte, visit func(from, to int) bool) bool {
	count := int(i32(b, 1736))
	if count < 0 || count > maxVehicles {
		count = 0 // admit la rechaza por la cabecera
	}
	if !visit(0, scoringBase+count*scoringStride) {
		return false
	}
	player := int32(-1)
	for i := range count {
		if row := b[scoringBase+i*scoringStride:]; row[196] == 1 {
			player = i32(row, 0) // con dos, admit rechaza la imagen
			break
		}
	}
	for i := range count {
		at, size := telemetryBase+i*telemetryStride, 4
		if player >= 0 && i32(b, at) == player {
			size = telemetryStride
		}
		if !visit(at, at+size) {
			return false
		}
		if size == telemetryStride {
			continue
		}
		if !visit(at+compoundOffset, at+compoundOffset+compoundName) || !visit(at+rearOffset, at+rearOffset+rearName) {
			return false
		}
		for wheel := range 4 {
			if w := at + wheelCompoundOffset + wheel*wheelStride; !visit(w, w+1) {
				return false
			}
		}
	}
	return true
}

// readUsed copia de view lo que se usa hasta que la copia es igual a la vista: si
// el juego estaba escribiendo se repite, con un tope.
func readUsed(destination, view []byte) error {
	for range 4 {
		eachUsed(view, func(from, to int) bool { copy(destination[from:to], view[from:to]); return true })
		if sameUsed(destination, view) {
			return nil
		}
	}
	return errUnstable
}

// sameUsed compara lo que se usa de a.
func sameUsed(a, b []byte) bool {
	return eachUsed(a, func(from, to int) bool { return bytes.Equal(a[from:to], b[from:to]) })
}
