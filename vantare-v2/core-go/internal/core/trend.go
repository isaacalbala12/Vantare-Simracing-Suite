package core

import (
	"math"

	"vantare/core/internal/domain"
)

// trendTracker respalda la tendencia del gap de cada rival (#1497): compara el
// gap cada vez que el jugador cruza la meta; negativo = se acerca. Al adelantar
// no hay tendencia.
type trendTracker struct {
	lap    uint32
	hasLap bool
	gaps   map[domain.CarID]float64 // gap con signo en la última meta
	spare  map[domain.CarID]float64
	trends map[domain.CarID]float64
}

func (t *trendTracker) reset() {
	t.lap, t.hasLap = 0, false
	clear(t.gaps)
	clear(t.trends)
}

func (t *trendTracker) derive(cars []domain.Car, player domain.CarID) {
	var lap uint32
	var hasLap bool
	for i := range cars {
		if cars[i].ID == player {
			lap, hasLap = cars[i].Laps.Current()
			break
		}
	}
	if hasLap && (!t.hasLap || lap != t.lap) {
		crossed := t.hasLap && lap > t.lap && lap-t.lap == 1
		t.lap, t.hasLap = lap, true
		if t.gaps == nil {
			t.gaps, t.spare, t.trends = map[domain.CarID]float64{}, map[domain.CarID]float64{}, map[domain.CarID]float64{}
		}
		clear(t.spare)
		clear(t.trends)
		for i := range cars {
			car := &cars[i]
			gap, ok := car.RelativeS.Current()
			if car.ID == player || !ok || !isFinite(gap) {
				continue
			}
			if old, ok := t.gaps[car.ID]; ok && crossed && math.Signbit(old) == math.Signbit(gap) {
				t.trends[car.ID] = math.Abs(gap) - math.Abs(old)
			}
			t.spare[car.ID] = gap
		}
		t.gaps, t.spare = t.spare, t.gaps
	}
	for i := range cars {
		if current(cars[i].RelativeTrendSPerLap) {
			continue
		}
		if trend, ok := t.trends[cars[i].ID]; ok {
			cars[i].RelativeTrendSPerLap = domain.Estimated(trend)
		}
	}
}
