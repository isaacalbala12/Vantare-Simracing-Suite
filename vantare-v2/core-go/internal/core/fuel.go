package core

import "vantare/core/internal/domain"

const (
	windowLaps    = 3    // ventana de la media móvil
	refuelEpsilon = 0.05 // subida de nivel (L) que delata un repostaje
)

// fuelTracker mide el consumo de una vuelta al cerrarla y lo promedia sobre las
// últimas. Una vuelta con repostaje o boxes no se mide.
type fuelTracker struct {
	open    openLap
	isOpen  bool
	samples [10]domain.FuelLap // de antigua a reciente
	n       int
	lastLap uint32
	hasLast bool
}

type openLap struct {
	lap           uint32
	opened, level float64
	invalid       bool // repostó o pisó boxes
}

// reset descarta también la ventana medida (sesión o coche nuevos).
func (t *fuelTracker) reset() { *t = fuelTracker{} }

// invalidate pierde la vuelta en curso; la ventana se conserva.
func (t *fuelTracker) invalidate() { t.isOpen, t.hasLast = false, false }

func (t *fuelTracker) derive(player *domain.Player, car *domain.Car) {
	t.observe(car, player.Fuel.LevelL, player.Fuel.CapacityL, refuelEpsilon)
	t.write(&player.Fuel)
}

// deriveEnergy es la misma ventana para la energía fraccional, con su estado.
func (t *fuelTracker) deriveEnergy(player *domain.Player, car *domain.Car) {
	fuel := &player.Fuel
	t.observe(car, fuel.Energy, domain.Reliable(1.0), 0.000001)
	if current(fuel.Energy) && !current(fuel.EnergyPerLap) {
		if average, ok := t.perLap(); ok {
			fuel.EnergyPerLap = domain.Estimated(average)
		}
	}
}

func (t *fuelTracker) observe(car *domain.Car, levelQ, capacityQ domain.Quality[float64], epsilon float64) {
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
			t.start(lap, level, inPit)
		}
		t.lastLap, t.hasLast = lap, true
		return
	}
	t.lastLap, t.hasLast = lap, true
	if level > t.open.level+epsilon || inPit {
		t.open.invalid = true
	}
	switch {
	case lap == t.open.lap:
		t.open.level = level
	case follows(t.open.lap):
		t.close(level)
		t.start(lap, level, inPit)
	default:
		t.isOpen = false
	}
}

// close solo registra consumos positivos y finitos de vueltas sin incidencias.
func (t *fuelTracker) close(level float64) {
	consumed := t.open.opened - level
	if t.open.invalid || !isFinite(consumed) || consumed <= 0 {
		return
	}
	if t.n == len(t.samples) {
		copy(t.samples[:], t.samples[1:])
		t.n--
	}
	t.samples[t.n] = domain.FuelLap{Lap: t.open.lap, Liters: consumed, Ok: true}
	t.n++
}

func (t *fuelTracker) start(lap uint32, level float64, inPit bool) {
	t.open, t.isOpen = openLap{lap: lap, opened: level, level: level, invalid: inPit}, true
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
