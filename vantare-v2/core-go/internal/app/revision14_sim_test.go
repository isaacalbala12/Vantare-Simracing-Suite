package app

import (
	"math"
	"time"

	"testing"

	"vantare/core/internal/core"
	"vantare/core/internal/domain"
	"vantare/core/internal/planreserve"
)

// r14Race es una carrera en Spa, a 60 s por vuelta y 4 L, dos fotos por segundo.
type r14Race struct {
	laps     uint32  // de la carrera; con timed, las que caben en el reloj
	timed    float64 // segundos; 0, por vueltas
	tank     float64
	start    float64 // litros
	class    string
	demand   Demand
	reserves *planReserves
	until    float64                            // vueltas a rodar; 0, todas
	each     func(lap float64, s *domain.State) // cambia la foto antes de publicarla
	see      func(lap, litres float64, photo *domain.Photo)
}

func (r r14Race) run(t *testing.T) {
	t.Helper()
	c, s := core.New(1), newStrategist(r.demand, r.reserves)
	defer c.Close()
	c.Strategy = s
	if r.until == 0 {
		r.until = float64(r.laps)
	}
	var photo domain.Photo
	for i := 0; ; i++ {
		at := time.Duration(i) * 500 * time.Millisecond
		lap := at.Seconds() / 60
		if lap >= r.until {
			return
		}
		litres := max(0, r.start-4*lap)
		o := domain.DefaultObservation()
		o.Origin.ReceivedAt, o.Origin.SourceTime, o.Origin.HasSourceTime = at, at, true
		o.State = domain.State{SourceState: domain.SourceStateLive, DrivingSituation: domain.DrivingSituationOnTrack,
			Session: domain.Session{ID: 1, Kind: domain.Reliable(domain.SessionKind{Tag: domain.SessionKindRace}), GamePhase: domain.PhaseGreen,
				TrackName: domain.Reliable(spa), TrackLengthM: domain.Reliable(7000.0)},
			Player: &domain.Player{Car: 1, Fuel: domain.Fuel{LevelL: domain.Reliable(litres), CapacityL: domain.Reliable(r.tank)}},
			Cars: []domain.Car{{ID: 1, Class: &domain.Class{Name: r.class}, Position: domain.Reliable(uint32(1)), Laps: domain.Reliable(uint32(lap)),
				InPits: domain.Reliable(false), LapDistanceM: domain.Reliable((lap - math.Floor(lap)) * 7000), EstimatedLapS: domain.Reliable(60.0)}}}
		if r.timed > 0 {
			o.State.Session.RemainingS = domain.Reliable(max(0, r.timed-at.Seconds()))
		} else {
			o.State.Session.LapsTotal = domain.Reliable(r.laps)
		}
		if r.each != nil {
			r.each(lap, &o.State)
		}
		if err := c.Observe(&o); err != nil {
			t.Fatal(err)
		}
		c.Latest(&photo)
		r.see(lap, litres, &photo)
	}
}

func r14Reserve(laps float64, race uint32) *planReserves {
	plans := []planreserve.Plan{{Track: "Spa", Class: "LMP2", FuelLaps: laps, RaceLaps: race}}
	r := &planReserves{}
	r.plans.Store(&plans)
	return r
}
