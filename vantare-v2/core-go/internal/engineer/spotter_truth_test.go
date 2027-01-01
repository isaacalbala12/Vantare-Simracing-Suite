package engineer

import (
	"bytes"
	"fmt"
	"math/rand/v2"
	"slices"
	"testing"
	"time"

	"vantare/core/internal/domain"
	"vantare/core/internal/ipc"
)

// La demostración de la revisión: «izquierda», llega otro por la derecha, se va,
// y «uno a cada lado» no puede empezar.
func TestAWaitingSideCallNeverStartsAlreadyFalse(t *testing.T) {
	k := newLane(t)
	k.run(500*ms, true, false)
	k.run(750*ms, true, true)
	k.run(3*time.Second, true, false)
	if !slices.Equal(noStill(k.voice.intents), []Intent{CarLeft}) {
		t.Fatal(k.voice.intents, k.starts)
	}
}

// El coche que se va mientras su aviso espera turno.
func TestACarThatLeavesWhileItsCallWaitsIsNotCalled(t *testing.T) {
	k := newLane(t)
	k.run(500*ms, true, false)
	k.run(750*ms, false, true) // cambia de lado mientras suena «izquierda»
	k.run(3*time.Second, false, false)
	if !slices.Equal(noStill(k.voice.intents), []Intent{CarLeft}) {
		t.Fatal(k.voice.intents, k.starts)
	}
}

// Lo último que se oyó sigue siendo verdad: no se repite. Un coche que vuelve
// después de dejar el lado libre sí se dice.
func TestWhatWasJustHeardIsNotRepeated(t *testing.T) {
	k := newLane(t)
	k.run(500*ms, true, false)
	k.run(600*ms, true, true) // el segundo se va antes de poder decirlo
	k.run(3*time.Second, true, false)
	if !slices.Equal(noStill(k.voice.intents), []Intent{CarLeft}) {
		t.Fatal("repite", k.voice.intents, k.starts)
	}
	k.run(time.Second, false, false)
	k.run(time.Second, true, false)
	if !slices.Equal(noStill(k.voice.intents), []Intent{CarLeft, CarLeft}) {
		t.Fatal("un coche nuevo", k.voice.intents, k.starts)
	}
}

// Tráfico al azar con semilla fija: ningún aviso de lado empieza siendo falso ni
// repite lo recién oído, y ninguno espera más que un clip, los 500 ms que se
// aguanta un hueco y una foto.
func TestRandomTrafficNeverHearsAFalseSideCall(t *testing.T) {
	for _, clip := range []time.Duration{800 * ms, 1500 * ms} {
		r, voice := voiced(t, LocaleEs)
		r.voice = sized{voice, clip}
		k := &lane{t: t, r: r, voice: voice, s: moving()}
		random := rand.New(rand.NewPCG(7, 3049))
		var on [2]bool
		var until [2]time.Duration
		var free [2]time.Duration // cuánto lleva libre cada lado
		var open [2]bool          // quedó libre lo suficiente desde el último aviso
		var total, false_, repeated int
		var worst time.Duration
		var last Intent
		var lastAt time.Duration
		for k.at < 20*time.Minute {
			for side := range on {
				if k.at >= until[side] {
					on[side], until[side] = !on[side], k.at+time.Duration(1+random.IntN(50))*50*ms
				}
				if on[side] {
					free[side] = 0
				} else if free[side] += 50 * ms; free[side] >= 500*ms {
					open[side] = true
				}
			}
			before := len(voice.intents)
			k.run(50*ms, on[0], on[1])
			if len(voice.intents) == before {
				continue
			}
			intent, at := voice.intents[before], k.at-50*ms
			total++
			truth := map[[2]bool]Intent{{true, false}: CarLeft, {false, true}: CarRight, {true, true}: ThreeWide}[on]
			if intent != truth {
				false_++
			}
			opened := intent == CarLeft && open[0] || intent == CarRight && open[1] || intent == ThreeWide && (open[0] || open[1])
			if intent == last && !opened && at-lastAt < 5*time.Second {
				repeated++
			}
			last, lastAt, open = intent, at, [2]bool{}
			worst = max(worst, at-r.sounding.CreatedAt)
		}
		t.Log(fmt.Sprintf("clip %v: %d avisos, %d falsos al empezar, %d repetidos, espera máxima %v", clip, total, false_, repeated, worst))
		if total < 300 || false_ != 0 || repeated != 0 || worst > clip+spotterClear+50*ms {
			t.Error("tráfico", clip)
		}
	}
}

