package lmu

import (
	"slices"
	"testing"

	"vantare/core/internal/domain"
)

// r14Mark da una imagen de clasificación con el tiempo agotado y el piloto aún
// en su vuelta; con rival, uno de ellos ya vio la bandera a cuadros.
func r14Mark(t *testing.T, clock float64, rival bool) ([]byte, string) {
	b, build := frame47(t)
	b = slices.Clone(b)
	put32(b, 1696, 5)
	put64(b, 1700, clock)
	put64(b, 1708, 900)
	put32(b, 1716, timed)
	b[gamePhaseOffset] = 5
	for row := range 47 {
		r := b[scoringBase+row*scoringStride:]
		r[103] = 0
		if r[196] == 1 {
			r[198] = 0 // en la grabación el piloto está en boxes
		}
		if rival && r[196] != 1 {
			r[103], rival = 1, false
		}
	}
	return b, build
}

// En clasificación, la vuelta empezada antes del cero cuenta. Que un rival (o un
// coche parado en su garaje) ya tenga la bandera no acaba la del piloto.
func TestR14FinDeClasificacionConElPilotoEnSuVuelta(t *testing.T) {
	var tr translator
	b, build := r14Mark(t, 899.8, false)
	see(t, &tr, b, build, ms(200))
	b, _ = r14Mark(t, 900.1, true)
	s := see(t, &tr, b, build, ms(400)).State
	if s.Session.Timing.FinishedAtS.Level != domain.QualityUnavailable {
		t.Fatalf("sesión acabada a los %.1f s con el piloto en la vuelta %d, fase %d", s.Session.Timing.FinishedAtS.Value, s.PlayerCar().Laps.Value+1, 5)
	}
}

// LMU deja montar un compuesto por esquina y lo publica en cada rueda
// (mWheel[i].mCompoundType, +241); los nombres por eje no lo distinguen.
func TestR14CompuestoDistintoEnCadaLado(t *testing.T) {
	raw, build := frame47(t)
	b := slices.Clone(raw)
	tele := b[telemetryBase+slotRow(b, 0)*telemetryStride:]
	copy(tele[620:638], "Medium\x00")
	copy(tele[638:656], "Medium\x00")
	for wheel, compound := range [4]byte{1, 2, 1, 2} { // izquierdas medias, derechas duras
		tele[848+wheel*260+241] = compound
	}
	var tr translator
	if got := see(t, &tr, b, build, ms(1)).State.Cars[0].TyreCompound; got.Level != domain.QualityUnavailable {
		t.Fatalf("con las derechas duras dice %v como dato fiable", got)
	}
}
