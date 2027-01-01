package acc

import (
	"math"
	"testing"
	"time"

	"vantare/core/internal/domain"
)

// Llevar al rival al instante del jugador no le hace dar saltos ni ir hacia
// atrás en la grabación real: lo que ven el mapa y los widgets.
func TestAdvancedRivalsDoNotJump(t *testing.T) {
	run := func() (biggest float64, backwards, long, steps int) {
		replay := openCorpus(t)
		last := map[domain.CarID]domain.Pose{}
		for _, more := replay.NextRecordedAt(); more; _, more = replay.NextRecordedAt() {
			o, ok, err := replay.Poll(121 * time.Second)
			if err != nil {
				t.Fatal(err)
			}
			if !ok || o.State.Player == nil {
				continue
			}
			for _, car := range o.State.Cars {
				pose, placed := car.Pose.Current()
				velocity, moving := car.VelocityMps.Current()
				if car.ID == o.State.Player.Car || !placed || !moving {
					delete(last, car.ID)
					continue
				}
				if before, ok := last[car.ID]; ok {
					dx, dy := pose.XM-before.XM, pose.YM-before.YM
					step := math.Hypot(dx, dy)
					// Un teletransporte a boxes no es cosa de esto.
					if step < 30 {
						biggest = max(biggest, step)
						steps++
						if step > 3 {
							long++
						}
						if step > 1 && dx*velocity[0]+dy*velocity[1] < 0 {
							backwards++
						}
					}
				}
				last[car.ID] = pose
			}
		}
		return
	}
	biggest, backwards, long, steps := run()
	AsRust(t)
	rawBiggest, rawBackwards, rawLong, _ := run()
	t.Logf("con el instante del jugador: paso máx %.2f m, %d atrás, %d de más de 3 m; sin él: %.2f m, %d, %d (de %d)",
		biggest, backwards, long, rawBiggest, rawBackwards, rawLong, steps)
	if biggest > rawBiggest || backwards > rawBackwards || long > rawLong || steps == 0 {
		t.Error("el rival salta más que antes")
	}
}

// Sin datos nuevos el rival no sigue corriendo: como mucho velocityTTL.
func TestAdvanceStopsAtTheVelocityTTL(t *testing.T) {
	v := velocity{filtered: true, filteredValue: [2]float64{50, 0}}
	for to, want := range map[time.Duration]float64{0: 0, 100 * time.Millisecond: 5, time.Second: 15} {
		if got := v.advance(domain.Pose{}, 0, to).XM; math.Abs(got-want) > 1e-9 {
			t.Error(to, got, want)
		}
	}
	if got := v.advance(domain.Pose{}, time.Second, 0).XM; got != 0 {
		t.Error("hacia atrás", got)
	}
}
