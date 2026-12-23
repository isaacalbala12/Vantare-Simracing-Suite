package flows

import (
	"math"
	"testing"

	"vantare/core/internal/domain"
)

// timed es una foto con reloj de sesión y sin cronómetro del simulador.
func timed(lap uint32, clock, distance float64) domain.State {
	s := lapState(lap, distance, 0)
	s.Cars[0].LapElapsedS = domain.Quality[float64]{}
	s.Session.ElapsedS = domain.Reliable(clock)
	s.Session.TrackLengthM = domain.Reliable(1000.0)
	return s
}

func TestWithoutANativeTimerTheSessionClockMeasuresTheLap(t *testing.T) {
	f := newFeed(t, 1, 8)
	f.see(timed(0, 100, 600))  // a media vuelta: nadie vio el paso
	f.see(timed(0, 107, 990))  //
	f.see(timed(1, 107.4, 30)) // meta a un cuarto del intervalo
	f.see(timed(1, 117.4, 30)) // parado: el reloj sigue
	f.series.Flush()
	first, second := f.chunk().Block, f.chunk().Block
	if q := first.Samples[1].ElapsedS; q.Level != domain.QualityEstimated {
		t.Fatalf("vuelta sin inicio visto: %+v", q)
	}
	for i, want := range []float64{0.3, 10.3} {
		if q := second.Samples[i].ElapsedS; q.Level != domain.QualityReliable || math.Abs(q.Value-want) > 1e-9 {
			t.Fatalf("muestra %d: %+v, se esperaba %v", i, q, want)
		}
	}
}

func TestTheNativeTimerWins(t *testing.T) {
	f := newFeed(t, 1, 8)
	state := timed(0, 100, 600)
	state.Cars[0].LapElapsedS = domain.Reliable(61.0)
	f.see(state)
	f.series.Flush()
	if q := f.chunk().Block.Samples[0].ElapsedS; q != domain.Reliable(61.0) {
		t.Fatal(q)
	}
}
