package lmu

import (
	"encoding/binary"
	"math"
	"testing"
)

// El cronómetro es el reloj de sesión menos mLapStartET: corre con el coche
// parado. mTimeIntoLap sale de la posición y no se mueve.
func TestLapClockRunsWhileThePositionTimeStands(t *testing.T) {
	frame := fixture(t, fixtureRoot+track1420)
	row := scoringBase + 42*scoringStride
	put := func(at int, v float64) { binary.LittleEndian.PutUint64(frame[at:], math.Float64bits(v)) }
	put(row+464, 12.5)
	for _, tc := range []struct {
		now, start float64
		want       float64
		ok         bool
		what       string
	}{
		{1000, 940, 60, true, "un minuto de vuelta"},
		{1090, 940, 150, true, "parado: el reloj sigue"},
		{1000, 0, 0, false, "LMU sin inicio de vuelta"},
		{1000, 1001, 0, false, "inicio posterior al reloj"},
		{1000, math.NaN(), 0, false, "inicio imposible"},
	} {
		put(1700, tc.now)
		put(row+256, tc.start)
		o, ok, err := NewReplay("1.4.2.0", []ReplayEvent{{Kind: ReplayEventShm, Frame: frame}}).Poll(0)
		if !ok || err != nil {
			t.Fatal(err)
		}
		car := o.State.PlayerCar()
		got, ok := car.LapElapsedS.Current()
		if ok != tc.ok || ok && math.Abs(got-tc.want) > 1e-9 {
			t.Errorf("%s: cronómetro %v ok=%v", tc.what, got, ok)
		}
		if position, ok := car.TrackTimeS.Current(); !ok || position != 12.5 {
			t.Errorf("%s: tiempo por posición %v ok=%v", tc.what, position, ok)
		}
	}
}
