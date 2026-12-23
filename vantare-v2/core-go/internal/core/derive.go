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

func (d *deriver) run(state *domain.State) {
	relative(state)
	d.classPositions(state.Cars, state.Session.MissingPosition)
	d.gaps(state.Cars)
	d.classGaps(state.Cars)
	lapsRemaining(&state.Session, state.Cars)
}

func (d *deriver) sort() []ranked {
	slices.SortFunc(d.order, func(a, b ranked) int {
		return cmp.Or(cmp.Compare(a.class, b.class), cmp.Compare(a.rank, b.rank), cmp.Compare(a.index, b.index))
	})
	return d.order
}

// relative es el respaldo del tráfico respecto al jugador, sin memoria: el
// camino corto con signo entre dos posiciones de la vuelta, en una sola escala.
func relative(state *domain.State) {
	player := state.PlayerCar()
	if player == nil {
		for i := range state.Cars {
			state.Cars[i].RelativeS = domain.Quality[float64]{}
			state.Cars[i].RelativeLaps = domain.Quality[int32]{}
		}
		return
	}
	// Copias: el jugador es uno de los coches que se escriben abajo.
	laps, distance := player.Laps, player.LapDistanceM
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
		car.RelativeLaps = relativeLaps(laps, distance, car, state.Session.TrackLengthM)
		// Se conserva la señal actual del adaptador con su calidad; la
		// aproximación solo respalda su ausencia.
		if _, ok := car.RelativeS.Current(); ok {
			continue
		}
		car.RelativeS = domain.Quality[float64]{}
		if car.InPits == domain.Reliable(true) {
			continue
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
				continue
			}
			metres := to - from
			metres -= float64(math.Round(metres/length) * length)
			seconds = float64(metres / length * period)
		}
		if isFinite(seconds) {
			car.RelativeS = domain.Estimated(seconds)
		}
	}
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

func relativeLaps(playerLaps domain.Quality[uint32], playerDistance domain.Quality[float64], car *domain.Car, trackLength domain.Quality[float64]) domain.Quality[int32] {
	var none domain.Quality[int32]
	length, ok := trackLength.Current()
	if !ok || !isFinite(length) || length <= 0 {
		return none
	}
	mine, ok1 := playerDistance.Current()
	theirs, ok2 := car.LapDistanceM.Current()
	if !ok1 || !ok2 || !(mine >= 0 && mine < length) || !(theirs >= 0 && theirs < length) {
		return none
	}
	theirLaps, ok1 := car.Laps.Current()
	myLaps, ok2 := playerLaps.Current()
	if !ok1 || !ok2 {
		return none
	}
	// Al más cercano, no truncado: el coche con una vuelta menos que va justo
	// delante está a -0,99 vueltas y es -1.
	progress := math.Round(float64(theirLaps) - float64(myLaps) + (theirs-mine)/length)
	if !(progress >= math.MinInt32 && progress <= math.MaxInt32) {
		return none
	}
	return domain.Estimated(int32(progress))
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

// classGaps es la misma resta con la clase como vecindad, sobre los gaps
// generales. El líder de la clase queda a 0 s.
func (d *deriver) classGaps(cars []domain.Car) {
	d.order = d.order[:0]
	for i := range cars {
		if cars[i].Class == nil {
			continue
		}
		if rank, ok := cars[i].ClassPosition.Current(); ok {
			d.order = append(d.order, ranked{uint32(cars[i].Class.ID), rank, i})
		}
	}
	var previous struct {
		class, rank     uint32
		overall, leader seconds
		ok              bool
	}
	var baselineClass uint32
	var baseline seconds // gap general del líder de la clase en curso
	for _, entry := range d.sort() {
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

// lapsRemaining = vueltas totales − completadas por el líder.
func lapsRemaining(session *domain.Session, cars []domain.Car) {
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
				session.LapsRemaining = domain.Estimated(total - min(total, laps))
			}
			return
		}
	}
}
