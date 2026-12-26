package app

import (
	"log"
	"time"

	"vantare/core/internal/domain"
	"vantare/core/internal/guard"
	"vantare/core/internal/ipc"
	"vantare/core/internal/livestrategy"
)

// adviceEvery es la cadencia del consejo, en el reloj de las fotos; entre dos
// cálculos se repite el último.
const adviceEvery = 200 * time.Millisecond

// strategist pone el consejo de estrategia en las fotos mientras alguien lo pida.
type strategist struct {
	demand  Demand
	advise  func(*domain.Snapshot) domain.Strategy
	last    domain.Quality[domain.Strategy]
	at      time.Duration
	session domain.SessionID
	car     domain.CarID
	broken  bool // un pánico: callado hasta otra sesión
	down    func()
	laps    livestrategy.RaceLaps
	noLaps  bool // un pánico al contar vueltas: callado hasta otra sesión
	lapsIn  domain.SessionID
	mute    func()

	reserves *planReserves // nil, sin reserva
	choice   reserveChoice
}

func newStrategist(demand Demand, reserves *planReserves) *strategist {
	a := &strategist{demand: demand, reserves: reserves}
	a.reset()
	a.down = func() {
		a.reset()
		a.broken = true
	}
	a.mute = func() { a.laps, a.noLaps = livestrategy.RaceLaps{}, true }
	return a
}

// raceLaps pone las vueltas que quedan de una carrera por tiempo. Las de una por
// vueltas ya las trae la foto, salvo que el tiempo se acabe antes.
func (a *strategist) raceLaps(s *domain.Snapshot) {
	if id := s.State.Session.ID; id != a.lapsIn {
		a.lapsIn, a.noLaps = id, false
	}
	if a.noLaps {
		return
	}
	defer guard.Catch("vueltas restantes", a.mute)
	byClock := a.laps.Update(s)
	left := &s.State.Session.LapsRemaining
	if left.Level == domain.QualityUnavailable || byClock.Level != domain.QualityUnavailable && byClock.Value < left.Value {
		*left = byClock
	}
}

func (a *strategist) reset() {
	engine := livestrategy.New(livestrategy.Config{})
	a.choice = reserveChoice{}
	cut := false
	a.advise = func(s *domain.Snapshot) domain.Strategy {
		if a.reserves != nil {
			if config, changed := a.reserves.reserve(s, &a.choice); changed {
				engine.SetConfig(config)
				cut = false
			}
		}
		advice := engine.Update(s, s.Origin.ReceivedAt)
		if advice.ReserveCut && !cut {
			cut = true
			log.Print("vantare: la reserva del plan no cabe en el depósito: se cuenta solo medio depósito")
		}
		return advice.Published()
	}
	a.last, a.broken = domain.Quality[domain.Strategy]{}, false
}

// Derive es core.Derivation.
func (a *strategist) Derive(s *domain.Snapshot) {
	a.raceLaps(s)
	player := s.State.Player
	if player == nil || !ipc.DemandFromMask(a.demand.Mask()).Contains(ipc.LiveStrategy) {
		a.last = domain.Quality[domain.Strategy]{}
		return
	}
	if s.State.Session.ID != a.session || player.Car != a.car {
		a.session, a.car, a.broken = s.State.Session.ID, player.Car, false
		a.last = domain.Quality[domain.Strategy]{}
	}
	now := s.Origin.ReceivedAt
	if a.broken {
		return
	}
	if a.last.Level == domain.QualityUnavailable || now < a.at || now-a.at >= adviceEvery {
		a.at = now
		a.compute(s)
	}
	player.Strategy = a.last
}

func (a *strategist) compute(s *domain.Snapshot) {
	defer guard.Catch("estrategia en directo", a.down)
	a.last = domain.Estimated(a.advise(s))
}
