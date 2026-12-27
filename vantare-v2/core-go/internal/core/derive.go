package core

import (
	"cmp"
	"math"
	"slices"

	"vantare/core/internal/domain"
)

// deriver calcula lo que necesita la clasificación: relativo, posición de
// clase, gaps y vueltas restantes. Un dato nativo actual siempre gana; uno
// obsoleto o ausente se sustituye por el derivado, marcado Estimated. Guarda
// solo su espacio de trabajo.
type deriver struct {
	order      []ranked
	incomplete []domain.ClassID
}

type ranked struct {
	class, rank uint32
	index       int
}

func (d *deriver) run(state *domain.State, track *progress) {
	relative(state, track)
	d.classPositions(state.Cars, state.Session.MissingPosition)
	d.gaps(state.Cars)
	if kind, ok := state.Session.Kind.Current(); ok && kind.Tag == domain.SessionKindRace {
		d.passedGaps(state.Cars, track)
		d.raceGaps(state, track)
	} else {
		d.classGaps(state.Cars)
	}
	player := state.PlayerCar()
	var mine option
	if player != nil {
		if done, _, ok, sure := track.of(player, state.Session.TrackLengthM); ok && sure {
			mine = option{max(math.Floor(done), 0), true}
		} else if laps, ok := player.Laps.Current(); ok {
			mine = option{float64(laps), true}
		}
	}
	lapsRemaining(&state.Session, state.Cars, player, mine)
}

func (d *deriver) sort() []ranked {
	slices.SortFunc(d.order, func(a, b ranked) int {
		return cmp.Or(cmp.Compare(a.class, b.class), cmp.Compare(a.rank, b.rank), cmp.Compare(a.index, b.index))
	})
	return d.order
}

// relative es el respaldo del tráfico respecto al jugador: el
// camino corto con signo entre dos posiciones de la vuelta, en una sola escala.
func relative(state *domain.State, track *progress) {
	player := state.PlayerCar()
	if player == nil {
		for i := range state.Cars {
			state.Cars[i].RelativeS = domain.Quality[float64]{}
			state.Cars[i].RelativeLaps = domain.Quality[int32]{}
		}
		return
	}
	// Copias: el jugador es uno de los coches que se escriben abajo.
	distance := player.LapDistanceM
	me, _, _, hasMe := track.of(player, state.Session.TrackLengthM)
	mine := lapPlace{}
	mine.time, mine.hasTime = currentFinite(player.TrackTimeS)
	mine.estimate, mine.hasEstimate = positive(player.EstimatedLapS)
	// Referencia del respaldo por fracción de vuelta.
	period, hasPeriod := mine.estimate, mine.hasEstimate
	for _, q := range [...]domain.Quality[float64]{player.BestLapS, player.LastLapS} {
		if !hasPeriod {
			period, hasPeriod = positive(q)
		}
	}
	length, hasLength := positive(state.Session.TrackLengthM)
	from, hasFrom := currentFinite(distance)
	hasFrom = hasFrom && hasLength && from >= 0 && from <= length
	for i := range state.Cars {
		car := &state.Cars[i]
		// Las vueltas salen del mismo reparto que los segundos.
		car.RelativeLaps = domain.Quality[int32]{}
		// Se conserva la señal actual del adaptador con su calidad; la
		// aproximación solo respalda su ausencia.
		if _, ok := car.RelativeS.Current(); !ok {
			car.RelativeS = relativeSeconds(car, mine, from, hasFrom, period, hasPeriod, length)
		}
		if them, _, _, ok := track.of(car, state.Session.TrackLengthM); ok && hasMe {
			laps := them - me
			if seconds, ok := car.RelativeS.Current(); ok && mine.hasEstimate {
				laps -= seconds / mine.estimate
			}
			// Al más cercano: el coche con una vuelta menos que va justo delante
			// está a -0,99 vueltas y es -1.
			if laps = math.Round(laps); laps >= math.MinInt32 && laps <= math.MaxInt32 {
				car.RelativeLaps = domain.Estimated(int32(laps))
			}
		}
	}
}

