package core

import (
	"math"
	"testing"
	"time"

	"vantare/core/internal/domain"
)

var (
	nan  = math.NaN()
	inf  = math.Inf(1)
	ninf = math.Inf(-1)
)

func ms(v int) time.Duration { return time.Duration(v) * time.Millisecond }

func rel[T any](v T) domain.Quality[T] { return domain.Reliable(v) }
func est[T any](v T) domain.Quality[T] { return domain.Estimated(v) }
func old[T any](v T) domain.Quality[T] { return domain.Stale(v) }

func eq[T comparable](t *testing.T, got, want T, label string) {
	t.Helper()
	if got != want {
		t.Errorf("%s: %+v, se esperaba %+v", label, got, want)
	}
}

func near[Q domain.Quality[float64]](t *testing.T, got Q, want float64, label string) {
	t.Helper()
	q := domain.Quality[float64](got)
	if v, ok := q.Current(); !ok || math.Abs(v-want) > 1e-9 {
		t.Errorf("%s: %+v, se esperaba %v", label, q, want)
	}
}

// script entrega lo que se le encoló, sin ningún simulador.
type script []func() (domain.Observation, bool, error)

func (s *script) Poll(time.Duration) (domain.Observation, bool, error) {
	if len(*s) == 0 {
		return domain.Observation{}, false, nil
	}
	next := (*s)[0]
	*s = (*s)[1:]
	return next()
}
func (*script) FreshnessDetail(*domain.Snapshot) string { return "" }
func (*script) NextPoll() (time.Duration, bool)         { return 0, false }

func (s *script) push(o domain.Observation) {
	*s = append(*s, func() (domain.Observation, bool, error) { return o, true, nil })
}
func (s *script) fail(err error) {
	*s = append(*s, func() (domain.Observation, bool, error) { return domain.Observation{}, false, err })
}

func car(id, position uint32) domain.Car {
	return domain.Car{ID: domain.CarID(id), Position: rel(position), InPits: rel(false)}
}

// observation: tres coches en pista; el jugador es el 2.
func observation(at, source time.Duration, throttle float64) *domain.Observation {
	cars := []domain.Car{car(1, 1), car(2, 2), car(3, 3)}
	for i, x := range []float64{10, 0, -10} {
		cars[i].Pose = rel(domain.Pose{XM: x})
	}
	cars[1].GapLeader = rel(domain.GapTime(2))
	cars[2].GapLeader = rel(domain.GapTime(5))
	o := domain.DefaultObservation()
	o.Origin.SourceTime, o.Origin.HasSourceTime, o.Origin.ReceivedAt = source, true, at
	o.State = domain.State{
		SourceState: domain.SourceStateLive,
		Capabilities: domain.Capabilities{
			Positions: domain.CapabilityFresh, Gaps: domain.CapabilityFresh,
			Spatial: domain.CapabilityFresh, DriverInputs: domain.CapabilityFresh,
		},
		Cars:   cars,
		Player: &domain.Player{Car: 2, Telemetry: domain.Telemetry{Throttle: rel(throttle)}},
	}
	o.State.Session.Kind = rel(domain.SessionKind{Tag: domain.SessionKindRace})
	return &o
}

// lapPhoto es la foto base con la vuelta del jugador.
func lapPhoto(at time.Duration, lap uint32, level, distance, elapsed float64) *domain.Observation {
	o := observation(at, at, 0.5)
	c := &o.State.Cars[1]
	c.Laps, c.LapDistanceM, c.LapElapsedS = rel(lap), rel(distance), rel(elapsed)
	o.State.Player.Fuel.LevelL = rel(level)
	o.State.Session.TrackLengthM = rel(100.0)
	return o
}

// snapshot es la publicada sin copiar, solo para las pruebas internas.
func (c *Core) snapshot() *domain.Snapshot { return &c.current.Snapshot }

func observe(t *testing.T, c *Core, o *domain.Observation) {
	t.Helper()
	if err := c.Observe(o); err != nil {
		t.Fatal(err)
	}
}
