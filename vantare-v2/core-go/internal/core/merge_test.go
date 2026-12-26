package core

import (
	"math"
	"reflect"
	"testing"

	"vantare/core/internal/domain"
)

type f64 = domain.Quality[float64]

func every(v float64) []f64 { return []f64{rel(v), est(v), old(v)} }

func kept[T comparable](t *testing.T, got, in domain.Quality[T], valid bool, label string) {
	t.Helper()
	if !valid {
		in = domain.Quality[T]{}
	}
	if got != in && !(in != in) { // NaN no es igual a sí mismo
		t.Errorf("%s: %+v, se esperaba %+v", label, got, in)
	}
}

func TestSanitizeBounds(t *testing.T) {
	for _, tc := range []struct {
		v                        float64
		lap, rating, nonNegative bool
		steering, fraction       bool
		wind                     bool
		history                  bool
	}{
		{v: nan}, {v: inf}, {v: ninf},
		{v: -1.001},
		{v: -1, steering: true},
		{v: -0.001, steering: true},
		{v: math.Copysign(0, -1), rating: true, nonNegative: true, steering: true, fraction: true, wind: true},
		{v: 0, rating: true, nonNegative: true, steering: true, fraction: true, wind: true},
		{v: 0.001, lap: true, rating: true, nonNegative: true, steering: true, fraction: true, wind: true, history: true},
		{v: 1, lap: true, rating: true, nonNegative: true, steering: true, fraction: true, wind: true, history: true},
		{v: 1.001, lap: true, rating: true, nonNegative: true, wind: true, history: true},
		{v: 2 * math.Pi, lap: true, rating: true, nonNegative: true, history: true},
		{v: 100, lap: true, rating: true, nonNegative: true, history: true},
		{v: 100.001, lap: true, nonNegative: true, history: true},
	} {
		for _, q := range every(tc.v) {
			state := domain.State{
				Cars:   []domain.Car{{EstimatedLapS: q, SafetyRating: q, LapDistanceM: q, LastSectorsS: []f64{q}}},
				Player: &domain.Player{},
			}
			p := state.Player
			p.Fuel.LapProjectionL, p.PitLossS, p.Stint.ElapsedS = q, q, q
			p.PitService = domain.PitService{RefuelTargetL: q, RefuelAddedL: q, RemainingS: q}
			p.Telemetry.Steering, p.Damage.Aero = q, q
			p.Damage.TyreWear[3] = q
			state.Session.Weather.WindDirectionRad, state.Session.Weather.Rain = q, q
			timing := &state.Session.Timing
			timing.StartedAtS, timing.FinishedAtS, timing.ScheduledEndS, timing.DistanceToStartLineM, timing.NextStartsAtS = q, q, q, q, q
			p.Fuel.History[0] = domain.FuelLap{Lap: 23, Liters: tc.v, Ok: true}
			sanitize(&state)
			c := state.Cars[0]
			kept(t, c.EstimatedLapS, q, tc.lap, "vuelta estimada")
			kept(t, c.SafetyRating, q, tc.rating, "safety")
			kept(t, c.LapDistanceM, q, tc.nonNegative, "distancia")
			kept(t, c.LastSectorsS[0], q, !math.IsNaN(tc.v) && !math.IsInf(tc.v, 0), "sector")
			for _, got := range []f64{p.Fuel.LapProjectionL, p.PitLossS, p.Stint.ElapsedS,
				p.PitService.RefuelTargetL, p.PitService.RefuelAddedL, p.PitService.RemainingS,
				timing.StartedAtS, timing.FinishedAtS, timing.ScheduledEndS, timing.DistanceToStartLineM, timing.NextStartsAtS} {
				kept(t, got, q, tc.nonNegative, "no negativo")
			}
			kept(t, p.Telemetry.Steering, q, tc.steering, "volante")
			kept(t, p.Damage.Aero, q, tc.fraction, "daño")
			kept(t, p.Damage.TyreWear[3], q, tc.fraction, "goma")
			kept(t, state.Session.Weather.Rain, q, tc.fraction, "lluvia")
			kept(t, state.Session.Weather.WindDirectionRad, q, tc.wind, "viento")
			eq(t, p.Fuel.History[0].Ok, tc.history, "historia")
		}
	}
	for _, tyres := range []uint8{0, 4, 5, 255} {
		state := domain.State{Player: &domain.Player{PitService: domain.PitService{Tyres: rel(tyres)}}}
		sanitize(&state)
		kept(t, state.Player.PitService.Tyres, rel(tyres), tyres <= 4, "neumáticos")
	}
}

