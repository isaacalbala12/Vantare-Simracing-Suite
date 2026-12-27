package core

import (
	"sort"

	"vantare/core/internal/domain"
)

const (
	sampleIntervalS  = 0.1   // cadencia de muestreo, en tiempo de vuelta
	wrapMinimumDropM = 100.0 // caída de distancia que delata el cruce de meta
	maxLapSamples    = 18_000
)

// deltaTracker es el delta de respaldo del jugador frente a su mejor vuelta
// completada.
type deltaTracker struct {
	last      reading
	hasLast   bool
	candidate []point
	// reference es la vuelta más rápida (vacía = ninguna) y referenceS su
	// duración. Se intercambia con candidate para no reservar.
	reference  []point
	referenceS float64
	// wrapped: se cruzó la meta y el contador de vueltas aún no lo refleja.
	wrapped, truncated, startedAtLine bool
}

type reading struct {
	lap                          uint32
	distance, elapsed, trackSize float64
}

type point struct{ distance, elapsed float64 }

func (t *deltaTracker) reset() {
	*t = deltaTracker{candidate: t.candidate[:0], reference: t.reference[:0]}
}

// invalidate pierde la vuelta en curso; la referencia se conserva.
func (t *deltaTracker) invalidate() {
	t.hasLast = false
	t.candidate = t.candidate[:0]
	t.wrapped, t.truncated, t.startedAtLine = false, false, false
}

func (t *deltaTracker) derive(player *domain.Player, car *domain.Car, trackLength domain.Quality[float64]) {
	now, ok := readingOf(car, trackLength)
	if pits, _ := car.InPits.Current(); !ok || pits {
		t.invalidate()
		return
	}
	t.advance(now)
	// Un delta nativo actual siempre gana.
	if current(player.DeltaBestS) {
		return
	}
	if reference, ok := interpolate(t.reference, now.distance); ok {
		if delta := now.elapsed - reference; isFinite(delta) {
			player.DeltaBestS = domain.Estimated(delta)
		}
	}
}

func readingOf(car *domain.Car, trackLength domain.Quality[float64]) (reading, bool) {
	length, ok1 := trackLength.Current()
	lap, ok2 := car.Laps.Current()
	distance, ok3 := car.LapDistanceM.Current()
	elapsed, ok4 := car.LapElapsedS.Current()
	ok := ok1 && ok2 && ok3 && ok4 && isFinite(length) && length > 0 && isFinite(distance) &&
		isFinite(elapsed) && distance >= 0 && distance <= length && elapsed >= 0
	return reading{lap, distance, elapsed, length}, ok
}

func (t *deltaTracker) advance(now reading) {
	last := t.last
	if !t.hasLast {
		t.last, t.hasLast = now, true
		t.startLap(now, false)
		return
	}
	step := int64(now.lap) - int64(last.lap)
	// Cruce de meta: de los últimos metros a los primeros.
	crossed := last.distance >= float64(0.98*last.trackSize) && now.distance <= float64(0.02*now.trackSize)
	switch {
	case step < 0: // vuelta hacia atrás: nada comparable
		t.reset()
		t.last, t.hasLast = now, true
		t.startLap(now, false)
	case step == 0:
		switch {
		case now.distance+wrapMinimumDropM <= last.distance:
			// Distancia y tiempo ya son de la vuelta siguiente: no se muestrea.
			t.wrapped = crossed
			if !t.wrapped {
				t.candidate = t.candidate[:0]
				t.startedAtLine = false
			}
			t.last = now
		case t.wrapped: // esperando al contador de vueltas
			t.last = now
		case now.distance < last.distance:
			// Un retroceso menor también pierde la candidata.
			t.candidate = t.candidate[:0]
			t.startedAtLine = false
			t.last = now
		case now.elapsed >= last.elapsed:
			t.sample(now)
			t.last = now
		}
	default:
		crossed = t.wrapped || crossed
		if step == 1 && crossed {
			t.completeLap(last.trackSize)
		}
		t.last = now
		t.startLap(now, step == 1 && crossed)
	}
}

