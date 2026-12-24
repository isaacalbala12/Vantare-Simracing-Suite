package core

import (
	"math"
	"math/bits"

	"vantare/core/internal/domain"
)

// Un solo seguimiento por coche, del que salen el cronómetro de vuelta, las
// vueltas de diferencia, las diferencias de clase, la tendencia, el consumo
// previsto y los mejores S2 y S3.
//
// El avance sale de la distancia desenrollada. El contador de LMU solo dice en
// qué vuelta está, y solo se le cree lejos de meta, donde da igual que llegue
// tarde o pronto. Un coche visto por primera vez junto a meta no tiene vuelta
// (hueco) hasta que llega a esa zona.
const (
	safeFrom, safeTo = 0.15, 0.85
	maxGapS          = 10.0 // más separadas, dos muestras no fechan un cruce
	maxCrossingS     = 0.5  // más separadas, el cruce es solo aproximado
	holeS            = 3.0  // ni las horas de paso de lo que hay entre ellas
	settleS          = 3.0  // lo que puede tardar el contador en asentarse
	// Un salto mayor que lo que un coche puede recorrer es un teletransporte.
	maxSpeedMps = 130.0
	pitSpeedMps = 35.0
	slowMps     = 4.0 // por debajo da igual cuánto
	jumpSlackM  = 50.0
	marksPerLap = 100
	markRing    = 128 // potencia de 2: la última vuelta y algo más
	maxTracked  = 256
)

type progress struct {
	source  domain.Source
	session domain.SessionID
	now     float64
	photo   uint64
	phase   uint8
	cars    map[domain.CarID]*track
	// La tendencia es contra el jugador y se mide en sus pasos por meta.
	player domain.CarID
	refLap int
}

type track struct {
	photo uint64 // última foto en que vino
	// u son las vueltas por distancia desde que se le sigue, sin correcciones;
	// el avance es u + base. sure dice que base ya es de fiar.
	at, u             float64
	base              int
	known, seen, sure bool
	pits, visited     bool    // en boxes ahora; o alguna vez desde que se le sigue
	settled           float64 // desde cuándo se le cree al contador junto a meta
	// marks[k&(markRing-1)] es cuándo pasó por u = k/marksPerLap, para lo ≤ k ≤ hi.
	marks  [markRing]float64
	lo, hi int
	// legs son los tramos que las marcas no cuentan bien, del más viejo al último.
	legs [32]leg
	leg  int
	// near[k&(markRing-1)] son los tramos que tocan la marca k o sus vecinas, un
	// bit por tramo: passed solo mira esos, en el mismo orden.
	near [markRing]uint32
	pace float64 // velocidad en el último
	// Cronómetro, del paso por meta de la distancia: high es la última meta
	// cruzada, y el resto cuadra el inicio con el tiempo oficial de la vuelta
	// anterior: el cruce está en (from, to], vacío si no hay nada que cuadrar.
	high                                     int
	start, from, to, previousStart, official float64
	started, crossed                         bool
	rough                                    bool // inicio visto a través de un corte
	// line es cuándo cruzó la salida: el paso por meta que dejó el contador a 0.
	line float64
	// Tendencia contra el jugador y mejores S2 y S3 vistos (0 = ninguno).
	reference, trend float64
	seenSectors      [2]float64
	hasRef, hasTrend bool
}

// leg es un tramo de (u, in) a (u2, out): una parada (u2 = u) o un cambio de
// ritmo (un punto): al entrar o salir de boxes o al doblar o partir la velocidad. Un corte sin fotos es un hueco.
type leg struct {
	u, in, u2, out float64
	hole           bool
}

func (t *track) addLeg(l leg) {
	t.leg = (t.leg + 1) % len(t.legs)
	bit := uint32(1) << t.leg
	for from, to := t.legs[t.leg].marks(); from <= to; from++ {
		t.near[from&(markRing-1)] &^= bit
	}
	t.legs[t.leg] = l
	for from, to := l.marks(); from <= to; from++ {
		t.near[from&(markRing-1)] |= bit
	}
}

// marks son las marcas que toca, con una de margen a cada lado.
func (l leg) marks() (from, to int) {
	from = int(math.Floor(min(l.u, l.u2)*marksPerLap)) - 1
	to = int(math.Floor(max(l.u, l.u2)*marksPerLap)) + 1
	return from, min(to, from+markRing-1)
}

func (t *track) done() float64 { return t.u + float64(t.base) }

