package lmu

import (
	"errors"
	"math/rand/v2"
	"reflect"
	"slices"
	"testing"
)

// Lo que eachUsed se salta no cambia nada: con basura ahí, la observación (o el
// rechazo) es la misma. Con la parrilla entera, sin jugador, con dos, con huecos
// repetidos o fuera de rango y con cualquier número de coches.
func TestWhatIsNotCopiedIsNotUsed(t *testing.T) {
	raw, build := frame47(t)
	r := rand.New(rand.NewPCG(1, 2))
	player := -1
	for i := range 47 {
		if raw[scoringBase+i*scoringStride+196] == 1 {
			player = i
		}
	}
	if player < 0 {
		t.Fatal("grabación sin jugador")
	}
	for name, change := range map[string]func([]byte){
		"tal cual":           func([]byte) {},
		"sin jugador":        func(b []byte) { b[scoringBase+player*scoringStride+196] = 0 },
		"dos jugadores":      func(b []byte) { b[scoringBase+((player+3)%47)*scoringStride+196] = 1 },
		"ranura imposible":   func(b []byte) { put32(b, telemetryBase+player*telemetryStride, -1) },
		"ranura repetida":    func(b []byte) { copy(b[telemetryBase:telemetryBase+4], b[telemetryBase+player*telemetryStride:]) },
		"un coche":           func(b []byte) { put32(b, 1736, 1) },
		"ninguno":            func(b []byte) { put32(b, 1736, 0) },
		"104":                func(b []byte) { put32(b, 1736, 104) },
		"105":                func(b []byte) { put32(b, 1736, 105) },
		"negativo":           func(b []byte) { put32(b, 1736, -1) },
		"rival sin fila":     func(b []byte) { put32(b, telemetryBase+((player+1)%47)*telemetryStride, 9999) },
		"jugador en el hoyo": func(b []byte) { put32(b, scoringBase+player*scoringStride, -5) },
	} {
		whole := slices.Clone(raw)
		change(whole)
		partial := make([]byte, objectOutSize)
		for i := range partial {
			partial[i] = byte(r.Uint32())
		}
		if err := readUsed(partial, whole); err != nil {
			t.Fatal(name, err)
		}
		if name == "tal cual" {
			used := 0
			eachUsed(whole, func(from, to int) bool { used += to - from; return true })
			if used > 32<<10 {
				t.Errorf("copia %d bytes", used)
			}
		}
		var a, b translator
		want, wantErr := a.observe(whole, build, ms(1))
		got, gotErr := b.observe(partial, build, ms(1))
		if !errors.Is(gotErr, wantErr) || !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %v / %v", name, gotErr, wantErr)
		}
	}
}

// Un cambio en lo que se usa se nota; el juego escribiendo a la vez, no pasa.
func TestUsedChangesAreSeenAndTearsAreRejected(t *testing.T) {
	raw, _ := frame47(t)
	previous, next := slices.Clone(raw), slices.Clone(raw)
	eachUsed(raw, func(from, to int) bool {
		for _, at := range []int{from, to - 1} {
			next[at] ^= 1
			if sameUsed(previous, next) || sameUsed(next, previous) {
				t.Errorf("no ve el cambio en %d", at)
			}
			next[at] ^= 1
		}
		return true
	})
	if !sameUsed(previous, next) {
		t.Error("iguales y dice que no")
	}
}