// sample muestrea cada sampleIntervalS y sustituye la última muestra si la
// distancia no cambió.
func (t *deltaTracker) sample(now reading) {
	p := point{now.distance, now.elapsed}
	if len(t.candidate) == 0 {
		t.candidate = append(t.candidate, p)
		return
	}
	last := &t.candidate[len(t.candidate)-1]
	switch {
	case now.elapsed-last.elapsed < sampleIntervalS:
	case now.distance-last.distance < 0x1p-52 && last.distance-now.distance < 0x1p-52:
		*last = p
	case len(t.candidate) < maxLapSamples:
		t.candidate = append(t.candidate, p)
	default:
		t.truncated = true // una vuelta truncada nunca gana
	}
}

func (t *deltaTracker) completeLap(length float64) {
	n := len(t.candidate)
	if n == 0 {
		return
	}
	last := t.candidate[n-1]
	// Cobertura: muestras en el 2 % inicial y final y un cruce observado.
	covers := t.startedAtLine && t.candidate[0].distance <= float64(0.02*length) &&
		last.distance >= float64(0.98*length)
	if !t.truncated && covers && n >= 2 && last.elapsed > 0 &&
		(len(t.reference) == 0 || last.elapsed < t.referenceS) {
		t.reference, t.candidate = t.candidate, t.reference
		t.referenceS = last.elapsed
	}
	t.candidate = t.candidate[:0]
}

func (t *deltaTracker) startLap(now reading, crossed bool) {
	t.startedAtLine = crossed
	t.candidate = append(t.candidate[:0], point{now.distance, now.elapsed})
	t.wrapped, t.truncated = false, false
}

// interpolate es lineal por distancia; nada fuera del tramo muestreado.
func interpolate(samples []point, distance float64) (float64, bool) {
	n := len(samples)
	if n < 2 || distance < samples[0].distance || distance > samples[n-1].distance {
		return 0, false
	}
	// Las distancias no decrecen: primer tramo cuyo final alcanza distance.
	i := sort.Search(n-1, func(i int) bool { return samples[i+1].distance >= distance })
	if i >= n-1 {
		return 0, false
	}
	left, right := samples[i], samples[i+1]
	span := right.distance - left.distance
	if span <= 0 {
		return 0, false
	}
	ratio := (distance - left.distance) / span
	elapsed := left.elapsed + float64(ratio*(right.elapsed-left.elapsed))
	return elapsed, isFinite(elapsed)
}

func positive(q domain.Quality[float64]) (float64, bool) {
	v, ok := q.Current()
	return v, ok && isFinite(v) && v > 0
}

// deltaReferences: deltas frente a la vuelta óptima (mejores sectores propios)
// y a la mejor del líder de clase (#1497), escalando la traza de la mejor
// vuelta propia por r = referencia/mejor. Un valor nativo gana.
func deltaReferences(player *domain.Player, car *domain.Car, cars []domain.Car) {
	delta, ok1 := player.DeltaBestS.Current()
	elapsed, ok2 := car.LapElapsedS.Current()
	best, ok3 := positive(car.BestLapS)
	if !ok1 || !ok2 || !ok3 || !isFinite(delta) || !isFinite(elapsed) || elapsed < 0 {
		return
	}
	if pits, _ := car.InPits.Current(); pits {
		return
	}
	scaled := func(reference float64) domain.Quality[float64] {
		r := reference / best
		return domain.Estimated(float64(elapsed*(1-r)) + float64(delta*r))
	}
	if !current(player.DeltaOptimalS) && len(car.BestSectorsS) > 0 {
		optimal, all := 0.0, true
		for _, sector := range car.BestSectorsS {
			v, ok := positive(sector)
			optimal, all = optimal+v, all && ok
		}
		if all {
			player.DeltaOptimalS = scaled(optimal)
		}
	}
	if current(player.DeltaLeaderS) {
		return
	}
	for i := range cars {
		other := &cars[i]
		sameClass := (other.Class == nil) == (car.Class == nil) && (car.Class == nil || other.Class.ID == car.Class.ID)
		if position, ok := other.ClassPosition.Current(); sameClass && ok && position == 1 {
			if leader, ok := positive(other.BestLapS); ok {
				player.DeltaLeaderS = scaled(leader)
			}
			return
		}
	}
}
