package core

import (
	"math"

	"vantare/core/internal/domain"
)

// Un solo seguimiento por coche, del que salen el cronómetro de vuelta, las
// vueltas de diferencia, las diferencias de clase, la tendencia, el consumo
// previsto y los mejores S2 y S3.
//
// El avance es continuo, en vueltas: contador + distancia/longitud. La
// distancia manda al cruzar meta: quien aún no ha cruzado la salida va en -0,…
// y un contador adelantado o atrasado no mueve nada durante maxCrossingS.
const (
	maxCrossingS = 1.0 // más separadas, dos muestras no fechan un paso
	// Un salto mayor que lo que un coche puede recorrer es un teletransporte.
	maxSpeedMps  = 130.0
	jumpSlackM   = 50.0
	marksPerLap  = 100
	markRing     = 128 // horas de paso de la última vuelta y algo más
	maxTracked   = 256
	startHalfLap = 0.5
)

type progress struct {
	source  domain.Source
	session domain.SessionID
	now     float64
	cars    map[domain.CarID]*track
	// La tendencia es contra el jugador y se mide en sus pasos por meta.
	player domain.CarID
	refLap uint32
}

type track struct {
	// Última muestra coherente.
	at, distance, done float64
	lap                uint32
	// p es el avance en esta foto; seen dice si es de esta foto.
	p, synced   float64
	seen, known bool
	// marks[k%markRing] es cuándo pasó por k/marksPerLap, para lo ≤ k ≤ hi.
	marks  [markRing]float64
	lo, hi int
	// Cronómetro: inicio de la vuelta en curso y lo necesario para cuadrarlo con
	// el tiempo oficial de la anterior. El cruce está en (from, to].
	start, from, to, previousStart, official float64
	started, pending, crossed                bool
	// line es el reloj al cruzar la salida sin que suba el contador (0 = no
	// visto); gone, que ya la cruzó en verde y con el contador a 0 lo siguiente
	// es el final de la primera vuelta.
	line float64
	gone bool
	// Tendencia contra el jugador y mejores S2 y S3 vistos (0 = ninguno).
	reference, trend float64
	seenSectors      [2]float64 // S2 y S3
	hasRef, hasTrend bool
}

// update toma una foto. Sin reloj o longitud no hay avance, pero los sectores sí.
func (g *progress) update(source domain.Source, state *domain.State) {
	if g.session != state.Session.ID || g.source != source {
		clear(g.cars)
		g.source, g.session, g.refLap = source, state.Session.ID, 0
	}
	if g.cars == nil || len(g.cars) > maxTracked {
		g.cars = make(map[domain.CarID]*track, maxTracked)
	}
	now, ok1 := currentFinite(state.Session.ElapsedS)
	length, ok2 := positive(state.Session.TrackLengthM)
	g.now = now
	leader := math.Inf(1)
	for i := range state.Cars {
		car := &state.Cars[i]
		t := g.cars[car.ID]
		if t == nil {
			t = &track{lo: 1}
			g.cars[car.ID] = t
		}
		t.seen, t.crossed = false, false
		t.bestSectors(car)
		lap, ok3 := car.Laps.Current()
		distance, ok4 := currentFinite(car.LapDistanceM)
		if !ok1 || !ok2 || !ok3 || !ok4 || distance < 0 || distance > length {
			continue // sin muestra: la siguiente decide por la separación
		}
		timed := t.sample(now, distance, length, lap, car.LastLapS, state.Session.GamePhase)
		if timed && t.started && car.LapElapsedS.Level == domain.QualityUnavailable {
			car.LapElapsedS = domain.Estimated(max(now-t.start, 0))
		}
		if position, ok := car.Position.Current(); ok && position == 1 {
			leader = t.p
		}
	}
	// En carrera nadie va una vuelta por delante del líder: con el contador a 0,
	// quien lo parece aún no ha cruzado la salida.
	if kind, ok := state.Session.Kind.Current(); !ok || kind.Tag != domain.SessionKindRace {
		return
	}
	for i := range state.Cars {
		if t := g.cars[state.Cars[i].ID]; t.seen && t.lap == 0 && t.p-leader > startHalfLap {
			t.p, t.done, t.lo, t.hi = t.p-1, t.done-1, 1, 0
		}
	}
}