// relativeSeconds es el camino corto hasta el rival; hueco si está en boxes.
func relativeSeconds(car *domain.Car, mine lapPlace, from float64, hasFrom bool, period float64, hasPeriod bool, length float64) domain.Quality[float64] {
	var none domain.Quality[float64]
	if car.InPits == domain.Reliable(true) {
		return none
	}
	theirs, ok1 := currentFinite(car.TrackTimeS)
	estimate, ok2 := positive(car.EstimatedLapS)
	var seconds float64
	if mine.hasTime && mine.hasEstimate && ok1 && ok2 {
		// El tiempo del rival pasa a la escala del jugador antes de restar.
		difference := float64(theirs*(mine.estimate/estimate)) - mine.time
		seconds = difference - float64(math.Round(difference/mine.estimate)*mine.estimate)
	} else {
		to, ok := currentFinite(car.LapDistanceM)
		if !ok || !hasFrom || !hasPeriod || to < 0 || to > length {
			return none
		}
		metres := to - from
		metres -= float64(math.Round(metres/length) * length)
		seconds = float64(metres / length * period)
	}
	if !isFinite(seconds) {
		return none
	}
	return domain.Estimated(seconds)
}

// lapPlace es dónde está el jugador en la vuelta, en su propia escala.
type lapPlace struct {
	time, estimate       float64
	hasTime, hasEstimate bool
}

func currentFinite(q domain.Quality[float64]) (float64, bool) {
	v, ok := q.Current()
	return v, ok && isFinite(v)
}

// classPositions: orden por posición global entre los coches de la clase. Si a
// alguno le falta la posición, esa clase no se deriva. Si el adaptador descartó
// una fila, detrás de su hueco no se sabe la clase: hueco.
func (d *deriver) classPositions(cars []domain.Car, missing uint32) {
	d.incomplete, d.order = d.incomplete[:0], d.order[:0]
	for i := range cars {
		car := &cars[i]
		if car.Class == nil {
			continue
		}
		if position, ok := car.Position.Current(); ok {
			d.order = append(d.order, ranked{uint32(car.Class.ID), position, i})
		} else {
			d.incomplete = append(d.incomplete, car.Class.ID)
		}
	}
	class, rank := domain.ClassID(0), uint32(0)
	for n, entry := range d.sort() {
		if id := domain.ClassID(entry.class); n == 0 || class != id {
			class, rank = id, 0
		}
		rank++
		car := &cars[entry.index]
		if _, ok := car.ClassPosition.Current(); !ok && !slices.Contains(d.incomplete, class) && (missing == 0 || entry.rank < missing) {
			car.ClassPosition = domain.Estimated(rank)
		}
	}
}

// seconds es un gap de tiempo actual; con vueltas de por medio no hay resta.
type seconds struct {
	s  float64
	ok bool
}

func secondsOf(q domain.Quality[domain.Gap]) seconds {
	if gap, ok := q.Current(); ok && gap.Kind == domain.GapKindTime {
		return seconds{gap.Seconds, true}
	}
	return seconds{}
}

func current[T any](q domain.Quality[T]) bool {
	_, ok := q.Current()
	return ok
}

func estimatedGap(s float64) domain.Quality[domain.Gap] { return domain.Estimated(domain.GapTime(s)) }

// gaps solo relaciona posiciones consecutivas:
// gap_ahead(n) = gap_leader(n) - gap_leader(n-1) y al revés.
func (d *deriver) gaps(cars []domain.Car) {
	d.order = d.order[:0]
	for i := range cars {
		if position, ok := cars[i].Position.Current(); ok {
			d.order = append(d.order, ranked{0, position, i})
		}
	}
	var previousPosition uint32
	var previous seconds // gap al líder del coche anterior
	for _, entry := range d.sort() {
		position := entry.rank
		car := &cars[entry.index]
		if car.Position == domain.Reliable(uint32(1)) && !current(car.GapLeader) {
			// El líder está a cero de sí mismo por definición.
			car.GapLeader = domain.Reliable(domain.GapTime(0))
		}
		leader := secondsOf(car.GapLeader)
		if position == 1 {
			leader = seconds{0, true}
		}
		// Sin guarda de desbordamiento: el orden es creciente, así que tras
		// MaxUint32 solo queda MaxUint32 y la suma (0) no lo iguala.
		if previous.ok && previousPosition+1 == position {
			// Solo sin ningún gap actual: uno en vueltas no se sustituye.
			if ahead := secondsOf(car.GapAhead); !leader.ok && ahead.ok && !current(car.GapLeader) {
				leader = seconds{previous.s + ahead.s, true}
				car.GapLeader = estimatedGap(leader.s)
			}
			if leader.ok && !current(car.GapAhead) && leader.s >= previous.s {
				car.GapAhead = estimatedGap(leader.s - previous.s)
			}
		}
		previousPosition, previous = position, leader
	}
}

