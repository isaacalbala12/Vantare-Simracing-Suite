package auto

// Las dos grabaciones reales detrás de la fuente automática y del núcleo:
// LMU → cerrado → ACC → cerrado → LMU. Cada tramo tiene que ser lo mismo que un
// núcleo recién arrancado leyendo ese juego: nada del anterior sobrevive.

import (
	"errors"
	"testing"
	"time"

	"vantare/core/internal/acc"
	"vantare/core/internal/core"
	"vantare/core/internal/domain"
	"vantare/core/internal/ipc"
	"vantare/core/internal/lmu"
)

const testdata = "../../../testdata/"

// tape reproduce una grabación como un juego en vivo que empieza en su primer
// sondeo.
type tape struct {
	replay  Source
	open    func() bool
	start   time.Duration
	started bool
}

func newTape(t *testing.T, game Game, open func() bool) *tape {
	t.Helper()
	var replay Source
	var err error
	if game == ACC {
		replay, err = acc.OpenReplay(testdata + "acc/acc-sesion-udp-20260929.tar.gz")
	} else {
		replay, err = lmu.OpenReplay(testdata + "rust-port/lmu47-high-rate-60s.tar.gz")
	}
	if err != nil {
		t.Fatal(err)
	}
	return &tape{replay: replay, open: open}
}

func (p *tape) Poll(now time.Duration) (domain.Observation, bool, error) {
	if !p.open() {
		return domain.Observation{}, false, domain.ErrDisconnected
	}
	if !p.started {
		p.start, p.started = now, true
	}
	o, ok, err := p.replay.Poll(now - p.start)
	o.Origin.ReceivedAt += p.start
	return o, ok, err
}

func (p *tape) FreshnessDetail(s *domain.Snapshot) string { return p.replay.FreshnessDetail(s) }
func (p *tape) NextPoll() (time.Duration, bool)           { return 0, false }
func (p *tape) Close() error                              { return p.replay.Close() }

// photo es la foto sin lo que depende de cuánto lleva el proceso en marcha.
func photo(c *core.Core, dst *[]byte, keepSession bool) (string, domain.Snapshot) {
	var p domain.Photo
	c.Latest(&p)
	s := p.Snapshot
	s.Sequence = 0
	if !keepSession {
		s.State.Session.ID = 0
	}
	*dst = ipc.AppendSnapshot((*dst)[:0], &s, ipc.All())
	return string(*dst), p.Snapshot
}

func TestRecordingsSwitchWithoutCarryingAnythingOver(t *testing.T) {
	var running [2]bool
	var now time.Duration
	a := newAuto(func(game Game) Source {
		return newTape(t, game, func() bool { return running[game] })
	}, func() ([2]bool, bool) { return running, true })
	defer a.Close()
	c := core.New(7)
	defer c.Close()

	var buffer, other []byte
	var sessions []domain.SessionID
	const step, stretch = 5 * time.Millisecond, 8 * time.Second
	for phase, open := range []Game{LMU, -1, ACC, -1, LMU} {
		running = [2]bool{open == LMU, open == ACC}
		var alone *core.Core
		var direct *tape
		compared, stale := 0, false
		for end := now + stretch; now < end; now += step {
			err := c.Step(a, now)
			if err != nil && !errors.Is(err, domain.ErrDisconnected) {
				t.Fatal(phase, err)
			}
			if open < 0 {
				var p domain.Photo
				c.Latest(&p)
				stale = p.State.SourceState == domain.SourceStateStale
				continue
			}
			if a.active == nil {
				continue
			}
			if direct == nil {
				// El núcleo de referencia arranca con el mismo primer sondeo.
				direct = newTape(t, open, func() bool { return true })
				alone = core.New(7)
				defer alone.Close()
				defer direct.Close()
			}
			if err := alone.Step(direct, now); err != nil {
				t.Fatal(phase, err)
			}
			// El primer tramo es LMU solo: idéntico hasta el número de sesión.
			got, snapshot := photo(c, &buffer, phase == 0)
			want, reference := photo(alone, &other, phase == 0)
			if reference.Sequence == 0 {
				continue
			}
			if got != want {
				t.Fatalf("tramo %d, a los %v: la foto no es la de un núcleo recién arrancado\n%s\n%s", phase, now, got, want)
			}
			compared++
			if compared == 1 {
				sessions = append(sessions, snapshot.State.Session.ID)
			}
			if phase == 0 && snapshot.State.Session.ID != reference.State.Session.ID {
				t.Fatal("LMU solo cambia el número de sesión")
			}
		}
		if open < 0 && !stale {
			t.Fatalf("tramo %d: con todo cerrado la foto no se da por caída", phase)
		}
		if open >= 0 {
			t.Logf("tramo %d (%s): %d fotos iguales", phase, names[open], compared)
			if compared < 500 {
				t.Fatalf("tramo %d: solo %d fotos", phase, compared)
			}
		}
	}
	if len(sessions) != 3 || sessions[1] <= sessions[0] || sessions[2] <= sessions[1] {
		t.Fatalf("sesiones %v", sessions)
	}
}
