package app

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"

	"vantare/core/internal/core"
	"vantare/core/internal/domain"
	"vantare/core/internal/flows"
	"vantare/core/internal/ipc"
)

type wants uint64

func (w wants) Mask() uint64   { return uint64(w) }
func (wants) Revision() uint64 { return 1 }

var wantsStrategy = wants(func() uint64 {
	var d ipc.Demand
	d.Request(ipc.LiveStrategy, 5000)
	return d.Mask()
}())

// racing es un GT3 solo en pista, a 90 s y 4 L por vuelta, sin que llegue su
// energía: a 60 Hz, con gasolina para diez vueltas de cuarenta.
type racing struct {
	n      int
	paused bool
	id     domain.SessionID
}

func (r *racing) next() *domain.Observation {
	at := time.Duration(r.n) * 50 * time.Millisecond
	lap := at.Seconds()/90 + .01
	r.n++
	o := domain.DefaultObservation()
	o.Origin.ReceivedAt, o.Origin.SourceTime, o.Origin.HasSourceTime = at, at, true
	o.State = domain.State{SourceState: domain.SourceStateLive, DrivingSituation: domain.DrivingSituationOnTrack,
		Session: domain.Session{ID: r.id, Kind: domain.Reliable(domain.SessionKind{Tag: domain.SessionKindRace}), GamePhase: domain.PhaseGreen,
			TrackLengthM: domain.Reliable(5000.0), LapsTotal: domain.Reliable(uint32(40))},
		Player: &domain.Player{Car: 1, Fuel: domain.Fuel{LevelL: domain.Reliable(max(0, 40-4*lap)), CapacityL: domain.Reliable(100.0)}},
		Cars: []domain.Car{{ID: 1, Class: &domain.Class{Name: "GT3"}, Position: domain.Reliable(uint32(1)), Laps: domain.Reliable(uint32(lap)),
			InPits: domain.Reliable(false), LapDistanceM: domain.Reliable((lap - float64(int(lap))) * 5000), EstimatedLapS: domain.Reliable(90.0)}}}
	if r.paused {
		o.State.SourceState = domain.SourceStatePaused
	}
	return &o
}

type strategyRun struct {
	t    *testing.T
	core *core.Core
	s    *strategist
	racing
	calls int
	photo domain.Photo
}

func newStrategyRun(t *testing.T, demand Demand) *strategyRun {
	r := &strategyRun{t: t, core: core.New(1), s: newStrategist(demand, nil), racing: racing{id: 1}}
	r.core.Strategy = r.s
	t.Cleanup(r.core.Close)
	advise := r.s.advise
	r.s.advise = func(s *domain.Snapshot) domain.Strategy { r.calls++; return advise(s) }
	return r
}

func (r *strategyRun) step(photos int) domain.Quality[domain.Strategy] {
	r.t.Helper()
	for range photos {
		if err := r.core.Observe(r.racing.next()); err != nil {
			r.t.Fatal(err)
		}
	}
	r.core.Latest(&r.photo)
	return r.photo.State.Player.Strategy
}

func TestStrategyOnlyWhenWantedAndFiveTimesASecond(t *testing.T) {
	everythingElse := wants(ipc.All().Mask() &^ uint64(wantsStrategy))
	quiet := newStrategyRun(t, everythingElse)
	if got := quiet.step(2000); got.Level != domain.QualityUnavailable || quiet.calls != 0 {
		t.Fatalf("sin pedirlo: %+v, %d cálculos", got, quiet.calls)
	}
	r := newStrategyRun(t, wantsStrategy)
	got := r.step(20 * 60 * 5) // cinco minutos: tres vueltas
	if r.calls != 5*60*5 {
		t.Fatalf("%d cálculos en 300 s", r.calls)
	}
	if v := got.Value; got.Level != domain.QualityEstimated || v.Verdict != domain.VerdictNone && v.Verdict != domain.VerdictStop {
		t.Fatalf("%+v", got)
	}
	got = r.step(20 * 60 * 4)
	if v := got.Value; v.Verdict != domain.VerdictStop || v.Reason != domain.StrategyFuelOnly || v.Confidence != domain.ConfidenceIndicative || v.MarginLaps >= 0 || v.LastStopLap != 0 {
		t.Fatalf("sin energía y sin gasolina: %+v", got)
	}
	// Entre dos cálculos, la foto lleva el mismo consejo y no uno vacío.
	for range 8 {
		if next := r.step(1); next.Level != domain.QualityEstimated {
			t.Fatalf("%+v", next)
		}
		var wire bytes.Buffer
		f := flows.Frame{Snapshot: &r.photo.Snapshot, Tail: flows.Cursor{Epoch: r.photo.Epoch}}
		if err := flows.WriteFrame(&wire, &f); err != nil {
			t.Fatal(err)
		}
		frame, err := flows.ReadFrame(&wire)
		if err != nil {
			t.Fatal(err)
		}
		if got := frame.Snapshot.State.Player.Strategy; got != r.photo.State.Player.Strategy {
			t.Fatalf("consejo por el canal de hechos: %+v", got)
		}
	}
	if r.calls != 5*60*9+2 {
		t.Fatalf("%d cálculos tras ocho fotos más", r.calls)
	}
}

