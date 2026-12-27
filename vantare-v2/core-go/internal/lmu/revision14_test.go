package lmu

import (
	"math"
	"math/rand/v2"
	"slices"
	"testing"

	"vantare/core/internal/domain"
)

// Con bytes al azar en los campos nuevos no sale nada fuera de rango.
func TestR14CamposNuevosAlAzar(t *testing.T) {
	raw, build := frame47(t)
	rng := rand.New(rand.NewPCG(14, 14))
	for range 3000 {
		b := slices.Clone(raw)
		put32(b, 1696, 10)
		b[gamePhaseOffset] = byte(rng.Uint32())
		for row := range 47 {
			r := b[scoringBase+row*scoringStride:]
			r[103] = byte(rng.Uint32())
			put32(b, scoringBase+row*scoringStride+460, int32(rng.Uint32()>>rng.IntN(32)))
			tele := b[telemetryBase+row*telemetryStride:]
			for i := range 36 {
				tele[620+i] = byte(rng.Uint32())
			}
			for i := 542; i < 552; i++ {
				tele[i] = byte(rng.IntN(4))
			}
		}
		var tr translator
		o, err := tr.observe(b, build, ms(1))
		if err != nil {
			t.Fatal(err)
		}
		if d := o.State.Player.Damage.Body; math.IsNaN(d.Value) || d.Value < 0 || d.Value > 1 {
			t.Fatalf("carrocería %+v", d)
		}
		seen := map[uint32]bool{}
		for _, c := range o.State.Cars {
			if g := c.GridPosition; g.Level != domain.QualityUnavailable && (g.Value < 1 || g.Value > maxVehicles || seen[g.Value]) {
				t.Fatalf("salida %+v", g)
			} else if g.Level != domain.QualityUnavailable {
				seen[g.Value] = true
			}
		}
	}
}
