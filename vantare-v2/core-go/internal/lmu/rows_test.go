package lmu

import (
	"encoding/binary"
	"math"
	"testing"

	"vantare/core/internal/domain"
)

// Una fila imposible de un rival se descarta sola; la del jugador sigue
// invalidando la imagen, porque sin ella no hay nada que enseñar.
func TestOneImpossibleRivalRowDoesNotBlindTheGrid(t *testing.T) {
	const rival, player = scoringBase + 2*scoringStride, scoringBase + 42*scoringStride
	put16 := func(b []byte, at int, v int16) { binary.LittleEndian.PutUint16(b[at:], uint16(v)) }
	put64 := func(b []byte, at int, v float64) { binary.LittleEndian.PutUint64(b[at:], math.Float64bits(v)) }
	for name, spoil := range map[string]func(b []byte, row int){
		"vueltas negativas":   func(b []byte, row int) { put16(b, row+100, -1) },
		"distancia no finita": func(b []byte, row int) { put64(b, row+104, math.NaN()) },
		"posición cero":       func(b []byte, row int) { b[row+199] = 0 },
		"posición repetida":   func(b []byte, row int) { b[row+199] = b[scoringBase+199] },
		"sector imposible":    func(b []byte, row int) { b[row+102] = 9 },
		"sin telemetría":      func(b []byte, row int) { binary.LittleEndian.PutUint32(b[row:], 9999) },
		"nombre sin final": func(b []byte, row int) {
			for i := range 64 {
				b[row+36+i] = 'x'
			}
		},
	} {
		frame := fixture(t, fixtureRoot+track1420)
		spoil(frame, rival)
		var tr translator
		o, err := tr.observe(frame, "1.4.2.0", 0)
		if err != nil {
			t.Errorf("%s en un rival: %v, todos sin datos", name, err)
			continue
		}
		if len(o.State.Cars) != 42 || o.State.Player == nil || o.State.PlayerCar() == nil || o.State.SourceState != domain.SourceStateLive {
			t.Errorf("%s: %d coches", name, len(o.State.Cars))
		}
		if name == "posición repetida" {
			continue // contra el jugador sobra la fila del rival, ya probado
		}
		frame = fixture(t, fixtureRoot+track1420)
		spoil(frame, player)
		if _, err := tr.observe(frame, "1.4.2.0", 0); err == nil {
			t.Errorf("%s en el jugador: admitida", name)
		}
	}
}

// Detrás de la fila descartada no se inventan la posición de clase ni el
// intervalo, que en LMU es con el coche que ya no se ve.
func TestNothingIsGuessedBehindADiscardedRow(t *testing.T) {
	frame := fixture(t, fixtureRoot+track1420)
	binary.LittleEndian.PutUint32(frame[1696:], 10) // carrera
	rival := scoringBase + 2*scoringStride
	missing := uint32(frame[rival+199])
	frame[rival+102] = 9
	var tr translator
	o, err := tr.observe(frame, "1.4.2.0", 0)
	if err != nil || o.State.Session.MissingPosition != missing {
		t.Fatal(err, o.State.Session.MissingPosition, missing)
	}
	behind := 0
	for _, car := range o.State.Cars {
		if car.Position.Value != missing+1 {
			continue
		}
		behind++
		if car.GapAhead != (domain.Quality[domain.Gap]{}) {
			t.Errorf("intervalo con un coche que no está: %+v", car.GapAhead)
		}
	}
	if behind != 1 {
		t.Fatalf("P%d: %d coches", missing+1, behind)
	}
}
