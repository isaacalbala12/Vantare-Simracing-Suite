package auto

// Las reglas de elección, con juegos simulados: nada abre ningún proceso.

import (
	"errors"
	"slices"
	"testing"
	"time"

	"vantare/core/internal/domain"
)

const ms = time.Millisecond

// fakeGame es el adaptador de un juego simulado. memory es lo que hace ACC con
// SimHub delante: sigue «presente» y callado con el juego cerrado.
type fakeGame struct {
	world   *world
	game    Game
	session domain.SessionID
	polls   int
	closed  bool
}

type world struct {
	open    [2]bool
	driving [2]bool
	memory  bool // el adaptador no nota que el juego se ha cerrado
	made    []*fakeGame
	looks   []time.Duration
	auto    *Auto
	now     time.Duration
}

func newWorld() *world {
	w := &world{}
	w.auto = newAuto(func(game Game) Source {
		s := &fakeGame{world: w, game: game, session: 1}
		w.made = append(w.made, s)
		return s
	}, func() ([2]bool, bool) {
		w.looks = append(w.looks, w.now)
		return w.open, true
	})
	return w
}

var names = [2]string{"lmu", "acc"}

func (f *fakeGame) Poll(now time.Duration) (domain.Observation, bool, error) {
	f.polls++
	if f.closed {
		f.world.auto.closed = true // hace fallar la prueba: se leyó algo cerrado
	}
	if !f.world.open[f.game] {
		if f.world.memory {
			return domain.Observation{}, false, nil
		}
		return domain.Observation{}, false, domain.ErrDisconnected
	}
	state := domain.State{SourceState: domain.SourceStateLive, Session: domain.Session{ID: f.session},
		Player: &domain.Player{Car: 1}, Cars: []domain.Car{{ID: 1, InPits: domain.Reliable(!f.world.driving[f.game])}}}
	return domain.Observation{Origin: domain.Origin{Source: domain.Source{Simulator: names[f.game]}, ReceivedAt: now}, State: state}, true, nil
}

func (f *fakeGame) FreshnessDetail(*domain.Snapshot) string { return names[f.game] }
func (f *fakeGame) NextPoll() (time.Duration, bool)         { return f.world.now + 8*ms, true }
func (f *fakeGame) Close() error                            { f.closed = true; return nil }

type seen struct {
	sim     string
	session domain.SessionID
	err     error
}

// run avanza de 10 en 10 ms y devuelve cada cambio de juego o de sesión.
func (w *world) run(t *testing.T, d time.Duration) []seen {
	t.Helper()
	var changes []seen
	for end := w.now + d; w.now < end; w.now += 10 * ms {
		o, ok, err := w.auto.Poll(w.now)
		s := seen{err: err}
		if ok {
			s = seen{sim: o.Origin.Source.Simulator, session: o.State.Session.ID}
		} else if err == nil {
			continue
		}
		if len(changes) == 0 || changes[len(changes)-1] != s {
			changes = append(changes, s)
		}
	}
	if w.auto.closed {
		t.Fatal("se leyó un adaptador cerrado")
	}
	return changes
}

func (w *world) polls(game Game) (n int) {
	for _, s := range w.made {
		if s.game == game {
			n += s.polls
		}
	}
	return n
}

func expect(t *testing.T, got []seen, want ...seen) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("cambios %+v, se esperaban %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("cambio %d: %+v, se esperaba %+v (todos %+v)", i, got[i], want[i], got)
		}
	}
}

var closed = seen{err: domain.ErrDisconnected}

func TestNothingOpenLooksOnceASecondAndMakesNoAdapter(t *testing.T) {
	w := newWorld()
	expect(t, w.run(t, 3500*ms), closed)
	if len(w.made) != 0 || len(w.looks) != 4 {
		t.Fatalf("%d adaptadores, miradas %v", len(w.made), w.looks)
	}
	if next, ok := w.auto.NextPoll(); !ok || next != 4*time.Second {
		t.Fatal(next, ok)
	}
}

func TestADrivingGameIsReadAtItsOwnPaceAndNothingElseIsTouched(t *testing.T) {
	w := newWorld()
	w.open[LMU], w.driving[LMU] = true, true
	expect(t, w.run(t, 100*ms), seen{sim: "lmu", session: 1})
	looks := len(w.looks)
	// El otro se abre, pero con LMU dando datos no se mira.
	w.open[ACC], w.driving[ACC] = true, true
	expect(t, w.run(t, 10*time.Second), seen{sim: "lmu", session: 1})
	if len(w.looks) != looks || w.polls(ACC) != 0 || len(w.made) != 1 {
		t.Fatalf("miradas %d, lecturas de ACC %d, adaptadores %d", len(w.looks)-looks, w.polls(ACC), len(w.made))
	}
	if next, _ := w.auto.NextPoll(); next != w.now+8*ms {
		t.Fatal(next, w.now)
	}
}

func TestClosingOneAndOpeningTheOtherIsANewSessionEveryTime(t *testing.T) {
	w := newWorld()
	w.open[LMU], w.driving = true, [2]bool{true, true}
	var all []seen
	all = append(all, w.run(t, time.Second)...)
	for _, open := range [][2]bool{{false, false}, {false, true}, {false, false}, {true, false}} {
		w.open = open
		all = append(all, w.run(t, 5*time.Second)...)
	}
	// Con todo cerrado y en la vuelta, los números de sesión no se repiten.
	expect(t, slices.Compact(all), seen{sim: "lmu", session: 1}, closed, seen{sim: "acc", session: 3}, closed, seen{sim: "lmu", session: 5})
	for _, s := range w.made[:len(w.made)-1] {
		if !s.closed {
			t.Fatalf("quedó abierto el adaptador de %s", names[s.game])
		}
	}
}

