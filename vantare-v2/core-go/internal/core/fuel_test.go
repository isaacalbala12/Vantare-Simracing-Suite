package core_test

import (
	"math"
	"testing"

	"vantare/core/internal/core"
	"vantare/core/internal/domain"
)

const fuelTrack = 5000.0

// stintSim conduce vueltas de fuelTrack metros en 50 fotos cada una.
type stintSim struct {
	t          *testing.T
	c          *core.Core
	fuel       float64
	lap        uint32
	pits, fcy  bool
	yellowFlag bool
}

// drive recorre de from a to (fracciones de vuelta) gastando perLap litros.
func (s *stintSim) drive(from, to, perLap float64) domain.Player {
	s.t.Helper()
	var player domain.Player
	for f := from; f < to-1e-9; f += 0.02 {
		s.fuel -= perLap * 0.02
		o := &domain.Observation{State: domain.State{
			SourceState: domain.SourceStateLive,
			Session:     domain.Session{TrackLengthM: domain.Reliable(fuelTrack), GamePhase: phaseOf(s.fcy)},
			Player:      &domain.Player{Car: 1, Fuel: domain.Fuel{LevelL: domain.Reliable(s.fuel), Energy: domain.Reliable(s.fuel / 100)}},
			Cars: []domain.Car{{ID: 1, Laps: domain.Reliable(s.lap), LapDistanceM: domain.Reliable(f * fuelTrack),
				InPits: domain.Reliable(s.pits)}},
		}}
		if s.yellowFlag {
			o.State.Flags = domain.Reliable([]domain.Flag{{Kind: domain.FlagKind{Tag: domain.FlagKindYellow}}})
		}
		if err := s.c.Observe(o); err != nil {
			s.t.Fatal(err)
		}
		player = *latest(s.c).State.Player
	}
	if to >= 1 {
		s.lap++
	}
	return player
}

func (s *stintSim) laps(n int, perLap float64) (player domain.Player) {
	for range n {
		player = s.drive(0, 1, perLap)
	}
	return player
}

// Carrera con coche de seguridad, amarilla general, paso por boxes y un coche
// de seguridad sin señalar: la media solo ve las vueltas en verde.
func TestFuelAverageOnlyUsesRepresentativeLaps(t *testing.T) {
	s := &stintSim{t: t, c: core.New(1), fuel: 90}
	average := func(p domain.Player, want float64, what string) {
		t.Helper()
		got, ok := p.Fuel.PerLapL.Current()
		if !ok || math.Abs(got-want) > 0.1 || p.Fuel.PerLapL.Level != domain.QualityEstimated {
			t.Fatalf("%s: media %+v, se esperaba %.2f", what, p.Fuel.PerLapL, want)
		}
		if energy, ok := p.Fuel.EnergyPerLap.Current(); !ok || math.Abs(energy-want/100) > 0.001 {
			t.Fatalf("%s: energía por vuelta %+v", what, p.Fuel.EnergyPerLap)
		}
	}
	average(s.laps(5, 3), 3, "en verde")
	// La amarilla cae a mitad de vuelta y se levanta a mitad de otra.
	s.drive(0, 0.5, 3)
	s.fcy = true
	s.drive(0.5, 1, 1.5)
	average(s.laps(2, 2.4), 3, "tras el coche de seguridad")
	s.drive(0, 0.5, 2.4)
	s.fcy = false
	average(s.drive(0.5, 1, 3), 3, "al relanzar")
	s.yellowFlag = true
	s.laps(3, 2.4)
	s.yellowFlag = false
	average(s.laps(1, 3), 3, "amarilla general de REST")
	// Entrada y salida de boxes.
	s.drive(0, 0.8, 3)
	s.pits = true
	s.drive(0.8, 1, 1)
	s.drive(0, 0.1, 1)
	s.pits = false
	average(s.drive(0.1, 1, 2.5), 3, "entrada y salida de boxes")
	average(s.laps(3, 1.2), 3, "neutralización que la fuente no señala")
	// Ahorrar combustible sí cuenta.
	average(s.laps(4, 2.7), 2.7, "ahorro")
}

// Sin ninguna vuelta representativa, hueco.
func TestFuelAverageWithoutGreenLapsIsAGap(t *testing.T) {
	s := &stintSim{t: t, c: core.New(1), fuel: 90, fcy: true}
	p := s.laps(4, 2)
	if p.Fuel.PerLapL != (domain.Quality[float64]{}) || p.Fuel.LapsLeft != (domain.Quality[float64]{}) {
		t.Fatalf("media %+v, vueltas %+v", p.Fuel.PerLapL, p.Fuel.LapsLeft)
	}
}

// La previsión de la vuelta divide entre lo recorrido desde que se mide, entre
// quien entra a media vuelta donde entre.
func TestLapProjectionFromWhereItStartsMeasuring(t *testing.T) {
	for _, from := range []float64{0, 0.3, 0.6, 0.86} {
		s := &stintSim{t: t, c: core.New(1), fuel: 90, lap: 4}
		for f := from; f < 0.98; f += 0.02 {
			p := s.drive(f, f+0.02, 3)
			if v, ok := p.Fuel.LapProjectionL.Current(); ok && math.Abs(v-3) > 1e-6 {
				t.Fatalf("desde %.2f, en %.2f: previsto %v", from, f, v)
			}
		}
	}
}

// Un ritmo nuevo y estable entra a la cuarta vuelta seguida; veFraction puede
// bailar un poco al alza sin tirar la vuelta.
func TestFuelAverageAcceptsASteadyNewPace(t *testing.T) {
	s := &stintSim{t: t, c: core.New(1), fuel: 90}
	want := func(p domain.Player, litres float64, what string) {
		t.Helper()
		if got, ok := p.Fuel.PerLapL.Current(); !ok || math.Abs(got-litres) > 0.1 {
			t.Fatalf("%s: %+v, se esperaba %v", what, p.Fuel.PerLapL, litres)
		}
	}
	want(s.laps(5, 3), 3, "en verde")
	want(s.laps(4, 1.8), 3, "tres vueltas bajas aún no bastan")
	want(s.laps(3, 1.8), 1.8, "ritmo nuevo")
	s = &stintSim{t: t, c: core.New(1), fuel: 90}
	s.laps(2, 3)
	s.drive(0, 0.5, 3)
	s.fuel += 0.3 // 0,003 de veFraction
	p := s.drive(0.5, 1, 3)
	p = s.drive(0, 0.1, 3)
	if n := p.Fuel.EnergyPerLap; n.Level != domain.QualityEstimated || math.Abs(n.Value-0.027) > 0.002 {
		t.Fatalf("energía con un baile de veFraction: %+v", n)
	}
}

func phaseOf(fcy bool) uint8 {
	if fcy {
		return domain.PhaseFullCourseYellow
	}
	return domain.PhaseGreen
}
