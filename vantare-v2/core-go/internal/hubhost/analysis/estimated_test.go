package analysis

import (
	"math"
	"testing"
)

// old es una vuelta de 1000 m a 60 fotos por segundo con posición a 5 Hz y, como
// tiempo, la estimación según la posición. speed da los m/s en cada metro.
func old(speed func(d float64) float64) (ticks []tick, seconds float64) {
	d, held := 0.0, 0.0
	for i := 0; d < 1000; i++ {
		if i%12 == 0 {
			held = d
		}
		v := speed(d)
		ticks = append(ticks, tick{at(held, held/50, v), uint64(100 + i)})
		d += v / 60
		seconds += 1.0 / 60
	}
	return ticks, seconds
}

func TestAnOldRecordingGetsItsTimesBack(t *testing.T) {
	for name, speed := range map[string]func(float64) float64{
		"seguida": func(float64) float64 { return 50 },
		"segunda más lenta": func(d float64) float64 {
			if d > 500 {
				return 25
			}
			return 50
		},
	} {
		ticks, want := old(speed)
		rebuild(ticks)
		if got := *ticks[len(ticks)-1].sample.Elapsed; math.Abs(got-want) > 0.4 {
			t.Errorf("%s: %.2f s, se esperaban %.2f", name, got, want)
		}
	}
	// Parado seis segundos y en pausa otros tantos: la parada cuenta y la pausa no.
	ticks, want := old(func(float64) float64 { return 50 })
	var all []tick
	shift := uint64(0)
	for i, one := range ticks {
		one.sequence += shift
		all = append(all, one)
		if i == 600 {
			stopped := at(*one.sample.Distance, 0, 0)
			for range 360 {
				one.sequence++
				shift++
				all = append(all, tick{stopped, one.sequence})
			}
			want += 6
		}
		if i == 900 {
			for range 360 {
				one.sequence++
				shift++
				all = append(all, tick{at(*one.sample.Distance, 0, 50), one.sequence})
			}
		}
	}
	rebuild(all)
	if got := *all[len(all)-1].sample.Elapsed; math.Abs(got-want) > 0.6 {
		t.Errorf("parada y pausa: %.2f s, se esperaban %.2f", got, want)
	}
}
