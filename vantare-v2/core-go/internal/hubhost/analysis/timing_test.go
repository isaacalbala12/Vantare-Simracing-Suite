package analysis

import (
	"math"
	"testing"
)

func at(distance, elapsed, speed float64) *Sample {
	return &Sample{Distance: &distance, Elapsed: &elapsed, Speed: &speed}
}

func TestOfficialTimeClosesTheLap(t *testing.T) {
	ms := uint32(100_000)
	lap := &Lap{Sealed: true, OfficialMs: &ms}
	samples := []*Sample{at(0, 0, 40), at(3992, 99.7, 40), at(3992, 99.9, 40)}
	official(lap, samples, 4000) // faltan 8 m a 40 m/s: 99,9 s frente a 100
	if got := *samples[1].Elapsed; math.Abs(got-99.7*100/99.9) > 1e-9 {
		t.Fatal(got)
	}
	// Un tiempo oficial de otra vuelta no estira nada.
	other := []*Sample{at(0, 0, 40), at(2000, 50, 40)}
	official(lap, other, 4000)
	if *other[1].Elapsed != 50 {
		t.Fatal(*other[1].Elapsed)
	}
}
