package core_test

import (
	"math"
	"testing"

	"vantare/core/internal/core"
	"vantare/core/internal/domain"
)

// stintRun publica al jugador a 5 Hz; cada foto parte de la anterior.
type stintRun struct {
	t        *testing.T
	c        *core.Core
	kind     domain.SessionKindTag
	phase    uint8
	clock    float64
	metres   float64 // desde la línea de salida; negativo antes de cruzarla
	speed    float64
	pits     bool
	fuel     float64
	energy   float64
	tyres    float64
	stopped  bool
	lapsDone int // vueltas que el contador descuenta (salida y formación)
}

func newStintRun(t *testing.T, kind domain.SessionKindTag) *stintRun {
	return &stintRun{t: t, c: core.New(1), kind: kind, clock: 100, metres: 100, speed: 50, fuel: 50, energy: 0.5, tyres: 0.9}
}

func (s *stintRun) photo() domain.Stint {
	s.t.Helper()
	s.clock += 0.2
	lap, into := 0, s.metres
	for into < 0 {
		into += 5000
		s.lapsDone = 0
	}
	for into >= 5000 {
		into, lap = into-5000, lap+1
	}
	lap = max(0, lap-s.lapsDone)
	player := &domain.Player{Car: 1, Fuel: domain.Fuel{LevelL: domain.Reliable(s.fuel), Energy: domain.Reliable(s.energy)},
		Telemetry: domain.Telemetry{SpeedMps: domain.Reliable(s.speed)}, PitStopStopped: domain.Reliable(s.stopped)}
	for i := range player.Damage.TyreWear {
		player.Damage.TyreWear[i] = domain.Reliable(s.tyres)
	}
	o := &domain.Observation{State: domain.State{SourceState: domain.SourceStateLive, Player: player,
		Session: domain.Session{Kind: domain.Reliable(domain.SessionKind{Tag: s.kind}), GamePhase: s.phase,
			ElapsedS: domain.Reliable(s.clock), TrackLengthM: domain.Reliable(5000.0)},
		Cars: []domain.Car{{ID: 1, Position: domain.Reliable(uint32(1)), Laps: domain.Reliable(uint32(lap)),
			LapDistanceM: domain.Reliable(into), InPits: domain.Reliable(s.pits)}},
	}}
	if err := s.c.Observe(o); err != nil {
		s.t.Fatal(err)
	}
	return latest(s.c).State.Player.Stint
}

func (s *stintRun) drive(metres float64) (stint domain.Stint) {
	for end := s.metres + metres; s.metres < end; {
		s.metres += s.speed * 0.2
		stint = s.photo()
	}
	return stint
}

// visit entra a boxes, hace lo que se le pida y sale.
func (s *stintRun) visit(inside func()) domain.Stint {
	s.pits, s.speed = true, 16
	s.drive(100)
	if inside != nil {
		inside()
	}
	s.speed = 16
	s.drive(100)
	s.pits, s.speed = false, 50
	return s.drive(100)
}

// Dos vueltas de stint desde la sesión y una visita a boxes.
func TestStintRestartsOnlyAfterAStop(t *testing.T) {
	for _, tc := range []struct {
		name     string
		inside   func(s *stintRun)
		restarts bool
	}{
		{"pasa sin parar (sanción)", nil, false},
		{"se detiene", func(s *stintRun) { s.speed = 0; s.photo() }, true},
		{"LMU dice parado en el puesto", func(s *stintRun) { s.stopped = true; s.photo(); s.stopped = false }, true},
		{"carga combustible", func(s *stintRun) { s.fuel += 5; s.photo() }, true},
		{"recarga energía", func(s *stintRun) { s.energy += 0.2; s.photo() }, true},
		{"cambia neumáticos", func(s *stintRun) { s.tyres = 1; s.photo() }, true},
		{"gasta en la calle", func(s *stintRun) { s.fuel -= 0.3; s.energy -= 0.01; s.photo() }, false},
	} {
		s := newStintRun(t, domain.SessionKindRace)
		s.drive(10_000)
		var inside func()
		if tc.inside != nil {
			inside = func() { tc.inside(s) }
		}
		laps, ok := s.visit(inside).Laps.Current()
		if !ok || (laps == 0) != tc.restarts {
			t.Errorf("%s: stint de %d vueltas (ok=%v)", tc.name, laps, ok)
		}
	}
}

// En entrenos, salir del garaje empieza stint.
func TestStintRestartsLeavingTheGarage(t *testing.T) {
	s := newStintRun(t, domain.SessionKindPractice)
	s.drive(10_000)
	s.pits, s.speed = true, 0
	for range 10 {
		s.photo()
	}
	s.pits, s.speed = false, 50
	if laps, ok := s.drive(100).Laps.Current(); !ok || laps != 0 {
		t.Fatalf("stint de %d vueltas (ok=%v)", laps, ok)
	}
}

// La carrera empieza en verde: ni parrilla ni vuelta de formación cuentan.
func TestStintStartsOnGreen(t *testing.T) {
	s := newStintRun(t, domain.SessionKindRace)
	s.phase, s.speed = 4, 0 // parrilla
	for range 100 {
		if got := s.photo(); got != (domain.Stint{}) {
			t.Fatalf("parrilla: %+v", got)
		}
	}
	s.phase, s.speed = 3, 50 // formación
	s.lapsDone = 1           // el contador no la cuenta
	if got := s.drive(5000); got != (domain.Stint{}) {
		t.Fatalf("formación: %+v", got)
	}
	s.phase = domain.PhaseGreen
	s.photo()
	green := s.clock
	got := s.drive(2000)
	if v, ok := got.ElapsedS.Current(); !ok || v > s.clock-green+1e-6 {
		t.Fatalf("en verde: %+v tras %v s", got, s.clock-green)
	}
}