// update toma una foto. Sin reloj o longitud no hay avance, pero los sectores sí.
func (g *progress) update(source domain.Source, state *domain.State) {
	if g.cars == nil || g.session != state.Session.ID || g.source != source {
		*g = progress{source: source, session: state.Session.ID, cars: make(map[domain.CarID]*track, maxTracked)}
	}
	now, ok1 := currentFinite(state.Session.ElapsedS)
	length, ok2 := positive(state.Session.TrackLengthM)
	g.now = now
	g.photo++
	kind, ok := state.Session.Kind.Current()
	race := ok && kind.Tag == domain.SessionKindRace
	grid := true // todos parados y con el contador a 0
	for i := range state.Cars {
		car := &state.Cars[i]
		t := g.cars[car.ID]
		if t == nil {
			t = &track{lo: 1}
			g.cars[car.ID] = t
		}
		t.photo, t.seen, t.crossed = g.photo, false, false
		t.bestSectors(car)
		lap, ok3 := car.Laps.Current()
		distance, ok4 := currentFinite(car.LapDistanceM)
		if !ok1 || !ok2 || !ok3 || !ok4 || distance < 0 || distance > length {
			continue // sin muestra: la siguiente decide por la separación
		}
		at := distance / length
		t.sample(now, at, length, car, race)
		grid = grid && lap == 0 && parked(car)
		if t.started && car.LapElapsedS.Level == domain.QualityUnavailable {
			car.LapElapsedS = domain.Estimated(max(now-t.start, 0))
		}
	}
	if len(g.cars) > maxTracked {
		for id, t := range g.cars {
			if t.photo != g.photo {
				delete(g.cars, id)
			}
		}
	}
	// La salida se fija para todos a la vez: al pasar a verde o, sin fase, si la
	// primera foto es una parrilla parada (rodando podría ser el final de la
	// primera vuelta). Quien está en la segunda mitad aún no ha cruzado.
	before := g.phase
	if phase := state.Session.GamePhase; phase != 0 { // una foto caducada no la trae
		g.phase = phase
	}
	green := before > 0 && before < domain.PhaseGreen && g.phase >= domain.PhaseGreen
	if !race || !green && !(g.photo == 1 && g.phase == 0 && grid) {
		return
	}
	for i := range state.Cars {
		car := &state.Cars[i]
		if t := g.cars[car.ID]; t.seen && car.Laps.Value == 0 {
			t.base, t.sure = -int(math.Round(t.u)), true
		}
	}
}

// parked dice que el coche está quieto: su contador no está en tránsito.
func parked(car *domain.Car) bool {
	v, ok := car.VelocityMps.Current()
	return ok && math.Hypot(v[0], v[1]) < 1
}

// sample avanza el coche con su distancia; at es la fracción de vuelta.
func (t *track) sample(now, at, length float64, car *domain.Car, race bool) {
	lap, still := car.Laps.Value, parked(car)
	since := now - t.at
	moved := at - (t.u - math.Floor(t.u))
	moved -= math.Round(moved)
	metres := math.Abs(moved) * length
	// De la pista a parado en boxes sin rodar por su calle: es el garaje.
	pits, _ := car.InPits.Current()
	garage := pits && still && !t.pits && since <= holeS
	speed := maxSpeedMps
	if pits && t.pits {
		speed = pitSpeedMps
	}
	turned := pits != t.pits
	t.pits, t.seen, t.visited = pits, true, t.visited || pits
	if jumped := since < 0 || garage || metres > speed*since+jumpSlackM || metres > jumpSlackM && maxSpeedMps*since > length/2; !t.known || jumped {
		if t.known { // el contador puede estar aún en tránsito
			t.settled = now + settleS
		}
		t.at, t.u, t.base, t.high, t.lo, t.hi, t.legs = now, at, int(lap), 0, 1, 0, [len(t.legs)]leg{}
		// Los 32 vacíos cuentan como tramos en 0.
		t.near = [markRing]uint32{0: math.MaxUint32, 1: math.MaxUint32, markRing - 1: math.MaxUint32}
		t.known, t.sure, t.started, t.to, t.visited = true, false, false, -1, pits
	} else {
		if since > 0 || moved == 0 { // sin reloj nuevo no se puede fechar
			if last := &t.legs[t.leg]; since > 0 && metres < stoppedMps*since {
				if last.out == t.at && last.u == last.u2 && last.in < last.out {
					last.out = now // sigue parado
				} else {
					t.addLeg(leg{t.u, t.at, t.u, now, false})
				}
			} else if since > holeS || pits && since > maxCrossingS {
				t.addLeg(leg{t.u, t.at, t.u + moved, now, true})
			} else if since > 0 {
				if v := max(metres/since, slowMps); v > 2*t.pace || v < t.pace/2 {
					t.addLeg(leg{t.u, t.at, t.u, t.at, false})
					t.pace = v
				}
			}
			t.advance(now, since, t.u+moved)
			if turned {
				t.addLeg(leg{t.u, now, t.u, now, false})
			}
		}
		t.reconcile(car.LastLapS)
	}
	if !still {
		t.settled = now + settleS
	}
	// Quieto un rato, el contador vale también pasada la meta; antes de ella
	// puede ser la salida o haber reculado.
	if (at < safeFrom || at > safeTo) && (now < t.settled || at >= 0.5 && (lap == 0 || t.sure)) {
		return
	}
	// En carrera, a 0 y en la segunda mitad puede ser la primera vuelta o ir aún
	// detrás de la salida: el contador no lo dice.
	if race && lap == 0 && at >= 0.5 && (!t.sure || t.done() < 0) {
		return
	}
	if off := int(math.Round(float64(lap) + at - t.done())); off != 0 || !t.sure {
		t.started = t.started && !(t.sure && off != 0) // se habían perdido vueltas
		t.base, t.sure = t.base+off, true
	}
	if lap == 0 && t.started {
		t.line = t.start
	}
}

