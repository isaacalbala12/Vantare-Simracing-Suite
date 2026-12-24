package core

import (
	"math"
	"math/rand/v2"
	"testing"

	"vantare/core/internal/domain"
)

// passed solo mira los tramos cercanos; mirarlos todos, como con near lleno,
// tiene que dar exactamente lo mismo. Con paradas, cortes, trompos, marcha atrás,
// teletransportes y muchos tramos en la misma marca.
func TestPassedNeedsOnlyTheNearLegs(t *testing.T) {
	const length = 4000.0
	known := 0
	for seed := range uint64(40) {
		r := rand.New(rand.NewPCG(seed, 5))
		tr := &track{lo: 1}
		now, s, v := r.Float64()*20-10, r.Float64()*length, 50.0
		for range 4000 {
			since := 0.2
			switch r.IntN(60) {
			case 0:
				v = 0
			case 1, 2:
				v = 10 + r.Float64()*70
			case 3:
				v = -3
			case 4:
				since = r.Float64() * 12
			case 5:
				if r.IntN(10) == 0 {
					s += r.Float64() * length
				}
			}
			now += since
			s = max(0, s+v*since)
			car := domain.Car{Laps: domain.Reliable(uint32(s / length)), VelocityMps: domain.Reliable([2]float64{v, 0}),
				InPits: domain.Reliable(math.Mod(s, length) < 200 && seed%2 == 0)}
			tr.sample(now, math.Mod(s, length)/length, length, &car, true)
			all := *tr
			for i := range all.near {
				all.near[i] = math.MaxUint32
			}
			for range 4 {
				u := tr.u - r.Float64()*1.3 + 0.02
				if r.IntN(4) == 0 {
					u = tr.legs[r.IntN(len(tr.legs))].u // justo en un tramo
				}
				if r.IntN(8) == 0 {
					u = math.Floor(u*marksPerLap) / marksPerLap
				}
				when, ok, hole := tr.passed(u)
				if w, o, h := all.passed(u); w != when || o != ok || h != hole {
					t.Fatalf("semilla %d, u %v: %v %v %v, mirándolos todos %v %v %v", seed, u, when, ok, hole, w, o, h)
				}
				if ok {
					known++
				}
			}
		}
	}
	if known < 200_000 {
		t.Fatalf("solo %d consultas con dato", known)
	}
}
