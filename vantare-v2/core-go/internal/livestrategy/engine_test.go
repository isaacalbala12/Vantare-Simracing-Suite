package livestrategy

import (
	"math"
	"testing"
	"time"

	"vantare/core/internal/domain"
	"vantare/core/internal/strategy"
)

func photo() domain.Snapshot {
	f := domain.Fuel{LevelL: domain.Reliable(18.0), CapacityL: domain.Reliable(24.0)}
	for i := range 3 {
		f.History[i] = domain.FuelLap{Lap: uint32(i), Liters: 2, Ok: true}
	}
	return domain.Snapshot{Epoch: 1, State: domain.State{
		SourceState: domain.SourceStateLive,
		Session: domain.Session{Kind: domain.Reliable(domain.SessionKind{Tag: domain.SessionKindRace}),
			State: domain.Reliable(domain.SessionStateRunning), LapsTotal: domain.Reliable(uint32(10)), LapsRemaining: domain.Estimated(uint32(7))},
		Player: &domain.Player{Car: 1, Fuel: f},
		Cars: []domain.Car{{ID: 1, Position: domain.Reliable(uint32(1)), Laps: domain.Reliable(uint32(3)),
			InPits: domain.Reliable(false), LapElapsedS: domain.Reliable(30.0), LastLapS: domain.Reliable(90.0)}},
	}}
}

func TestTimedFinish(t *testing.T) {
	s := photo().State
	s.Session.LapsTotal = domain.Quality[uint32]{}
	for _, tc := range []struct {
		clock float64
		laps  int
	}{{0, 1}, {59, 1}, {60, 2}, {149, 2}, {150, 3}} {
		s.Session.RemainingS = domain.Reliable(tc.clock)
		if got, timed, reason := lapsRemaining(&s, &s.Cars[0]); got != tc.laps || !timed || reason != "" {
			t.Fatalf("reloj %v: %d %v %q", tc.clock, got, timed, reason)
		}
	}
	s.Cars[0].LastLapS = domain.Stale(90.0)
	if _, _, reason := lapsRemaining(&s, &s.Cars[0]); reason == "" {
		t.Fatal("ritmo caducado")
	}
}

func TestAdviceRequiresFreshInputs(t *testing.T) {
	for _, tc := range []struct {
		name   string
		config Config
		now    time.Duration
		edit   func(*domain.Snapshot)
		reason string
	}{
		{"foto", Config{FuelOnly: true}, domain.StallLimit, func(*domain.Snapshot) {}, "foto caducada o piloto fuera de pista"},
		{"energía", Config{}, 0, func(*domain.Snapshot) {}, "falta nivel de energía virtual"},
		{"combustible", Config{FuelOnly: true}, 0, func(p *domain.Snapshot) { p.State.Player.Fuel.LevelL = domain.Stale(18.0) }, "falta nivel o capacidad de combustible"},
		{"neutralización", Config{FuelOnly: true}, 0, func(p *domain.Snapshot) { p.State.Session.GamePhase = domain.PhaseFullCourseYellow }, "coche de seguridad o amarilla general: consumo en espera"},
		{"bandera", Config{FuelOnly: true}, 0, func(p *domain.Snapshot) {
			p.State.Flags = domain.Reliable([]domain.Flag{{Kind: domain.FlagKind{Tag: domain.FlagKindYellow}}})
		}, "coche de seguridad o amarilla general: consumo en espera"},
		{"poca muestra", Config{FuelOnly: true}, 0, func(p *domain.Snapshot) { p.State.Player.Fuel.History[2].Ok = false }, "faltan tres vueltas limpias para confirmar que llegas"},
		{"boxes", Config{FuelOnly: true}, 0, func(p *domain.Snapshot) { p.State.Cars[0].InPits = domain.Reliable(true) }, "parada en curso: esperando la salida de boxes"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := photo()
			e := New(tc.config)
			tc.edit(&p)
			if a := e.Update(&p, tc.now); a.Action != Waiting || a.Current(tc.now) || a.Reason != tc.reason {
				t.Fatalf("%+v", a)
			}
		})
	}
	p := photo()
	e := New(Config{FuelOnly: true})
	a := e.Update(&p, 0)
	if a.Action != Finish || a.Confidence != Probable || a.Version != Version || a.Current(domain.StallLimit) {
		t.Fatalf("%+v", a)
	}
	p.State.Player.Fuel.LevelL.Value -= .03
	if b := e.Update(&p, time.Millisecond); a != b {
		t.Fatalf("cambió ante ruido: %+v", b)
	}
	p.State.Player.Fuel.LevelL.Value = 10
	if b := e.Update(&p, time.Millisecond); b.Action != Stop {
		t.Fatalf("el peligro se publica en la foto actual: %+v", b)
	}
	p.State.Session.Weather.Rain = domain.Reliable(0.0)
	e.Update(&p, 0)
	p.State.Session.Weather.Rain.Value = .25
	if b := e.Update(&p, 0); b.Reason != "cambio de lluvia: esperando una vuelta limpia" {
		t.Fatalf("%+v", b)
	}
}