// sample avanza el coche. Es false mientras contador y distancia no cuentan la
// misma vuelta y no se puede publicar un tiempo de vuelta.
func (t *track) sample(now, distance, length float64, lap uint32, official domain.Quality[float64], phase uint8) bool {
	expected := float64(lap) + distance/length
	if !t.known || now < t.at { // coche nuevo o reloj hacia atrás
		t.restart(now, distance, lap, expected)
		return false
	}
	t.seen = true
	since, moved := now-t.at, distance-t.distance
	short := moved - math.Round(moved/length)*length
	step := int64(lap) - int64(t.lap)
	if step < 0 || step > 1 || math.Abs(short) > maxSpeedMps*since+jumpSlackM {
		t.restart(now, distance, lap, expected)
		return true
	}
	// Entre el contador y la distancia, la continuidad manda un momento; antes
	// de la salida (contador a 0) manda siempre.
	p := t.done + short/length
	switch {
	case math.Abs(p-expected) < startHalfLap:
		p, t.synced = expected, now
	case lap == 0 && expected > p:
	case (lap > 0 || t.gone) && now-t.synced <= maxCrossingS:
	default:
		p, t.synced = expected, now
	}
	t.p = p
	switch {
	case step == 0 && moved < -length/2 && since <= maxCrossingS:
		return true // la distancia ya volvió a cero y el contador no
	case step == 1 && (since == 0 || distance > length/2 && since <= maxCrossingS):
		return false // el contador llegó antes: se fecha cuando cuadren
	}
	t.mark(since, p)
	switch {
	case step == 1:
		travelled := length - t.distance + distance
		crossed := since > 0 && since <= maxCrossingS && distance <= length/2 && travelled <= maxSpeedMps*since+jumpSlackM
		previous, had := t.start, t.started
		t.started, t.pending, t.crossed = crossed, false, crossed
		if crossed {
			t.start = now
			if travelled > 0 {
				t.start = now - float64(since*distance/travelled)
			}
			if had {
				t.from, t.to, t.previousStart, t.pending = t.at, now, previous, true
			}
		}
	case moved < -length/2: // el contador no la siguió
		t.started, t.pending = false, false
		if lap == 0 {
			t.line, t.gone = t.at, t.gone || phase >= domain.PhaseGreen
		}
	}
	t.at, t.distance, t.done, t.lap = now, distance, p, lap
	t.reconcile(official)
	return true
}

func (t *track) restart(now, distance float64, lap uint32, expected float64) {
	t.at, t.distance, t.done, t.lap = now, distance, expected, lap
	t.p, t.synced, t.seen, t.known, t.lo, t.hi = expected, now, true, true, 1, 0
	t.started, t.pending = false, false
}

// mark anota las horas de paso entre la muestra anterior y esta.
func (t *track) mark(since, p float64) {
	moved := p - t.done
	if since > maxCrossingS || moved < -startHalfLap || moved > startHalfLap {
		t.lo, t.hi = 1, 0 // hueco en la historia
		return
	}
	if moved <= 0 || since <= 0 {
		return
	}
	for k := int(math.Floor(t.done*marksPerLap)) + 1; k <= int(math.Floor(p*marksPerLap)); k++ {
		if k != t.hi+1 || t.lo > t.hi {
			t.lo = k
		}
		t.hi, t.lo = k, max(t.lo, k-markRing+1)
		t.marks[ringAt(k)] = t.at + float64(since*(float64(k)/marksPerLap-t.done)/moved)
	}
}

func ringAt(k int) int { return (k%markRing + markRing) % markRing }

// passed es cuándo pasó el coche por el avance p, si lo recuerda.
func (t *track) passed(p float64) (float64, bool) {
	k := int(math.Floor(p * marksPerLap))
	if t.lo > t.hi || k < t.lo || k > t.hi || p > t.done {
		return 0, false
	}
	before, at, next := t.marks[ringAt(k)], float64(k)/marksPerLap, t.done
	after := t.at
	if k < t.hi {
		after, next = t.marks[ringAt(k+1)], float64(k+1)/marksPerLap
	}
	if next <= at {
		return before, true
	}
	return before + float64((after-before)*(p-at)/(next-at)), true
}

