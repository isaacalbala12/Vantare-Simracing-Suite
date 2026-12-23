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
	lap       struct { // vuelta en curso: nivel y metro donde se empezó a medir
		lap         uint32
		level, from float64
		ok          bool
	}
	lastLevel option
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

func (t *stintTracker) derive(player *domain.Player, car *domain.Car, session *domain.Session) {
	laps, hasLaps := car.Laps.Current()
	inPits, hasInPits := car.InPits.Current()
	level := finiteOption(player.Fuel.LevelL)
	if hasLaps {
		t.stint(player, laps, hasInPits && !inPits, finiteOption(session.ElapsedS))
	}
	t.projection(player, car, laps, hasLaps, level, finiteOption(session.TrackLengthM))
	t.refuel(player, hasInPits && inPits, level)
	if hasInPits {
		t.inPits, t.hasInPits = inPits, true
	}
	if level.ok {
		t.lastLevel = level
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
// entera. En FCY cae y deja ver el ahorro.
func (t *stintTracker) projection(player *domain.Player, car *domain.Car, laps uint32, hasLaps bool, level, length option) {
	distance := finiteOption(car.LapDistanceM)
	if !hasLaps || !level.ok || !distance.ok || !length.ok || length.v <= 0 {
		t.lap.ok = false
		return
	}
	refuelled := t.lastLevel.ok && level.v > t.lastLevel.v+refuelEpsilon
	if !t.lap.ok || t.lap.lap != laps || refuelled {
		t.lap.lap, t.lap.level, t.lap.from, t.lap.ok = laps, level.v, distance.v, true
		// El contador de vueltas puede llegar antes de que la distancia vuelva a 0.
		if distance.v > float64(0.98*length.v) {
			t.lap.from -= length.v
		}
	}
	if current(player.Fuel.LapProjectionL) {
		return
	}
	used := t.lap.level - level.v
	if !(used > 0) {
		return
	}
	// El gasto se divide entre lo recorrido desde que se mide, no desde meta.
	if fraction := (distance.v - t.lap.from) / length.v; fraction >= minLapFraction && fraction <= 1 {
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
