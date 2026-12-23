package core

import "vantare/core/internal/domain"

// minLapFraction es la parte de vuelta desde la que el consumo previsto es
// estable.
const minLapFraction = 0.1

// stintTracker respalda el stint, el consumo previsto de la vuelta y los litros
// cargados en la parada (#1497) mientras el adaptador no los lea.
type stintTracker struct {
	start struct {
		laps    uint32
		elapsed option
		ok      bool
	}
	inPits    bool
	hasInPits bool
	// Medida del consumo previsto: nivel y avance donde empezó, y el mínimo
	// visto desde entonces, contra el que se delata un repostaje lento.
	lap struct {
		lap                    uint32
		level, low, from, last float64
		ok                     bool
	}
	stopLevel option // nivel al detenerse en la parada
}

type option struct {
	v  float64
	ok bool
}

func finiteOption(q domain.Quality[float64]) option {
	v, ok := q.Current()
	if !ok || !isFinite(v) {
		return option{}
	}
	return option{v, true}
}

func (t *stintTracker) reset() { *t = stintTracker{} }

func (t *stintTracker) derive(player *domain.Player, car *domain.Car, session *domain.Session, done option) {
	laps, hasLaps := car.Laps.Current()
	inPits, hasInPits := car.InPits.Current()
	level := finiteOption(player.Fuel.LevelL)
	if hasLaps {
		t.stint(player, laps, hasInPits && !inPits, finiteOption(session.ElapsedS))
	}
	if !hasLaps || !level.ok || !done.ok || inPits {
		t.lap.ok = false // en boxes o garaje no se mide
	} else {
		t.projection(player, laps, level.v, done.v)
	}
	t.refuel(player, hasInPits && inPits, level)
	if hasInPits {
		t.inPits, t.hasInPits = inPits, true
	}
}

// stint empieza al salir de boxes (o con la sesión, en la vuelta 0).
func (t *stintTracker) stint(player *domain.Player, laps uint32, onTrack bool, elapsed option) {
	leftPits := t.hasInPits && t.inPits && onTrack
	if leftPits || (!t.start.ok && laps == 0) {
		t.start.laps, t.start.elapsed, t.start.ok = laps, elapsed, true
	}
	if !t.start.ok {
		return
	}
	if !current(player.Stint.Laps) {
		player.Stint.Laps = domain.Estimated(laps - min(laps, t.start.laps))
	}
	if !current(player.Stint.ElapsedS) && elapsed.ok && t.start.elapsed.ok {
		player.Stint.ElapsedS = domain.Estimated(max(elapsed.v-t.start.elapsed.v, 0))
	}
}

// projection lleva los litros gastados en lo que va de vuelta a la vuelta
// entera. En FCY cae y deja ver el ahorro. La medida empieza de nuevo con la
// vuelta, al repostar y si el avance retrocede (vuelta de formación).
func (t *stintTracker) projection(player *domain.Player, laps uint32, level, done float64) {
	m := &t.lap
	if !m.ok || m.lap != laps || level > m.low+refuelEpsilon || done < m.last-startHalfLap {
		m.lap, m.level, m.low, m.from, m.ok = laps, level, level, done, true
	}
	m.low, m.last = min(m.low, level), done
	used := m.level - level
	// El gasto se divide entre lo recorrido desde que se mide, no desde meta.
	if fraction := done - m.from; !current(player.Fuel.LapProjectionL) && used > 0 && fraction >= minLapFraction && fraction <= 1 {
		player.Fuel.LapProjectionL = domain.Estimated(used / fraction)
	}
}

// refuel: litros cargados desde que el coche entró a boxes.
func (t *stintTracker) refuel(player *domain.Player, inPits bool, level option) {
	if !inPits {
		t.stopLevel = option{}
		return
	}
	if !level.ok {
		return
	}
	if !t.stopLevel.ok {
		t.stopLevel = level
	}
	// Solo si de verdad entra combustible: parado en el garaje no es repostar.
	if added := level.v - t.stopLevel.v; added > refuelEpsilon && !current(player.PitService.RefuelAddedL) {
		player.PitService.RefuelAddedL = domain.Estimated(added)
	}
}