func TestWindowReserveAndSaving(t *testing.T) {
	f := tank{level: 14, capacity: 26, rate: 2}
	v := tank{level: .6, capacity: 1, rate: .1, reserve: Reserve{Laps: 1}}
	a := plan(13, 30, f, v)
	if a.Action != Stop || a.FirstStopLap != 34 || a.LastStopLap != 36 || a.MinimumStops != 1 ||
		math.Abs(a.Energy.Target-.8) > 1e-8 || math.Abs(a.Energy.Add-.8) > 1e-8 ||
		a.SavingPerLap < .571 || a.SavingPerLap > .572 || a.Reason != "limita la energía virtual" {
		t.Fatalf("%+v", a)
	}
	a = plan(28, 30, f, v)
	if a.MinimumStops != 3 || a.FirstStopLap != 31 || a.LastStopLap != 36 || a.Energy.Target != 1 {
		t.Fatalf("%+v", a)
	}
	if a := plan(6, 30, tank{level: .5, capacity: 10, rate: 2}, tank{}); a.LastStopLap != 0 || a.MinimumStops != -1 {
		t.Fatalf("%+v", a)
	}
	hub := strategy.ReserveStatus{Fuel: strategy.ResourceReserveStatus{Active: true, Kind: "laps", RequestedLaps: 1.5},
		VirtualEnergy: strategy.ResourceReserveStatus{Active: true, Kind: "amount", RequiredAmount: 12}}
	if c := (Config{}).WithHubReserve(hub); c.Fuel.Laps != 1.5 || c.Energy.Amount != .12 {
		t.Fatalf("%+v", c)
	}
}

func TestLapMeterSkipsOpeningAndPartialRefuel(t *testing.T) {
	var m lapMeter
	m.observe(10, .9, true, false, .005)
	m.observe(11, .8, true, false, .005)
	m.observe(11, .75, true, false, .005)
	m.observe(11, .92, true, true, .005)
	m.observe(12, .9, true, false, .005)
	if m.count != 0 {
		t.Fatal(m)
	}
	m.observe(12, .85, true, false, .005)
	m.observe(13, .8, true, false, .005)
	if m.count != 1 || math.Abs(m.history[0]-.1) > 1e-8 {
		t.Fatal(m)
	}
	m.interrupt()
	m.observe(14, .79, true, false, .005)
	if m.count != 1 || m.used() != 0 {
		t.Fatal(m)
	}
}

func BenchmarkUpdate(b *testing.B) {
	p := photo()
	p.State.Player.Fuel.LevelL.Value = 8
	e := New(Config{FuelOnly: true})
	b.ReportAllocs()
	for range b.N {
		e.Update(&p, 0)
	}
}

func TestDistanciaDelDoblado(t *testing.T) {
	s := photo().State
	leader := s.Cars[0]
	player := leader
	player.ID = 2
	player.Position = domain.Reliable(uint32(2))
	player.Laps = domain.Reliable(uint32(1))
	player.LapElapsedS = domain.Reliable(25.0)
	s.Cars = append(s.Cars, player)
	if got, _, _ := lapsRemaining(&s, &player); got != 9 {
		t.Fatalf("un piloto puede recuperar las vueltas perdidas: %d", got)
	}
	s.Session.LapsTotal = domain.Quality[uint32]{}
	s.Session.RemainingS = domain.Reliable(96.0)
	if got, _, _ := lapsRemaining(&s, &player); got != 3 {
		t.Fatalf("el líder puede mostrar la bandera después del próximo cruce del piloto: %d", got)
	}
}