func TestStrategyFollowsPauseSilenceAndSession(t *testing.T) {
	r := newStrategyRun(t, wantsStrategy)
	before := r.step(20 * 60 * 9)
	calls := r.calls
	r.paused = true
	if got := r.step(40); got != before || r.calls != calls {
		t.Fatalf("en pausa: %+v, antes %+v, %d cálculos", got, before, r.calls-calls)
	}
	r.paused = false
	r.step(1)
	r.core.Tick(time.Duration(r.n)*50*time.Millisecond + time.Second)
	r.core.Latest(&r.photo)
	if got := r.photo.State.Player.Strategy; got.Level != domain.QualityStale || got.Value.Verdict != domain.VerdictStop {
		t.Fatalf("en silencio: %+v", got)
	}
	r.id = 2
	if got := r.step(1); got.Value.Verdict != domain.VerdictNone {
		t.Fatalf("otra sesión: %+v", got)
	}
}

func TestStrategyPanicIsSilentUntilAnotherSession(t *testing.T) {
	r := newStrategyRun(t, wantsStrategy)
	r.step(10)
	r.s.advise = func(*domain.Snapshot) domain.Strategy { panic("estrategia de prueba") }
	if got := r.step(100); got.Level != domain.QualityUnavailable || r.photo.State.SourceState != domain.SourceStateLive {
		t.Fatalf("tras el pánico: %+v", got)
	}
	r.id = 2
	if got := r.step(1); got.Level != domain.QualityEstimated {
		t.Fatalf("otra sesión: %+v", got)
	}
}

func TestStrategyDoesNotAllocate(t *testing.T) {
	r := newStrategyRun(t, wantsStrategy)
	r.step(20 * 60 * 5)
	s := r.photo.Snapshot
	if n := testing.AllocsPerRun(1000, func() {
		s.Origin.ReceivedAt += adviceEvery
		r.s.Derive(&s)
	}); n != 0 {
		t.Fatalf("%v reservas por consejo", n)
	}
}