// sized es una voz cuyos clips duran lo que se diga.
type sized struct {
	*takes
	length time.Duration
}

func (v sized) clip(Locale, Intent, uint8) (time.Duration, error) { return v.length, nil }
func (v sized) play(l Locale, i Intent, variant, volume, noise uint8, now time.Duration) (bool, error) {
	played, err := v.takes.play(l, i, variant, volume, noise, now)
	v.takes.until = now + v.length
	return played, err
}

// Con el juego abierto y en carrera, parada o sin saber la sesión, la prueba de
// radio no suena; sin juego, siempre.
func TestRadioCheckIsBusyWheneverARaceMayBeOn(t *testing.T) {
	kind := func(tag domain.SessionKindTag) domain.Quality[domain.SessionKind] {
		return domain.Reliable(domain.SessionKind{Tag: tag})
	}
	race, practice := kind(domain.SessionKindRace), kind(domain.SessionKindPractice)
	type step struct {
		state domain.SourceState
		kind  domain.Quality[domain.SessionKind]
	}
	for name, c := range map[string]struct {
		photos []step
		after  time.Duration // desde la última foto hasta pedirla
		change bool          // cambiar un ajuste justo antes
		want   ipc.PreviewResult
	}{
		"sin juego":              {nil, 0, false, ipc.PreviewPlayed},
		"en el menú":             {[]step{{domain.SourceStateLive, race}, {domain.SourceStateWaiting, race}}, 0, false, ipc.PreviewPlayed},
		"cerrado desde el menú":  {[]step{{domain.SourceStateLive, race}, {domain.SourceStateWaiting, race}, {domain.SourceStateStale, race}}, time.Second, false, ipc.PreviewPlayed},
		"práctica":               {[]step{{domain.SourceStateLive, practice}}, 0, false, ipc.PreviewPlayed},
		"carrera":                {[]step{{domain.SourceStateLive, race}}, 0, false, ipc.PreviewBusy},
		"carrera en pausa":       {[]step{{domain.SourceStateLive, race}, {domain.SourceStatePaused, race}}, 0, false, ipc.PreviewBusy},
		"carrera congelada":      {[]step{{domain.SourceStateLive, race}}, 2 * time.Second, false, ipc.PreviewBusy},
		"foto caducada":          {[]step{{domain.SourceStateLive, race}, {domain.SourceStateStale, domain.Quality[domain.SessionKind]{}}}, time.Second, false, ipc.PreviewBusy},
		"recién cambiado":        {[]step{{domain.SourceStateLive, race}}, 0, true, ipc.PreviewBusy},
		"sin saber la sesión":    {[]step{{domain.SourceStateLive, domain.Quality[domain.SessionKind]{}}}, 0, false, ipc.PreviewBusy},
		"juego muerto hace rato": {[]step{{domain.SourceStateLive, race}}, time.Minute, false, ipc.PreviewPlayed},
	} {
		r, voice := voiced(t, LocaleEs)
		s, out := photo(), &bytes.Buffer{}
		at := time.Duration(0)
		for i, p := range c.photos {
			s.Sequence++
			s.State.SourceState, s.State.Session.Kind = p.state, p.kind
			at = time.Duration(i) * 100 * ms
			ingest(t, r, s, Applied{}, at, out)
		}
		at += c.after
		check(t, r.Tick(at, out))
		if c.change {
			configure(t, r, func(s *ipc.EngineerSettings2) { s.Volume = 50 })
		}
		check(t, voice.stop())
		if got := r.Preview("radio.check", at); got != c.want {
			t.Error(name, got)
		}
	}
}