// Sin fase, la salida se ve al cruzar la línea sin que suba el contador.
func TestStintWithoutPhaseStartsAtTheStartLine(t *testing.T) {
	s := newStintRun(t, domain.SessionKindRace)
	s.metres, s.lapsDone = 4700, 1 // detrás de la salida, con el contador a 0
	s.speed = 0
	for range 150 { // 30 s en parrilla
		s.photo()
	}
	s.speed = 50
	s.drive(350) // cruza
	crossed := s.clock - (s.metres-5000)/50
	got := s.drive(1000)
	if v, ok := got.ElapsedS.Current(); !ok || v > s.clock-crossed+0.3 {
		t.Fatalf("stint desde la salida: %+v, hace %v s que cruzó", got, s.clock-crossed)
	}
}

// Quien ya cruzó la salida en verde y acaba la primera vuelta con el contador
// atrasado no pierde una vuelta durante ese instante.
func TestLateCounterAtTheEndOfTheFirstLap(t *testing.T) {
	c := core.New(1)
	clock, metres := 100.0, 4900.0 // detrás de la salida
	see := func(lap uint32) domain.Quality[int32] {
		clock += 0.2
		first, second := uint32(1), uint32(2) // el jugador lidera la parrilla
		if metres > 5500 {
			first, second = 2, 1
		}
		o := &domain.Observation{State: domain.State{SourceState: domain.SourceStateLive, Player: &domain.Player{Car: 1},
			Session: domain.Session{Kind: domain.Reliable(domain.SessionKind{Tag: domain.SessionKindRace}), GamePhase: domain.PhaseGreen,
				ElapsedS: domain.Reliable(clock), TrackLengthM: domain.Reliable(5000.0)},
			Cars: []domain.Car{
				{ID: 1, Position: domain.Reliable(first), Laps: domain.Reliable(uint32(0)), LapDistanceM: domain.Reliable(100.0), VelocityMps: domain.Reliable([2]float64{})},
				{ID: 2, Position: domain.Reliable(second), Laps: domain.Reliable(lap), LapDistanceM: domain.Reliable(math.Mod(metres, 5000))},
			},
		}}
		if err := c.Observe(o); err != nil {
			t.Fatal(err)
		}
		return latest(c).State.Cars[1].RelativeLaps
	}
	see(0)
	for metres < 9990 { // cruza la salida y completa casi la vuelta
		metres += 10
		see(0)
	}
	for _, lap := range []uint32{0, 0, 1} { // cruza meta y el contador llega tarde
		metres += 10
		if got := see(lap); got != domain.Estimated(int32(1)) {
			t.Fatalf("a %.0f m con contador %d: %+v", metres-5000, lap, got)
		}
	}
}

// El mejor S2 y S3 son el menor que alguien ha hecho: el de su mejor vuelta, si
// la fuente lo da, o uno visto.
func TestBestSectorsAreDrivenOnes(t *testing.T) {
	c := core.New(1)
	see := func(last, best [3]float64) []domain.Quality[float64] {
		t.Helper()
		car := domain.Car{ID: 1}
		for i := range last {
			car.LastSectorsS = append(car.LastSectorsS, domain.Reliable(last[i]))
			q := domain.Quality[float64]{}
			if best[i] > 0 {
				q = domain.Reliable(best[i])
			}
			car.BestSectorsS = append(car.BestSectorsS, q)
		}
		if err := c.Observe(&domain.Observation{State: domain.State{SourceState: domain.SourceStateLive, Cars: []domain.Car{car}}}); err != nil {
			t.Fatal(err)
		}
		return latest(c).State.Cars[0].BestSectorsS
	}
	see([3]float64{60, 72, 79}, [3]float64{60, 0, 0})
	got := see([3]float64{61, 70.5, 81}, [3]float64{60, 72, 81})
	for i, want := range map[int]float64{1: 70.5, 2: 79} {
		if got[i] != domain.Reliable(want) {
			t.Errorf("mejor S%d: %+v, se esperaba %v", i+1, got[i], want)
		}
	}
}

// Tras una bandera roja la fase vuelve a formación: el stint sigue.
func TestStintSurvivesARedFlag(t *testing.T) {
	s := newStintRun(t, domain.SessionKindRace)
	s.phase = domain.PhaseGreen
	s.drive(10_000)
	s.phase = 7 // sesión detenida
	s.speed = 0
	for range 50 {
		s.photo()
	}
	s.phase, s.speed = 3, 50 // otra formación
	s.drive(2000)
	s.phase = domain.PhaseGreen
	if laps, ok := s.drive(1000).Laps.Current(); !ok || laps != 2 {
		t.Fatalf("tras la bandera roja: stint de %d vueltas (ok=%v), se esperaban 2", laps, ok)
	}
}

// Quien cruza la salida delante de Vantare tiene cronómetro ya en la primera
// vuelta, aunque el contador no suba.
func TestFirstLapClockFromTheStartLine(t *testing.T) {
	d := newLapDrive(t, lapLen-200)
	d.counter = 1 // la salida no suma
	d.run(10, 40)
	wantElapsed(t, d.run(10, 40), 15, "primera vuelta")
}