// passedGaps pone, en carrera, el tiempo desde que el líder y el de delante
// pasaron por aquí donde LMU no da diferencia. Usa el orden que dejó gaps.
func (d *deriver) passedGaps(cars []domain.Car, track *progress) {
	order := d.order
	for n := 1; n < len(order); n++ {
		car := &cars[order[n].index]
		if order[0].rank == 1 {
			fillPassed(&car.GapLeader, track, &cars[order[0].index], car)
		}
		if order[n-1].rank+1 == order[n].rank {
			fillPassed(&car.GapAhead, track, &cars[order[n-1].index], car)
		}
	}
}

func fillPassed(dst *domain.Quality[domain.Gap], track *progress, other, car *domain.Car) {
	if current(*dst) {
		return
	}
	if gap, ok, _ := track.since(other.ID, car.ID); ok {
		*dst = domain.Estimated(gap)
	}
}

// classGaps es la misma resta con la clase como vecindad, sobre los gaps
// generales. El líder de la clase queda a 0 s.
func (d *deriver) classGaps(cars []domain.Car) {
	d.byClass(cars)
	var previous struct {
		class, rank     uint32
		overall, leader seconds
		ok              bool
	}
	var baselineClass uint32
	var baseline seconds // gap general del líder de la clase en curso
	for _, entry := range d.order {
		car := &cars[entry.index]
		overall := secondsOf(car.GapLeader)
		if entry.rank == 1 {
			if !current(car.GapClassLeader) {
				car.GapClassLeader = estimatedGap(0)
			}
			baselineClass, baseline = entry.class, overall
			previous.class, previous.rank = entry.class, entry.rank
			previous.overall, previous.leader, previous.ok = overall, seconds{0, true}, true
			continue
		}
		leader := secondsOf(car.GapClassLeader)
		if previous.ok && previous.leader.ok && previous.class == entry.class &&
			previous.rank+1 == entry.rank {
			classLeader := seconds{}
			if baselineClass == entry.class {
				classLeader = baseline
			}
			if !leader.ok && !current(car.GapClassLeader) {
				ahead := secondsOf(car.GapClassAhead)
				switch {
				case overall.ok && classLeader.ok && overall.s >= classLeader.s:
					leader = seconds{overall.s - classLeader.s, true}
				case ahead.ok:
					leader = seconds{previous.leader.s + ahead.s, true}
				}
				if leader.ok {
					car.GapClassLeader = estimatedGap(leader.s)
				}
			}
			if !current(car.GapClassAhead) {
				switch {
				case overall.ok && previous.overall.ok && overall.s >= previous.overall.s:
					car.GapClassAhead = estimatedGap(overall.s - previous.overall.s)
				case leader.ok && leader.s >= previous.leader.s:
					car.GapClassAhead = estimatedGap(leader.s - previous.leader.s)
				}
			}
		}
		previous.class, previous.rank = entry.class, entry.rank
		previous.overall, previous.leader, previous.ok = overall, leader, true
	}
}

// byClass ordena los coches por clase y puesto en la clase.
func (d *deriver) byClass(cars []domain.Car) {
	d.order = d.order[:0]
	for i := range cars {
		if cars[i].Class == nil {
			continue
		}
		if rank, ok := cars[i].ClassPosition.Current(); ok {
			d.order = append(d.order, ranked{uint32(cars[i].Class.ID), rank, i})
		}
	}
	d.sort()
}