// La foto del fixture la leen también las pruebas de native/ipc: con el campo,
// sin él y con un motivo de una versión futura.
func TestStrategyFixture(t *testing.T) {
	path := filepath.Join("..", "..", "..", "native", "ipc", "tests", "fixtures", "live-strategy.json")
	r := newStrategyRun(t, wantsStrategy)
	r.step(20 * 60 * 9)
	photo := r.photo.Snapshot
	photo.State.Player.Strategy = domain.Estimated(domain.Strategy{Verdict: domain.VerdictStop, Held: true, Reason: domain.StrategyEnergy,
		Confidence: domain.ConfidenceProbable, Alert: domain.StrategyAlertSoon, AgeS: 2.5, MarginLaps: -.6, RaceLaps: 34, FirstStopLap: 38, LastStopLap: 44, Stops: 2,
		FuelAddL: 41.5, EnergyAdd: .48, SavingPerLap: .03})
	data, err := ipc.SnapshotToJSON(&photo)
	if err != nil {
		t.Fatal(err)
	}
	if os.Getenv("VANTARE_FIXTURE") == "1" {
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	saved, err := os.ReadFile(path)
	if err != nil || string(saved) != string(data) {
		t.Fatalf("el fixture no es lo que escribe el núcleo: %v\n%s", err, data)
	}
	back, err := ipc.SnapshotFromJSON(data)
	if err != nil || back.State.Player.Strategy != photo.State.Player.Strategy {
		t.Fatalf("ida y vuelta: %v %+v", err, back.State.Player.Strategy)
	}
}

// Nadie lo pide, no toca calcular o sí toca.
func BenchmarkStrategy(b *testing.B) {
	for name, demand := range map[string]wants{"sin pedir": 0, "pedido": wantsStrategy} {
		b.Run(name, func(b *testing.B) {
			r := racing{id: 1}
			s := newStrategist(demand, nil)
			o := r.next()
			photo := domain.Snapshot{Epoch: 1, Origin: o.Origin, State: o.State}
			for range 20 * 60 * 5 {
				o = r.next()
				photo.Origin, photo.State = o.Origin, o.State
				s.Derive(&photo)
			}
			b.ReportAllocs()
			for b.Loop() {
				photo.Origin.ReceivedAt += adviceEvery
				s.Derive(&photo)
			}
		})
	}
}

// Una grabación da el mismo consejo a cualquier velocidad: manda su reloj.
func TestStrategyFollowsThePhotoClock(t *testing.T) {
	run := func(pause time.Duration) (out []domain.Strategy) {
		r := newStrategyRun(t, wantsStrategy)
		for range 40 {
			out = append(out, r.step(20*15).Value)
			time.Sleep(pause)
		}
		return out
	}
	fast, slow := run(0), run(3*time.Millisecond)
	for i := range fast {
		if fast[i] != slow[i] {
			t.Fatalf("a los %d s: %+v y %+v", 15*(i+1), fast[i], slow[i])
		}
	}
	if fast[len(fast)-1].Verdict != domain.VerdictStop {
		t.Fatalf("%+v", fast[len(fast)-1])
	}
}

// Las vueltas de una carrera por tiempo salen aunque nadie pida estrategia; las
// de una por vueltas son las del líder, y fuera de carrera no hay.
func TestTimedRaceLapsNeedNoDemand(t *testing.T) {
	last := func(change func(*domain.Session)) domain.Quality[uint32] {
		c, s, r := core.New(1), newStrategist(wants(0), nil), racing{id: 1}
		defer c.Close()
		c.Strategy = s
		for range 2000 { // cien segundos: una vuelta y pico
			o := r.next()
			change(&o.State.Session)
			if err := c.Observe(o); err != nil {
				t.Fatal(err)
			}
		}
		var photo domain.Photo
		c.Latest(&photo)
		return photo.State.Session.LapsRemaining
	}
	timed := func(s *domain.Session) {
		s.LapsTotal, s.RemainingS = domain.Quality[uint32]{}, domain.Reliable(900.0)
	}
	for _, tc := range []struct {
		name   string
		change func(*domain.Session)
		want   domain.Quality[uint32]
	}{
		{"por tiempo", timed, domain.Estimated(uint32(11))},
		{"por vueltas", func(*domain.Session) {}, domain.Estimated(uint32(39))},
		{"acabada", func(s *domain.Session) { timed(s); s.Timing.FinishedAtS = domain.Reliable(1.0) }, domain.Estimated(uint32(0))},
		{"dos límites, antes el tiempo", func(s *domain.Session) { s.RemainingS = domain.Reliable(300.0) }, domain.Estimated(uint32(4))},
		{"dos límites, antes las vueltas", func(s *domain.Session) { s.RemainingS = domain.Reliable(36000.0) }, domain.Estimated(uint32(39))},
		{"clasificación", func(s *domain.Session) {
			timed(s)
			s.Kind = domain.Reliable(domain.SessionKind{Tag: domain.SessionKindQualifying})
		}, domain.Quality[uint32]{}},
		{"bandera roja", func(s *domain.Session) { timed(s); s.GamePhase = 7 }, domain.Quality[uint32]{}},
	} {
		if got := last(tc.change); got != tc.want {
			t.Errorf("%s: %+v, se esperaba %+v", tc.name, got, tc.want)
		}
	}
}