func TestMemoryLeftAliveDoesNotKeepAClosedGame(t *testing.T) {
	w := newWorld()
	w.memory = true
	w.open[ACC], w.driving = true, [2]bool{true, true}
	expect(t, w.run(t, time.Second), seen{sim: "acc", session: 1})
	w.open[ACC] = false
	// Callado y sin proceso: desconectado, aunque el adaptador no lo note.
	expect(t, w.run(t, 5*time.Second), closed)
	if w.auto.active != nil {
		t.Fatal("sigue activo")
	}
	// Y no impide que entre el otro, tampoco sin pasar por «todo cerrado».
	w.open[ACC] = true
	w.run(t, 2*time.Second)
	w.open = [2]bool{true, false}
	got := w.run(t, 5*time.Second)
	if len(got) != 1 || got[0].sim != "lmu" {
		t.Fatalf("%+v", got)
	}
}

func TestWithBothOpenTheDrivingOneRulesAndDoesNotFlap(t *testing.T) {
	w := newWorld()
	w.open = [2]bool{true, true}
	w.driving[ACC] = true
	// Empieza LMU, en boxes; a los dos segundos gana el que conduce.
	expect(t, w.run(t, 10*time.Second), seen{sim: "lmu", session: 1}, seen{sim: "acc", session: 3})
	// LMU se pone a conducir: ACC sigue mandando mientras conduzca.
	w.driving[LMU] = true
	lmu := w.polls(LMU)
	expect(t, w.run(t, 10*time.Second), seen{sim: "acc", session: 3})
	if w.polls(LMU) != lmu {
		t.Fatalf("se sondeó LMU %d veces con ACC conduciendo", w.polls(LMU)-lmu)
	}
	// Una parada corta no cambia nada.
	w.driving[ACC] = false
	expect(t, w.run(t, 1500*ms), seen{sim: "acc", session: 3})
	w.driving[ACC] = true
	expect(t, w.run(t, 5*time.Second), seen{sim: "acc", session: 3})
	// Parado de verdad y el otro conduciendo: cambia una vez.
	w.driving[ACC] = false
	expect(t, w.run(t, 10*time.Second), seen{sim: "acc", session: 3}, seen{sim: "lmu", session: 5})
	// Los dos parados: se queda donde está.
	w.driving = [2]bool{}
	expect(t, w.run(t, 20*time.Second), seen{sim: "lmu", session: 5})
}

func TestTheRivalIsDroppedWhenItCloses(t *testing.T) {
	w := newWorld()
	w.open = [2]bool{true, true}
	w.run(t, 3*time.Second)
	if w.auto.other == nil {
		t.Fatal("sin candidato con los dos abiertos")
	}
	w.open[ACC] = false
	w.run(t, 2*time.Second)
	if w.auto.other != nil || !w.made[1].closed {
		t.Fatal("el candidato cerrado sigue")
	}
}

type damaged struct {
	fakeGame
	want bool
}

func (d *damaged) WantDamage(want bool) { d.want = want }

func TestDamageDemandReachesTheAdapterEvenIfItOpensLater(t *testing.T) {
	var made *damaged
	w := &world{open: [2]bool{true, false}}
	a := newAuto(func(Game) Source {
		made = &damaged{fakeGame: fakeGame{world: w, session: 1}}
		return made
	}, func() ([2]bool, bool) { return w.open, true })
	w.auto = a
	a.WantDamage(true)
	_, _, _ = a.Poll(0)
	if made == nil || !made.want {
		t.Fatal("la demanda no llegó")
	}
	a.WantDamage(false)
	if made.want {
		t.Fatal("la retirada no llegó")
	}
	_ = a.Close()
	if _, _, err := a.Poll(ms); !errors.Is(err, domain.ErrDisconnected) || !made.closed {
		t.Fatal(err)
	}
	if _, ok := a.NextPoll(); ok {
		t.Fatal("sigue pidiendo")
	}
}

func TestLookingAtProcessesNeverBlocksTheLoop(t *testing.T) {
	release := make(chan struct{})
	fail := false
	look := background(func() (bool, bool, error) {
		<-release
		if fail {
			return false, false, errors.New("no se pudo")
		}
		return false, true, nil
	})
	wait := func() ([2]bool, bool) {
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(ms) {
			if open, ready := look(); ready {
				return open, true
			}
		}
		return [2]bool{}, false
	}
	start := time.Now()
	for range 3 {
		if _, ready := look(); ready {
			t.Fatal("respuesta antes de tiempo")
		}
	}
	if time.Since(start) > time.Second {
		t.Fatal("la mirada bloquea")
	}
	release <- struct{}{}
	if open, ready := wait(); !ready || open != [2]bool{false, true} {
		t.Fatal(open, ready)
	}
	fail = true
	look()
	release <- struct{}{}
	time.Sleep(50 * ms)
	if _, ready := look(); ready {
		t.Fatal("un fallo al mirar no decide nada")
	}
}
