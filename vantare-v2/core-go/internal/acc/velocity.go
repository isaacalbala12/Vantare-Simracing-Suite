package acc

// Velocidad como diferencia de poses con el reloj de vuelta de la misma fuente.

import (
	"math"
	"time"

	"vantare/core/internal/domain"
)

const (
	velocityTTL = 300 * time.Millisecond
	noiseM      = 0.05
	maxSpeed    = 110.0 // m/s
	maxAccel    = 40.0  // m/s²
	filterS     = 0.1
)

type sample struct {
	position [2]float64
	clock    float64
	// Vuelta y piloto (UDP) o vuelta y carID (graphics): cambiar corta la serie.
	identity [2]uint32
	at       time.Duration
}

type velocity struct {
	previous, raw, filtered bool
	last                    sample
	rawValue, filteredValue [2]float64
	filteredAt              time.Duration
}

func distanceBetween(a, b [2]float64) float64 { return math.Hypot(a[0]-b[0], a[1]-b[1]) }

// update admite una muestra; nil corta la serie.
func (v *velocity) update(s *sample) {
	if s != nil && !(isFinite(s.clock) && s.clock >= 0 && isFinite(s.position[0]) && isFinite(s.position[1])) {
		s = nil
	}
	previous, had := v.last, v.previous
	linked := s != nil && had && s.identity == previous.identity && s.at >= previous.at && s.at-previous.at < velocityTTL
	if linked {
		dt := s.clock - previous.clock
		// Los duplicados no refrescan; graphics rápida acumula 50 ms de fuente
		// para no amplificar ruido.
		same := math.Float64bits(s.position[0]) == math.Float64bits(previous.position[0]) &&
			math.Float64bits(s.position[1]) == math.Float64bits(previous.position[1])
		if dt == 0 && same || dt > 0 && dt < 0.05 && distanceBetween(s.position, previous.position) <= float64(maxSpeed*dt)+noiseM {
			return
		}
	}
	v.previous = s != nil
	if s != nil {
		v.last = *s
	}
	var raw [2]float64
	var dt float64
	ok := linked
	if ok {
		dt = s.clock - previous.clock
		ok = dt >= 0.05 && dt <= 0.3
	}
	if ok {
		dx, dy := s.position[0]-previous.position[0], s.position[1]-previous.position[1]
		if math.Hypot(dx, dy) > noiseM {
			raw = [2]float64{dx / dt, dy / dt}
		}
		// Un teletransporte o un salto incompatible con conducir no vale.
		if math.Hypot(raw[0], raw[1]) > maxSpeed ||
			v.raw && distanceBetween(raw, v.rawValue) > float64(maxAccel*dt)+4*noiseM/dt {
			ok = false
		}
	}
	if !ok {
		v.raw, v.filtered = false, false
		return
	}
	// Tres poses y dos velocidades compatibles antes de publicarla.
	if v.raw {
		old := v.rawValue
		if v.filtered {
			old = v.filteredValue
		}
		alpha := dt / (filterS + dt)
		v.filteredValue = [2]float64{
			old[0] + float64(alpha*(raw[0]-old[0])),
			old[1] + float64(alpha*(raw[1]-old[1])),
		}
		v.filtered, v.filteredAt = true, s.at
	}
	v.raw, v.rawValue = true, raw
}

// advanceRivals solo lo apagan las pruebas de conformidad: Rust no llevaba a
// los rivales al instante del jugador, y es la única diferencia declarada.
var advanceRivals = true

// advance lleva p, tomada en from, hasta to. Solo hacia delante y como mucho
// velocityTTL: sin datos nuevos se queda ahí, sin saltar atrás.
func (v *velocity) advance(p domain.Pose, from, to time.Duration) domain.Pose {
	if v.filtered && advanceRivals {
		s := min(max(to-from, 0), velocityTTL).Seconds()
		p.XM += float64(v.filteredValue[0] * s)
		p.YM += float64(v.filteredValue[1] * s)
	}
	return p
}

func (v *velocity) quality(now time.Duration) domain.Quality[[2]float64] {
	switch {
	case !v.filtered:
		return domain.Quality[[2]float64]{}
	case now >= v.filteredAt && now-v.filteredAt < velocityTTL:
		return domain.Estimated(v.filteredValue)
	}
	return domain.Stale(v.filteredValue)
}
