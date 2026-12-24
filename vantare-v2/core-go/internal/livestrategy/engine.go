package livestrategy

import (
	"math"
	"time"

	"vantare/core/internal/domain"
	"vantare/core/internal/strategy"
)

const Version = "vantare.live-strategy.v1"

type Action string

const (
	Waiting Action = "espera"
	Finish  Action = "llegas"
	Stop    Action = "no llegas"
)

type Confidence string

const (
	Indicative Confidence = "Orientativo"
	Probable   Confidence = "Probable"
	Sure       Confidence = "Seguro"
)

// Reserve admite litros o fracción de energía, más vueltas al ritmo medido.
type Reserve struct{ Amount, Laps float64 }

type Config struct {
	Fuel, Energy Reserve
	FuelOnly     bool // Solo si se sabe que la energía no limita a este coche.
}

// WithHubReserve toma la reserva del plan aceptado. El Hub expresa VE en puntos.
func (c Config) WithHubReserve(plan strategy.ReserveStatus) Config {
	c.Fuel = hubReserve(plan.Fuel, 1)
	c.Energy = hubReserve(plan.VirtualEnergy, 100)
	return c
}

func hubReserve(r strategy.ResourceReserveStatus, scale float64) Reserve {
	if !r.Active {
		return Reserve{}
	}
	if r.Kind == "laps" {
		return Reserve{Laps: float64(r.RequestedLaps)}
	}
	return Reserve{Amount: float64(r.RequiredAmount) / scale}
}

type Resource struct {
	LapsLeft   float64 `json:"laps_left"`
	PerLap     float64 `json:"per_lap"`
	Dispersion float64 `json:"dispersion"`
	Target     float64 `json:"target"` // nivel de salida de boxes en la vuelta límite
	Add        float64 `json:"add"`
}

type Advice struct {
	Version      string        `json:"version"`
	Action       Action        `json:"action"`
	Reason       string        `json:"reason"`
	Confidence   Confidence    `json:"confidence"`
	ValidUntil   time.Duration `json:"valid_until_ns"`
	RaceLaps     int           `json:"race_laps"`
	MarginLaps   float64       `json:"margin_laps"`
	Fuel         Resource      `json:"fuel"`
	Energy       Resource      `json:"energy"`
	HasEnergy    bool          `json:"has_energy"`
	FirstStopLap uint64        `json:"first_stop_lap,omitempty"`
	LastStopLap  uint64        `json:"last_stop_lap,omitempty"`
	MinimumStops int           `json:"minimum_stops"`
	SavingPerLap float64       `json:"saving_per_lap"` // fracción para quitar una parada
	Alert        string        `json:"alert,omitempty"`
}

func (a Advice) Current(now time.Duration) bool {
	return a.Action != Waiting && now < a.ValidUntil
}

type Engine struct {
	config                     Config
	epoch                      uint64
	session                    domain.SessionID
	player                     domain.CarID
	fuel, energy               lapMeter
	last                       Advice
	shownLap                   uint32
	shownPits                  uint32
	havePits                   bool
	wet, weatherKnown, waitWet bool
	wetLap                     uint32
}

func New(config Config) *Engine { return &Engine{config: config} }

func waiting(reason string) Advice {
	return Advice{Version: Version, Action: Waiting, Confidence: Indicative, Reason: reason}
}

// Update usa el mismo reloj monotónico que ReceivedAt, incluso en reproducción.
func (e *Engine) Update(photo *domain.Snapshot, now time.Duration) Advice {
	a, lap, pits := e.calculate(photo, now)
	old := e.last
	if a.Action != Waiting && a.Action == old.Action && a.Reason == old.Reason &&
		a.Alert == old.Alert && a.Confidence == old.Confidence && a.RaceLaps <= old.RaceLaps &&
		lap == e.shownLap && (pits.Level == domain.QualityReliable) == e.havePits && pits.Value == e.shownPits &&
		a.FirstStopLap <= old.FirstStopLap && a.LastStopLap >= old.LastStopLap &&
		a.MinimumStops <= old.MinimumStops &&
		a.Fuel.PerLap <= old.Fuel.PerLap*1.03 && a.Energy.PerLap <= old.Energy.PerLap*1.03 &&
		a.MarginLaps >= old.MarginLaps-0.2 && a.MarginLaps <= old.MarginLaps+0.25 &&
		a.Fuel.Target <= old.Fuel.Target && a.Fuel.Add <= old.Fuel.Add &&
		a.Energy.Target <= old.Energy.Target && a.Energy.Add <= old.Energy.Add &&
		a.SavingPerLap <= old.SavingPerLap {
		old.ValidUntil = a.ValidUntil
		e.last = old
		return old
	}
	e.last, e.shownLap, e.shownPits = a, lap, pits.Value
	e.havePits = pits.Level == domain.QualityReliable
	return a
}

func liveLevel(ok bool) domain.QualityLevel {
	if ok {
		return domain.QualityReliable
	}
	return domain.QualityUnavailable
}

