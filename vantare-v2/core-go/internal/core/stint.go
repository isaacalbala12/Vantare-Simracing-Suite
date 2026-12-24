package core

import (
	"math"

	"vantare/core/internal/domain"
)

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
		line    float64 // paso por la salida desde el que cuenta
	}
	waiting   bool // vio la carrera antes del verde
	visit     pitVisit
	inPits    bool
	hasInPits bool
	// Medida del consumo previsto: nivel y avance donde empezó, y el mínimo
	// visto desde entonces, contra el que se delata un repostaje lento.
	lap struct {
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

func (t *stintTracker) derive(player *domain.Player, car *domain.Car, session *domain.Session, done option, line float64) {
	laps, hasLaps := car.Laps.Current()
	inPits, hasInPits := car.InPits.Current()
	level := finiteOption(player.Fuel.LevelL)
	if hasLaps {
		t.stint(player, session, laps, inPits, hasInPits, line)
	}
	if !hasLaps || !level.ok || !done.ok || inPits {
		t.lap.ok = false // en boxes o garaje no se mide
	} else {
		t.projection(player, level.v, done.v)
	}
	t.refuel(player, hasInPits && inPits, level)
	if hasInPits {
		t.inPits, t.hasInPits = inPits, true
	}
}

// pitVisit es lo visto desde que el coche entró a boxes.
type pitVisit struct {
	on, entered, watched, stopped, changed bool
	fuel, energy                           option // los mínimos
	tyres                                  [4]option
}

const (
	stoppedMps  = 0.5
	newTyreStep = 0.02 // una calle de boxes no gasta tanto
)

func (v *pitVisit) observe(player *domain.Player) {
	if speed, ok := player.Telemetry.SpeedMps.Current(); ok {
		v.watched, v.stopped = true, v.stopped || speed < stoppedMps
	}
	if player.PitStopStopped == domain.Reliable(true) {
		v.watched, v.stopped = true, true
	}
	rose := func(low *option, q domain.Quality[float64], by float64) {
		if now := finiteOption(q); now.ok {
			v.changed = v.changed || low.ok && now.v > low.v+by
			if !low.ok || now.v < low.v {
				*low = now
			}
		}
	}
	rose(&v.fuel, player.Fuel.LevelL, refuelEpsilon)
	rose(&v.energy, player.Fuel.Energy, energyEpsilon)
	for i := range v.tyres {
		if now := finiteOption(player.Damage.TyreWear[i]); now.ok {
			if !v.tyres[i].ok {
				v.tyres[i] = now
			}
			v.changed = v.changed || math.Abs(now.v-v.tyres[i].v) > newTyreStep
		}
	}
}

// restarts dice si la visita abre stint: hubo parada o cambió algo. Sin haberlo
// visto entrar o sin saber si paró, sí, como siempre.
func (v *pitVisit) restarts() bool { return !v.entered || !v.watched || v.stopped || v.changed }

// stint empieza al salir de una parada en boxes o con la sesión, en la vuelta 0.
// En carrera, en verde; sin fase, al cruzar la salida.
func (t *stintTracker) stint(player *domain.Player, session *domain.Session, laps uint32, inPits, hasInPits bool, line float64) {
	elapsed := finiteOption(session.ElapsedS)
	left := false
	switch {
	case hasInPits && inPits:
		if !t.visit.on {
			t.visit = pitVisit{on: true, entered: t.hasInPits && !t.inPits}
		}
		t.visit.observe(player)
	case hasInPits && t.visit.on:
		t.visit.observe(player)
		left, t.visit.on = t.visit.restarts() || !t.start.ok, false
	}
	kind, ok := session.Kind.Current()
	race := ok && kind.Tag == domain.SessionKindRace
	switch {
	// Con vueltas dadas, una fase anterior al verde es una bandera roja: sigue.
	case race && laps == 0 && session.GamePhase != 0 && session.GamePhase < domain.PhaseGreen:
		t.start.ok, t.waiting = false, true // parrilla y formación no son stint
		return
	case race && session.GamePhase == 0 && line != t.start.line:
		t.start.laps, t.start.elapsed, t.start.ok, t.start.line = laps, option{line, true}, true, line
	case !left && !t.start.ok && laps == 0 && race && !t.waiting:
		// Abierto con la carrera ya en marcha: cuántas vueltas, sí; cuánto
		// tiempo, no se sabe.
		t.start.laps, t.start.elapsed, t.start.ok = 0, option{}, true
	case left || !t.start.ok && laps == 0:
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
// vuelta (al cruzar meta la distancia, no el contador), al repostar y si el
// coche salta hacia atrás.
func (t *stintTracker) projection(player *domain.Player, level, done float64) {
	m := &t.lap
	if !m.ok || math.Floor(done) != math.Floor(m.last) && done > m.last || level > m.low+refuelEpsilon || done < m.last-0.5 {
		m.level, m.low, m.from, m.ok = level, level, done, true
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