func TestSanitizeCompositeSignals(t *testing.T) {
	state := domain.State{Cars: []domain.Car{{
		VelocityMps: rel([2]float64{1, inf}),
		Pose:        old(domain.Pose{YM: nan}),
		GapLeader:   rel(domain.GapTime(inf)),
		GapAhead:    rel(domain.GapLaps(1)),
		RelativeS:   rel(inf),
	}}}
	sanitize(&state)
	want := domain.Car{GapAhead: rel(domain.GapLaps(1))}
	if !reflect.DeepEqual(state.Cars[0], want) {
		t.Errorf("%+v", state.Cars[0])
	}
}

func lap(c *Core, t *testing.T, o *domain.Observation, n uint32, level float64) domain.Quality[float64] {
	t.Helper()
	o.State.Cars[1].Laps, o.State.Player.Fuel.LevelL = rel(n), rel(level)
	observe(t, c, o)
	return c.snapshot().State.Player.Fuel.PerLapL
}

func TestTrackersResetOnScopeChangeOnly(t *testing.T) {
	cases := []struct {
		name     string
		change   func(*domain.Observation)
		retained bool
	}{
		{"track", func(o *domain.Observation) { o.State.Session.TrackName = old("same") }, true},
		{"kind", func(o *domain.Observation) {
			o.State.Session.Kind = old(domain.SessionKind{Tag: domain.SessionKindRace})
		}, true},
		{"situation", func(o *domain.Observation) { o.State.DrivingSituation = domain.DrivingSituationGarage }, true},
		{"source", func(o *domain.Observation) { o.Origin.Source.Simulator = "other" }, false},
		{"session", func(o *domain.Observation) { o.State.Session.ID = 2 }, false},
		{"player", func(o *domain.Observation) { o.State.Player.Car = 1 }, false},
	}
	for _, tc := range cases {
		c := New(1)
		o := observation(0, 0, 0.5)
		lap(c, t, o, 0, 100)
		lap(c, t, o, 1, 100)
		eq(t, lap(c, t, o, 2, 96), est(4.0), tc.name+" medida")
		tc.change(o)
		var want domain.Quality[float64]
		if tc.retained {
			want = est(4.0)
		}
		eq(t, lap(c, t, o, 2, 96), want, tc.name)
	}
}

func TestRevisionIsOneCounterAndSessionCarriesNothing(t *testing.T) {
	c := New(7)
	o := observation(0, 0, 0.5)
	o.State.Session.ID = 1
	o.State.Cars[0].LastLapS = rel(90.0)
	observe(t, c, o)
	eq(t, [2]uint64{c.snapshot().Epoch, c.snapshot().Sequence}, [2]uint64{7, 1}, "primera")
	eq(t, c.snapshot().Origin, o.Origin, "origen")
	c.Tick(ms(500))
	eq(t, c.snapshot().Sequence, 2, "la bajada comparte contador")
	o = observation(ms(600), ms(600), 0.5)
	o.State.Session.ID = 2
	observe(t, c, o)
	eq(t, c.snapshot().Sequence, 3, "misma época")
	eq(t, c.snapshot().State.Cars[0].LastLapS, f64{}, "nada heredado")
	for _, declared := range []domain.SourceState{domain.SourceStateWaiting, domain.SourceStateStale, domain.SourceStateLive} {
		o.State.SourceState = declared
		observe(t, c, o)
		eq(t, c.snapshot().State.SourceState, declared, "estado declarado")
	}
}