// advance anota las horas de paso y, al cruzar meta, fecha la vuelta.
func (t *track) advance(now, since, u float64) {
	if since > 0 {
		if t.lo > t.hi {
			t.lo = int(math.Floor(t.u*marksPerLap)) + 1
			t.hi = t.lo - 1
		}
		// Desde la última: ir marcha atrás no toca lo ya pasado.
		for k := t.hi + 1; k <= int(math.Floor(u*marksPerLap)); k++ {
			t.marks[k&(markRing-1)] = t.at + float64(since*(float64(k)/marksPerLap-t.u)/(u-t.u))
			t.hi = k
		}
		t.lo = max(t.lo, t.hi-markRing+1)
	}
	if line := int(math.Floor(u)); line > t.high {
		t.previousStart, t.from, t.to = t.start, t.at, now
		if !t.started || t.rough {
			t.to = -1 // sin un buen inicio anterior no hay con qué cuadrar
		}
		t.rough = since > maxCrossingS
		t.high, t.started, t.crossed = line, since <= maxGapS, since <= maxGapS
		t.start = t.at + float64(since*(float64(line)-t.u)/(u-t.u))
	}
	t.at, t.u = now, u
}

// passed es cuándo pasó el coche por u, si lo recuerda; hole, que no se sabrá:
// fue durante un corte o antes de seguirlo.
func (t *track) passed(u float64) (when float64, ok, hole bool) {
	k := int(math.Floor(u * marksPerLap))
	at := float64(k) / marksPerLap
	if t.lo > t.hi || k < t.lo {
		return 0, false, t.visited // paró en boxes después: tampoco se puede estimar
	}
	if k > t.hi || k == t.hi && u > max(t.u, at) {
		return 0, false, false
	}
	before, after, next := t.marks[k&(markRing-1)], t.at, t.u
	if k < t.hi {
		after, next = t.marks[(k+1)&(markRing-1)], float64(k+1)/marksPerLap
	}
	for near := t.near[k&(markRing-1)]; near != 0; near &= near - 1 {
		l := &t.legs[bits.TrailingZeros32(near)]
		if l.hole && u > l.u && u < l.u2 {
			return 0, false, true
		}
		if u <= l.u && l.u <= next && l.in >= before && l.in <= after {
			next, after = l.u, l.in
		} else if u > l.u && l.u2 >= at && l.out >= before && l.out <= after {
			at, before = l.u2, l.out
		}
	}
	if next <= at {
		return before, true, false
	}
	return before + float64((after-before)*(u-at)/(next-at)), true, false
}

// reconcile ajusta el inicio al tiempo oficial de la vuelta anterior cuando
// llega y cae dentro del intervalo del cruce; fuera de él, manda lo visto.
func (t *track) reconcile(official domain.Quality[float64]) {
	v, ok := positive(official)
	if !ok || v == t.official {
		return
	}
	t.official = v
	if exact := t.previousStart + v; exact >= t.from && exact <= t.to {
		t.start, t.rough = exact, false
	}
	t.to = -1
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

// of es el avance de un coche en esta foto, si es de fiar (sure), y las vueltas
// que ha recorrido por distancia, sin mirar el contador. Sin reloj no hay
// seguimiento: los dos son el contador y la distancia de la foto.
func (g *progress) of(car *domain.Car, trackLength domain.Quality[float64]) (done, driven float64, ok, sure bool) {
	if t := g.cars[car.ID]; t != nil && t.seen {
		return t.done(), t.u, true, t.sure
	}
	length, ok1 := positive(trackLength)
	distance, ok2 := car.LapDistanceM.Current()
	lap, ok3 := car.Laps.Current()
	ok = ok1 && ok2 && ok3 && distance >= 0 && distance < length
	done = float64(lap) + distance/length
	return done, done, ok, ok
}

// since es el tiempo desde que other pasó por donde va car, o las vueltas que
// le saca. No hay dato sin historia suya de ese punto; hole, si se perdió en un
// corte.
func (g *progress) since(other, car domain.CarID) (gap domain.Gap, ok, hole bool) {
	a, b := g.cars[other], g.cars[car]
	if a == nil || b == nil || !a.seen || !b.seen || !a.sure || !b.sure {
		return gap, false, false
	}
	if ahead := a.done() - b.done(); ahead >= 1 {
		return domain.GapLaps(uint32(ahead)), true, false
	}
	at, ok, hole := a.passed(b.done() - float64(a.base))
	if !ok {
		return gap, false, hole
	}
	return domain.GapTime(max(g.now-at, 0)), true, false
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
	whole := crossed && me.high == g.refLap+1
	if crossed {
		g.refLap = me.high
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
