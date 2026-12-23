package core

import (
	"math"

	"vantare/core/internal/domain"
)

// Cronómetro de vuelta cuando la fuente no da su inicio (mLapStartET a 0): se
// ve cruzar la meta. El paso está entre la última muestra de una vuelta y la
// primera de la siguiente y se interpola por distancia, así que el error nunca
// pasa del intervalo entre ambas (0,2 s con la clasificación de LMU a 5 Hz).
//
// Hay hueco hasta el primer cruce visto: al entrar a media vuelta no se sabe
// cuándo empezó; la salida de carrera no sube el contador; y volver al garaje
// o saltar de sitio tira la vuelta en curso. Una vuelta que empieza cruzando
// meta por la calle de boxes sí se cronometra: el juego la cuenta.
const (
	maxCrossingS = 1.0 // más separadas, dos muestras no fechan un cruce
	// Un salto mayor que lo que un coche puede recorrer es un teletransporte.
	maxSpeedMps   = 130.0
	jumpSlackM    = 50.0
	maxLapWatched = 512
)

type lapClock struct {
	source  domain.Source
	session domain.SessionID
	cars    map[domain.CarID]lapWatch
}

type lapWatch struct {
	// Última muestra coherente.
	at, distance float64
	lap          uint32
	// Inicio de la vuelta en curso, en el reloj de la sesión.
	start   float64
	started bool
	// Para cuadrar el inicio con el tiempo oficial de la vuelta anterior: el
	// cruce está en (lo, hi] y official es el último visto.
	lo, hi, previousStart, official float64
	pending                         bool
}

// derive completa LapElapsedS, como estimado, de los coches que no lo traen.
func (c *lapClock) derive(source domain.Source, state *domain.State) {
	if c.session != state.Session.ID || c.source != source {
		clear(c.cars)
		c.source, c.session = source, state.Session.ID
	}
	now, ok1 := currentFinite(state.Session.ElapsedS)
	length, ok2 := positive(state.Session.TrackLengthM)
	if !ok1 || !ok2 {
		return
	}
	if c.cars == nil || len(c.cars) > maxLapWatched {
		c.cars = make(map[domain.CarID]lapWatch, 128)
	}
	for i := range state.Cars {
		car := &state.Cars[i]
		lap, ok1 := car.Laps.Current()
		distance, ok2 := currentFinite(car.LapDistanceM)
		if !ok1 || !ok2 || distance < 0 || distance > length {
			continue // sin muestra: la siguiente decide por la separación
		}
		last, seen := c.cars[car.ID]
		if !seen || now < last.at { // coche nuevo o reloj hacia atrás
			c.cars[car.ID] = lapWatch{at: now, distance: distance, lap: lap}
			continue
		}
		synced := last.observe(now, distance, lap, length, car.LastLapS)
		c.cars[car.ID] = last
		if synced && last.started && car.LapElapsedS.Level == domain.QualityUnavailable {
			car.LapElapsedS = domain.Estimated(max(now-last.start, 0))
		}
	}
}

// observe avanza con una muestra. Es false mientras contador y distancia no
// cuentan la misma vuelta y no se puede publicar un tiempo.
func (w *lapWatch) observe(now, distance float64, lap uint32, length float64, official domain.Quality[float64]) bool {
	since := now - w.at
	moved := distance - w.distance
	switch {
	case lap == w.lap:
		if moved < -length/2 { // la distancia ya volvió a cero y el contador no
			if since <= maxCrossingS {
				return true
			}
			w.started, w.pending = false, false
		} else if math.Abs(moved) > maxSpeedMps*since+jumpSlackM {
			w.started, w.pending = false, false
		}
	case lap == w.lap+1:
		if since == 0 {
			return false // el contador llegó sin reloj nuevo: se fecha en el siguiente
		}
		if distance > length/2 { // el contador llegó antes que la distancia
			if since <= maxCrossingS {
				return false
			}
			w.started, w.pending, w.lap = false, false, lap
			break
		}
		missing := length - w.distance
		travelled := missing + distance
		crossed := since > 0 && since <= maxCrossingS && travelled <= maxSpeedMps*since+jumpSlackM
		previous, had := w.start, w.started
		w.started, w.pending, w.lap = crossed, false, lap
		if crossed {
			w.start = now
			if travelled > 0 {
				w.start = now - float64(since*distance/travelled)
			}
			if had {
				w.lo, w.hi, w.previousStart, w.pending = w.at, now, previous, true
			}
		}
	default:
		w.started, w.pending, w.lap = false, false, lap
	}
	w.at, w.distance = now, distance
	w.reconcile(official)
	return true
}

// reconcile ajusta el inicio al tiempo oficial de la vuelta anterior cuando
// llega y cae dentro del intervalo del cruce; fuera de él, manda lo visto.
func (w *lapWatch) reconcile(official domain.Quality[float64]) {
	v, ok := positive(official)
	if !ok || v == w.official {
		return
	}
	w.official = v
	if w.pending {
		if exact := w.previousStart + v; exact >= w.lo && exact <= w.hi {
			w.start = exact
		}
		w.pending = false
	}
}
