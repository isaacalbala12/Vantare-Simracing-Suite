package core_test

// Casos de native/runtime/tests/driving_situation.rs: valores de capturas
// reales y transiciones de reloj explícitas.

import (
	"reflect"
	"testing"
	"time"

	"vantare/core/internal/core"
	"vantare/core/internal/domain"
)

const (
	unknown = domain.DrivingSituationUnknown
	onTrack = domain.DrivingSituationOnTrack
	garage  = domain.DrivingSituationGarage
	paused  = domain.DrivingSituationPaused
)

func capture(t *testing.T, name string) domain.Observation {
	t.Helper()
	observation, ok, err := open(t, testdata+name, "1.4.0.0").Poll(0)
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	return observation
}

func see(t *testing.T, c *core.Core, o domain.Observation, at time.Duration) {
	t.Helper()
	o.Origin.ReceivedAt = at
	if err := c.Observe(&o); err != nil {
		t.Fatal(err)
	}
}

func situationIs(t *testing.T, c *core.Core, want domain.DrivingSituation, label string) {
	t.Helper()
	if got := c.Snapshot().State.DrivingSituation; got != want {
		t.Fatalf("%s: situación %d, se esperaba %d", label, got, want)
	}
}

const tick = time.Millisecond

func TestSanitizedGarageAndPitStayVisibleWithoutASignal(t *testing.T) {
	for _, tc := range []struct {
		name string
		want domain.DrivingSituation
	}{
		// Los dos primeros borraron mInGarageStall: no adivinar por el nombre.
		{"lmu-1.4-garage-fixture.bin", unknown},
		{"lmu-1.4-pit-fixture.bin", unknown},
		{"lmu-1.4-outlap-fixture.bin", onTrack},
		{"lmu-1.4-menu-fixture.bin", unknown},
	} {
		o := capture(t, tc.name)
		c := core.New(1562)
		see(t, c, o, 0)
		see(t, c, o, 250*tick)
		situationIs(t, c, tc.want, tc.name)
		c.Tick(500 * tick)
		situationIs(t, c, unknown, "el silencio no oculta")
	}
}

func TestScopeDoesNotCarryHidingIntoReconnectOrAnotherSession(t *testing.T) {
	c := core.New(1562)
	o := capture(t, "lmu-1.4-garage-fixture.bin")
	// Mutación del modelo para probar el ámbito: la captura no acredita garaje.
	o.State.DrivingSituation = garage
	see(t, c, o, 0)
	see(t, c, o, 250*tick)
	situationIs(t, c, garage, "confirmado")
	c.Tick(500 * tick)
	for _, step := range []struct {
		at      time.Duration
		source  time.Duration
		session domain.SessionID
		want    domain.DrivingSituation
	}{{501 * tick, 10, 0, unknown}, {751 * tick, 11, 0, garage}, {752 * tick, 12, 1, unknown}} {
		next := o
		next.Origin.SourceTime, next.Origin.HasSourceTime = step.source*time.Second, true
		next.State.Session.ID += step.session
		see(t, c, next, step.at)
		situationIs(t, c, step.want, "reconexión o sesión nueva")
	}
}

func TestPauseRetainsValuesAndRestoresOnResume(t *testing.T) {
	c := core.New(1562)
	live := capture(t, "lmu-1.4-outlap-fixture.bin")
	see(t, c, live, live.Origin.ReceivedAt)
	retained := *c.Snapshot().State.Player
	pause := live
	pause.State.SourceState = domain.SourceStatePaused
	see(t, c, pause, tick)
	see(t, c, pause, 251*tick)
	situationIs(t, c, paused, "pausa")
	if !reflect.DeepEqual(*c.Snapshot().State.Player, retained) {
		t.Fatal("la pausa cambia al jugador")
	}
	live.Origin.SourceTime, live.Origin.HasSourceTime = 10*time.Second, true
	see(t, c, live, 252*tick)
	situationIs(t, c, onTrack, "reanudar")
}

func TestAFrozenPauseSettlesOnTheCoreClock(t *testing.T) {
	c := core.New(1562)
	o := capture(t, "lmu-1.4-outlap-fixture.bin")
	o.State.SourceState = domain.SourceStatePaused
	see(t, c, o, 0)
	sequence, origin := c.Snapshot().Sequence, c.Snapshot().Origin
	c.Tick(249 * tick)
	if c.Snapshot().Sequence != sequence {
		t.Fatal("publica antes de tiempo")
	}
	c.Tick(250 * tick)
	situationIs(t, c, paused, "asentada")
	c.Tick(499 * tick)
	if c.Snapshot().Sequence != sequence+1 || c.Snapshot().Origin != origin {
		t.Fatal("asentar no es otra adquisición")
	}
	c.Tick(500 * tick)
	situationIs(t, c, unknown, "silencio")
}
