package analysis

import (
	"math"
	"testing"
)

// Fotos a 60 Hz de una posición que cambia a 5 Hz, a 50 m/s.
func photos(from, seconds float64, gap func(distance float64) float64) []*Sample {
	var out []*Sample
	for i := range int(seconds * 60) {
		t := from + float64(i)/60
		refresh := from + float64(i/12)/5
		d := gap(50 * refresh)
		out = append(out, at(d, t, 50))
	}
	return out
}

func segments(points []point) (n uint64) {
	for _, p := range points {
		n = max(n, p.segment+1)
	}
	return n
}

func TestRepeatedPositionsAreNotJumps(t *testing.T) {
	steady := photos(0, 4, func(d float64) float64 { return d })
	for name, c := range map[string]struct {
		samples []*Sample
		want    uint64
	}{
		"seguida": {steady, 1},
		"vuelta a boxes": {photos(0, 4, func(d float64) float64 {
			if d > 100 {
				return d + 900
			}
			return d
		}), 2},
		"reinicio": {photos(0, 4, func(d float64) float64 {
			if d > 100 {
				return d - 100
			}
			return d
		}), 2},
		"corte de grabación": {append(append(append([]*Sample(nil), steady[:60]...), nil), steady[60:]...), 2},
		"parada en pista": {photos(0, 8, func(d float64) float64 {
			if d > 100 {
				return math.Max(100, d-250)
			}
			return d
		}), 1},
	} {
		got := channel(c.samples, elapsedOf)
		if segments(got) != c.want {
			t.Errorf("%s: %d tramos, se esperaban %d", name, segments(got), c.want)
		}
		for i := 1; i < len(got); i++ {
			if got[i].segment == got[i-1].segment && got[i].distance <= got[i-1].distance {
				t.Errorf("%s: el punto %d no avanza", name, i)
				break
			}
		}
	}
}
