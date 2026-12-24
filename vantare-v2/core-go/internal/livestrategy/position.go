package livestrategy

import (
	"math"
	"time"

	"vantare/core/internal/domain"
)

const (
	// Junto a meta el contador de LMU puede ir adelantado o atrasado.
	lineFrom, lineTo = 0.15, 0.85
	maxSpeedMps      = 130.0
	jumpSlackM       = 50.0
	minLapS          = 10.0
)

// lapTrack sitúa un coche: en qué vuelta va de verdad y a qué ritmo.
type lapTrack struct {
	car        domain.CarID
	at         time.Duration
	metres     float64
	seen       bool
	mid        uint32 // vuelta leída lejos de meta
	known      bool
	fast, slow float64 // segundos por vuelta; se conservan si dejan de llegar
}

type position struct {
	laps     uint32  // completadas
	done     float64 // fracción de la vuelta en curso, por distancia
	phase    float64 // ídem por tiempo: no se rueda igual en toda la vuelta
	measured bool    // hay distancia
}

func (t *lapTrack) observe(c *domain.Car, length domain.Quality[float64], at time.Duration) (position, bool) {
	if t.car != c.ID {
		*t = lapTrack{car: c.ID}
	}
	t.pace(c)
	laps, ok := c.Laps.Current()
	if !ok {
		return position{}, false
	}
	metres, hasMetres := c.LapDistanceM.Current()
	total, hasLength := length.Current()
	if !hasMetres || !hasLength || !finite(metres) || !finite(total) || total <= 0 {
		return position{laps: laps}, true
	}
	// Al cruzar, LMU da distancias algo negativas o mayores que la vuelta.
	done := metres/total - math.Floor(metres/total)
	metres = done * total
	if t.seen {
		moved := math.Abs(math.Remainder(metres-t.metres, total))
		if s := (at - t.at).Seconds(); s < 0 || s > holdLimit.Seconds() || moved > maxSpeedMps*s+jumpSlackM {
			t.known = false // garaje o corte largo
		}
	}
	t.at, t.metres, t.seen = at, metres, true
	near := t.known && laps >= t.mid && laps-t.mid <= 1
	switch {
	case done >= lineFrom && done <= lineTo:
		t.mid, t.known = laps, true
	case near && done > lineTo:
		laps = t.mid
	case near:
		laps = t.mid + 1
	default:
		t.known = false
		return position{}, false
	}
	return position{laps, done, phase(c, done), true}, true
}

func phase(c *domain.Car, done float64) float64 {
	lap, hasLap := lapTime(c.EstimatedLapS)
	at, ok := c.TrackTimeS.Current()
	if v := at / lap; ok && hasLap && finite(v) && math.Abs(v-done) < 0.25 {
		return min(max(v, 0), 1)
	}
	return done
}

// pace guarda el ritmo más rápido creíble y el de una vuelta lenta normal.
func (t *lapTrack) pace(c *domain.Car) {
	best, hasBest := lapTime(c.BestLapS)
	last, hasLast := lapTime(c.LastLapS)
	native, hasNative := lapTime(c.EstimatedLapS)
	// Volver del garaje deja una vuelta cortísima que no lo es.
	hasBest = hasBest && best >= 0.7*native
	hasLast = hasLast && last >= 0.7*native
	fast := t.fast
	for _, v := range [...]struct {
		lap float64
		ok  bool
	}{{best, hasBest}, {last, hasLast}, {native, hasNative && (!hasBest || native >= 0.85*best)}} {
		if v.ok && (fast == 0 || v.lap < fast) {
			fast = v.lap
		}
	}
	if fast == 0 {
		return
	}
	// Su vuelta lenta no sigue a la última: saltaría con cada parada.
	t.fast, t.slow = fast, max(fast, min(native, fast*1.15))*1.05
}

func lapTime(q domain.Quality[float64]) (float64, bool) {
	v, ok := q.Current()
	return v, ok && finite(v) && v >= minLapS
}