// raceGaps es, en carrera, el tiempo desde que el líder de la clase, y el de
// delante, pasaron por donde va cada coche; con una vuelta o más, vueltas. Manda
// lo que dé LMU: el gap al líder si es el general y el intervalo si el de delante
// en la clase lo es también en la general.
func (d *deriver) raceGaps(state *domain.State, track *progress) {
	d.byClass(state.Cars)
	var leader, ahead *domain.Car
	var last ranked
	for _, entry := range d.order {
		car := &state.Cars[entry.index]
		switch {
		case entry.rank == 1:
			if !current(car.GapClassLeader) {
				car.GapClassLeader = estimatedGap(0)
			}
			leader = car
		case leader == nil || last.class != entry.class || last.rank+1 != entry.rank:
			leader = nil // falta un coche de la clase
		default:
			overall := leader.Position == domain.Reliable(uint32(1))
			var toLeader, toAhead domain.Quality[domain.Gap]
			if overall {
				toLeader = car.GapLeader
			}
			a, ok1 := car.Position.Current()
			if b, ok2 := ahead.Position.Current(); ok1 && ok2 && b+1 == a {
				toAhead = car.GapAhead
			}
			classGap(&car.GapClassLeader, state, track, car, leader, leader, toLeader, overall)
			classGap(&car.GapClassAhead, state, track, car, ahead, leader, toAhead, overall)
		}
		ahead, last = car, entry
	}
}

// classGap rellena la diferencia de car con other: la de LMU, el tiempo desde
// que other pasó por aquí y, sin esa historia, la resta de siempre si el líder
// de la clase es el general y la posición si no.
func classGap(dst *domain.Quality[domain.Gap], state *domain.State, track *progress,
	car, other, leader *domain.Car, native domain.Quality[domain.Gap], overall bool) {
	if current(*dst) {
		return
	}
	if current(native) {
		*dst = native
		return
	}
	switch gap, ok, hole := track.since(other.ID, car.ID); {
	case hole: // pasó durante un corte: no se sabe
	case ok:
		*dst = domain.Estimated(gap)
	default:
		mine, theirs := secondsOf(car.GapLeader), secondsOf(other.GapLeader)
		if other == leader {
			theirs = seconds{0, true}
		}
		if overall && mine.ok && theirs.ok && mine.s >= theirs.s {
			*dst = estimatedGap(mine.s - theirs.s)
			return
		}
		*dst = byPosition(state.Session.TrackLengthM, track, car, other)
	}
}

// byPosition es la diferencia sin historia: el tiempo que separa las dos
// posiciones al ritmo de quien va delante (mTimeIntoLap) y, sin él, la
// diferencia de avance por la vuelta estimada de quien persigue.
func byPosition(length domain.Quality[float64], track *progress, car, other *domain.Car) domain.Quality[domain.Gap] {
	mine, _, _, ok1 := track.of(car, length)
	theirs, _, _, ok2 := track.of(other, length)
	ahead := theirs - mine
	if !ok1 || !ok2 || ahead < 0 {
		return domain.Quality[domain.Gap]{}
	}
	if ahead >= 1 {
		return domain.Estimated(domain.GapLaps(uint32(ahead)))
	}
	own, hasOwn := positive(car.EstimatedLapS)
	their, hasTheir := positive(other.EstimatedLapS)
	a, hasA := currentFinite(car.TrackTimeS)
	b, hasB := currentFinite(other.TrackTimeS)
	if hasOwn && hasTheir && hasA && hasB {
		s := b - float64(a*(their/own))
		s += float64(math.Round(ahead-s/their) * their)
		return estimatedGap(max(s, 0))
	}
	if hasOwn {
		return estimatedGap(float64(ahead * own))
	}
	return domain.Quality[domain.Gap]{}
}

// lapsRemaining cuenta por vueltas las que le quedan al piloto con la que está
// dando: las suyas hasta el total o, si va doblado, hasta cruzar tras el líder. mine
// son las que ha completado según la distancia, que no se adelanta ni se retrasa en
// meta como el contador. Sin piloto, las del líder.
func lapsRemaining(session *domain.Session, cars []domain.Car, player *domain.Car, mine option) {
	if current(session.LapsRemaining) {
		return
	}
	total, ok := session.LapsTotal.Current()
	if !ok {
		return
	}
	for i := range cars {
		if position, ok := cars[i].Position.Current(); ok && position == 1 {
			if laps, ok := cars[i].Laps.Current(); ok {
				left := total - min(total, laps)
				if player != nil && mine.ok {
					own := total - min(total, uint32(mine.v))
					switch {
					case player.Done:
						left = 0
					case left == 0:
						left = min(own, 1)
					default:
						left = min(own, left+1)
					}
				}
				session.LapsRemaining = domain.Estimated(left)
			}
			return
		}
	}
}