func (e *Engine) calculate(photo *domain.Snapshot, now time.Duration) (a Advice, lap uint32, pits domain.Quality[uint32]) {
	w := func(reason string) (Advice, uint32, domain.Quality[uint32]) { return waiting(reason), lap, pits }
	s := &photo.State
	car := s.PlayerCar()
	if car != nil && (photo.Epoch != e.epoch || s.Session.ID != e.session || car.ID != e.player) {
		*e = Engine{config: e.config, epoch: photo.Epoch, session: s.Session.ID, player: car.ID}
	}
	age := now - photo.Origin.ReceivedAt
	if age < 0 || age >= domain.StallLimit || s.SourceState != domain.SourceStateLive || s.DrivingSituation.OffTrack() {
		e.fuel.interrupt()
		e.energy.interrupt()
		return w("foto caducada o piloto fuera de pista")
	}
	kind, known := s.Session.Kind.Current()
	state, running := s.Session.State.Current()
	if !known || kind.Tag != domain.SessionKindRace {
		return w("falta una sesión de carrera")
	}
	if neutralized(s) {
		e.fuel.interrupt()
		e.energy.interrupt()
		return w("coche de seguridad o amarilla general: consumo en espera")
	}
	if !running || state != domain.SessionStateRunning {
		return w("carrera fuera de fase verde")
	}
	if car == nil {
		return w("falta el coche del piloto")
	}
	lap, known = car.Laps.Current()
	inPits, pitKnown := car.InPits.Current()
	if !known || !pitKnown {
		e.fuel.interrupt()
		e.energy.interrupt()
		return w("faltan vueltas del piloto o estado de boxes")
	}
	if count, ok := car.PitStops.Current(); ok {
		pits = domain.Reliable(count)
	}
	wetness, hasWetness := s.Session.Weather.TrackWetness.Current()
	rain, hasRain := s.Session.Weather.Rain.Current()
	if hasWetness || hasRain {
		wet := wetness >= 0.1 || rain >= 0.1
		if e.weatherKnown && wet != e.wet {
			e.waitWet, e.wetLap = true, lap
			e.fuel.interrupt()
			e.energy = lapMeter{}
		}
		e.weatherKnown, e.wet = true, wet
	}
	f := &s.Player.Fuel
	level, capacity, fuelOK := levels(f.LevelL, f.CapacityL)
	energy, _, energyOK := levels(f.Energy, domain.Reliable(1.0))
	e.fuel.observe(lap, level, fuelOK, inPits, 0.05)
	e.energy.observe(lap, energy, energyOK, inPits, 0.005)
	if inPits {
		return w("parada en curso: esperando la salida de boxes")
	}
	if !fuelOK {
		return w("falta nivel o capacidad de combustible")
	}
	if !e.config.FuelOnly && !energyOK {
		return w("falta nivel de energía virtual")
	}
	race, timed, reason := lapsRemaining(s, car)
	if reason != "" {
		return w(reason)
	}
	var fuelSamples, energySamples samples
	for _, v := range f.History {
		if v.Ok && v.Lap < lap && (!e.waitWet || v.Lap > e.wetLap) {
			fuelSamples.add(v.Liters)
		}
	}
	for i := range e.energy.count {
		energySamples.add(e.energy.history[i])
	}
	if e.waitWet && fuelSamples.count == 0 {
		return w("cambio de lluvia: esperando una vuelta limpia")
	}
	fuel := makeTank(level, capacity, e.fuel.used(), fuelSamples, f.PerLapL, e.config.Fuel)
	ve := tank{}
	if !e.config.FuelOnly {
		ve = makeTank(energy, 1, e.energy.used(), energySamples, f.EnergyPerLap, e.config.Energy)
	}
	if fuel.rate == 0 || (!e.config.FuelOnly && ve.rate == 0) {
		return w("faltan vueltas limpias de consumo")
	}
	if !fuel.valid() || (ve.rate > 0 && !ve.valid()) {
		return w("consumo o reserva fuera de capacidad")
	}
	if fuel.used >= fuel.rate || (ve.rate > 0 && ve.used >= ve.rate) {
		return w("consumo de la vuelta superior al previsto")
	}
	a = plan(race, lap, fuel, ve)
	if a.Action == Finish && a.MarginLaps < 0.15 {
		return w("margen insuficiente para confirmar que llegas")
	}
	a.Version = Version
	a.ValidUntil = photo.Origin.ReceivedAt + domain.StallLimit
	a.Confidence = Sure
	if timed || fuelSamples.count < 5 || f.LevelL.Level != domain.QualityReliable ||
		(ve.rate > 0 && (energySamples.count < 5 || f.Energy.Level != domain.QualityReliable)) {
		a.Confidence = Probable
	}
	if fuelSamples.count < 3 || (ve.rate > 0 && energySamples.count < 3) {
		a.Confidence = Indicative
		// Una media sin vueltas observadas no acota el consumo.
		if a.Action == Finish {
			return w("faltan tres vueltas limpias para confirmar que llegas")
		}
	}
	return a, lap, pits
}

func neutralized(s *domain.State) bool {
	if s.Session.GamePhase == domain.PhaseFullCourseYellow {
		return true
	}
	flags, _ := s.Flags.Current()
	for _, f := range flags {
		if f.Scope.Tag == domain.FlagScopeSession && f.Kind.Tag == domain.FlagKindYellow {
			return true
		}
	}
	return false
}

func finite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }

func levels(levelQ, capQ domain.Quality[float64]) (float64, float64, bool) {
	level, l := levelQ.Current()
	capacity, c := capQ.Current()
	return level, capacity, l && c && finite(level) && finite(capacity) && level >= 0 && level <= capacity && capacity > 0
}
