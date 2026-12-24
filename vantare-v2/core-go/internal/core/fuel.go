package core

import (
	"math"

	"vantare/core/internal/domain"
)

const (
	windowLaps    = 3    // ventana de la media móvil
	refuelEpsilon = 0.05 // subida de nivel (L) que delata un repostaje
	// minGreenShare descarta la vuelta que gasta mucho menos que la media: un
	// coche de seguridad que la fuente no señaló. Ahorrar de verdad no baja tanto.
	minGreenShare = 0.7
	// Tantas vueltas bajas seguidas y parecidas son el ritmo nuevo, no un
	// coche de seguridad.
	steadyLaps  = 4
	steadyShare = 0.1
	// veFraction baila en la REST: subidas así no son una recarga.
	energyEpsilon = 0.005
)

// fuelTracker mide el consumo de una vuelta al cerrarla y lo promedia sobre las
// últimas. Solo cuentan vueltas representativas: enteras, sin repostaje ni boxes
// (entrada y salida incluidas) y sin neutralización en ningún punto. Sin
// ninguna nueva, la media sigue siendo la última buena, como estimada.
type fuelTracker struct {
	open    openLap
	isOpen  bool
	samples [10]domain.FuelLap // de antigua a reciente
	n       int
	lastLap uint32
	hasLast bool
	// Vueltas descartadas por bajas, seguidas y parecidas entre sí.
	low   float64
	lowIn int
}

type openLap struct {
	lap           uint32
	opened, level float64
	invalid       bool // repostó, pisó boxes o hubo neutralización
}

// reset descarta también la ventana medida (sesión o coche nuevos).
func (t *fuelTracker) reset() { *t = fuelTracker{} }

// invalidate pierde la vuelta en curso; la ventana se conserva.
func (t *fuelTracker) invalidate() { t.isOpen, t.hasLast = false, false }

func (t *fuelTracker) derive(player *domain.Player, car *domain.Car, neutral bool) {
	t.observe(car, player.Fuel.LevelL, player.Fuel.CapacityL, refuelEpsilon, neutral)
	t.write(&player.Fuel)
}

// deriveEnergy es la misma ventana para la energía fraccional, con su estado.
func (t *fuelTracker) deriveEnergy(player *domain.Player, car *domain.Car, neutral bool) {
	fuel := &player.Fuel
	t.observe(car, fuel.Energy, domain.Reliable(1.0), energyEpsilon, neutral)
	if current(fuel.Energy) && !current(fuel.EnergyPerLap) {
		if average, ok := t.perLap(); ok {
			fuel.EnergyPerLap = domain.Estimated(average)
		}
	}
}

func (t *fuelTracker) observe(car *domain.Car, levelQ, capacityQ domain.Quality[float64], epsilon float64, neutral bool) {
	lap, ok1 := car.Laps.Current()
	level, ok2 := levelQ.Current()
	inPit, ok3 := car.InPits.Current()
	capacity, hasCapacity := capacityQ.Current()
	if !ok1 || !ok2 || !ok3 || level < 0 || (hasCapacity && level > capacity) {
		t.invalidate()
		return
	}
	follows := func(previous uint32) bool { return lap > previous && lap-previous == 1 }
	if !t.isOpen {
		// Primera foto a mitad de vuelta: esperar a un cruce observado.
		if t.hasLast && follows(t.lastLap) {
			t.start(lap, level, inPit || neutral)
		}
		t.lastLap, t.hasLast = lap, true
		return
	}
	t.lastLap, t.hasLast = lap, true
	if level > t.open.level+epsilon || inPit || neutral {
		t.open.invalid = true
	}
	switch {
	case lap == t.open.lap:
		t.open.level = level
	case follows(t.open.lap):
		t.close(level)
		t.start(lap, level, inPit || neutral)
	default:
		t.isOpen = false
	}
}

// close solo registra consumos positivos y finitos de vueltas representativas.
func (t *fuelTracker) close(level float64) {
	consumed := t.open.opened - level
	if t.open.invalid || !isFinite(consumed) || consumed <= 0 {
		t.lowIn = 0
		return
	}
	if average, ok := t.perLap(); ok && consumed < float64(minGreenShare*average) {
		if t.lowIn == 0 || math.Abs(consumed-t.low) > float64(steadyShare*t.low) {
			t.lowIn = 0
		}
		t.low, t.lowIn = consumed, t.lowIn+1
		if t.lowIn < steadyLaps {
			return
		}
		t.n = 0 // el ritmo de antes ya no vale
	}
	t.lowIn = 0
	if t.n == len(t.samples) {
		copy(t.samples[:], t.samples[1:])
		t.n--
	}
	t.samples[t.n] = domain.FuelLap{Lap: t.open.lap, Liters: consumed, Ok: true}
	t.n++
}

func (t *fuelTracker) start(lap uint32, level float64, invalid bool) {
	t.open, t.isOpen = openLap{lap: lap, opened: level, level: level, invalid: invalid}, true
}

func (t *fuelTracker) perLap() (float64, bool) {
	count := min(t.n, windowLaps)
	if count == 0 {
		return 0, false
	}
	sum := 0.0
	for i := t.n - 1; i >= t.n-count; i-- {
		sum += t.samples[i].Liters
	}
	average := sum / float64(count)
	return average, isFinite(average)
}

// neutralized dice si hay amarilla general o coche de seguridad.
func neutralized(state *domain.State) bool {
	if state.Session.GamePhase == domain.PhaseFullCourseYellow {
		return true
	}
	flags, _ := state.Flags.Current()
	for _, flag := range flags {
		if flag.Kind.Tag == domain.FlagKindYellow && flag.Scope.Tag == domain.FlagScopeSession {
			return true
		}
	}
	return false
}

// write completa historia, media y vueltas que quedan; lo nativo no se pisa.
func (t *fuelTracker) write(fuel *domain.Fuel) {
	fuel.History = t.samples
	if !current(fuel.PerLapL) {
		if average, ok := t.perLap(); ok {
			fuel.PerLapL = domain.Estimated(average)
		}
	}
	level, ok1 := fuel.LevelL.Current()
	perLap, ok2 := fuel.PerLapL.Current()
	if ok1 && ok2 && !current(fuel.LapsLeft) && perLap > 0 {
		if left := level / perLap; isFinite(left) {
			fuel.LapsLeft = domain.Estimated(left)
		}
	}
}
