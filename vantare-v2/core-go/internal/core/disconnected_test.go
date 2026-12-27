package core

import (
	"testing"
	"time"

	"vantare/core/internal/domain"
)

type gameSource struct {
	observation domain.Observation
	ok          bool
	err         error
}

func (g *gameSource) Poll(time.Duration) (domain.Observation, bool, error) {
	return g.observation, g.ok, g.err
}
func (*gameSource) NextPoll() (time.Duration, bool)         { return 0, false }
func (*gameSource) FreshnessDetail(*domain.Snapshot) string { return "" }

// Lo que la grabación no puede sacar de la foto: en el menú el estado Waiting
// dura medio segundo, y con el juego cerrado la foto conserva los coches.
func TestMenuTurnsStaleAndAClosedGameStaysDisconnected(t *testing.T) {
	c := New(1)
	defer c.Close()
	source := &gameSource{ok: true, observation: domain.Observation{
		Origin: domain.Origin{Source: domain.Source{Simulator: "lmu"}, HasSourceTime: true},
		State:  domain.State{SourceState: domain.SourceStateWaiting},
	}}
	step := func(at time.Duration) domain.SourceState {
		t.Helper()
		source.observation.Origin.ReceivedAt = at
		if err := c.Step(source, at); err != nil && err != domain.ErrDisconnected {
			t.Fatal(err)
		}
		var photo domain.Photo
		c.Latest(&photo)
		return photo.Snapshot.State.SourceState
	}
	step(0)
	source.ok = false
	if got := step(time.Second); got != domain.SourceStateStale || c.Disconnected() {
		t.Fatal("menú:", got, c.Disconnected())
	}
	source.err = domain.ErrDisconnected
	step(2 * time.Second)
	if !c.Disconnected() {
		t.Fatal("juego cerrado sin avisar")
	}
	// Reabierto pero sin lectura todavía: la foto sigue siendo la de antes.
	source.err = nil
	step(3 * time.Second)
	if !c.Disconnected() {
		t.Fatal("se da por vuelto sin ninguna lectura")
	}
	source.ok = true
	step(4 * time.Second)
	if c.Disconnected() {
		t.Fatal("sigue desconectado con datos")
	}
}
