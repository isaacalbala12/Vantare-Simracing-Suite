package engineer

import (
	"bytes"
	"slices"
	"testing"

	"vantare/core/internal/domain"
	"vantare/core/internal/ipc"
)

// Con dos grabaciones del mismo texto se rota por grabación y el texto no suena
// dos veces seguidas.
func TestTwoTakesOfTheSameTextAreNotSaidInARow(t *testing.T) {
	for seed := range uint64(50) {
		d := newDecks(seed)
		var last string
		for range 20 {
			var batch []uint8
			for range Variants {
				v, ok := d.peek(RadioCheck, 0)
				d.spend(RadioCheck, v)
				text := RadioCheck.variantText(LocaleEs, v)
				if !ok || text == last {
					t.Fatal("semilla", seed, "repite", text)
				}
				batch, last = append(batch, v), text
			}
			slices.Sort(batch)
			if !slices.Equal(batch, []uint8{1, 2, 3, 4, 5}) {
				t.Fatal("semilla", seed, "tanda", batch)
			}
		}
	}
}

// La prueba de radio solo suena cuando se pide, y nunca en carrera.
func TestRadioCheckOnlySoundsWhenAskedAndNeverRacing(t *testing.T) {
	r, voice := voiced(t, LocaleEs)
	if slices.Contains(Intents, RadioCheck) {
		t.Fatal("no es un aviso de carrera")
	}
	var heard []uint8
	for i := range Variants {
		if got := r.Preview("radio.check", 0); got != ipc.PreviewPlayed {
			t.Fatal(i, got)
		}
		check(t, voice.stop())
		heard = append(heard, voice.variants[len(voice.variants)-1])
	}
	slices.Sort(heard)
	if !slices.Equal(heard, []uint8{1, 2, 3, 4, 5}) {
		t.Fatal("cada prueba, otra grabación", heard)
	}
	s := photo()
	s.State.Session.Kind = domain.Reliable(domain.SessionKind{Tag: domain.SessionKindRace})
	var out bytes.Buffer
	ingest(t, r, s, Applied{}, 0, &out)
	if got := r.Preview("radio.check", 0); got != ipc.PreviewBusy || len(voice.variants) != Variants {
		t.Fatal("en carrera", got)
	}
}

// Sin grabar todavía, la prueba dice que falta y el paquete de carrera sigue
// completo.
func TestRadioCheckWithoutClipsBreaksNothing(t *testing.T) {
	r, voice := voiced(t, LocaleEs)
	for v := range uint8(Variants) {
		voice.gone[v+1] = true
	}
	if got := r.Preview("radio.check", 0); got != ipc.PreviewMissing {
		t.Fatal(got)
	}
}