// reconcile ajusta el inicio al tiempo oficial de la vuelta anterior cuando
// llega y cae dentro del intervalo del cruce; fuera de él, manda lo visto.
func (t *track) reconcile(official domain.Quality[float64]) {
	v, ok := positive(official)
	if !ok || v == t.official {
		return
	}
	t.official = v
	if t.pending {
		if exact := t.previousStart + v; exact >= t.from && exact <= t.to {
			t.start = exact
		}
		t.pending = false
	}
}

// bestSectors deja en BestSectorsS el menor S2 y S3 que alguien ha hecho: el de
// su mejor vuelta, si la fuente lo da, o uno visto. El S1 de la fuente ya lo es.
func (t *track) bestSectors(car *domain.Car) {
	for n := range t.seenSectors {
		i, seen := n+1, &t.seenSectors[n]
		if i < len(car.LastSectorsS) {
			if v, ok := positive(car.LastSectorsS[i]); ok && (*seen == 0 || v < *seen) {
				*seen = v
			}
		}
		if *seen == 0 || i >= len(car.BestSectorsS) {
			continue
		}
		if v, ok := positive(car.BestSectorsS[i]); !ok || *seen < v {
			car.BestSectorsS[i] = domain.Reliable(*seen)
		}
	}
}

// startLine es cuándo cruzó la salida sin sumar vuelta; 0 si no se vio.
func (g *progress) startLine(car domain.CarID) float64 {
	if t := g.cars[car]; t != nil {
		return t.line
	}
	return 0
}

// of es el avance de un coche en esta foto.
func (g *progress) of(car *domain.Car, length domain.Quality[float64]) (float64, bool) {
	if t := g.cars[car.ID]; t != nil && t.seen {
		return t.p, true
	}
	// Sin reloj de sesión no hay seguimiento: el contador y la distancia.
	total, ok1 := positive(length)
	distance, ok2 := car.LapDistanceM.Current()
	lap, ok3 := car.Laps.Current()
	if !ok1 || !ok2 || !ok3 || !(distance >= 0 && distance < total) {
		return 0, false
	}
	return float64(lap) + distance/total, true
}

// since es el tiempo desde que other pasó por donde va car, o las vueltas que
// le saca. No hay dato sin historia suya de ese punto.
func (g *progress) since(other, car domain.CarID) (domain.Gap, bool) {
	a, b := g.cars[other], g.cars[car]
	if a == nil || b == nil || !a.seen || !b.seen {
		return domain.Gap{}, false
	}
	if ahead := a.p - b.p; ahead >= 1 {
		return domain.GapLaps(uint32(ahead)), true
	}
	at, ok := a.passed(b.p)
	if !ok {
		return domain.Gap{}, false
	}
	return domain.GapTime(max(g.now-at, 0)), true
}

// trends compara el relativo de cada rival con el del paso por meta anterior del
// jugador (negativo = se acerca). La primera referencia es un paso visto, y al
// cambiar de lado (adelantamiento) se borra en el acto.
func (g *progress) trends(cars []domain.Car, player domain.CarID) {
	if g.player != player {
		g.player, g.refLap = player, 0
		for _, t := range g.cars {
			t.hasRef, t.hasTrend = false, false
		}
	}
	me := g.cars[player]
	crossed := me != nil && me.crossed
	whole := crossed && me.lap == g.refLap+1
	if crossed {
		g.refLap = me.lap
	}
	for i := range cars {
		car := &cars[i]
		t := g.cars[car.ID]
		if t == nil || car.ID == player {
			continue
		}
		gap, ok := currentFinite(car.RelativeS)
		if t.hasRef && ok && math.Signbit(gap) != math.Signbit(t.reference) {
			t.hasRef, t.hasTrend = false, false
		}
		if crossed {
			t.hasTrend = ok && t.hasRef && whole
			if t.hasTrend {
				t.trend = math.Abs(gap) - math.Abs(t.reference)
			}
			t.reference, t.hasRef = gap, ok
		}
		if t.hasTrend && !current(car.RelativeTrendSPerLap) {
			car.RelativeTrendSPerLap = domain.Estimated(t.trend)
		}
	}
}
