package engineer

import (
	"bytes"
	"slices"
	"testing"
	"time"

	"vantare/core/internal/domain"
)

// lane pone los coches de los lados sobre una radio con clips de 1,5 s.
type lane struct {
	t     *testing.T
	r     *Radio
	voice *takes
	s     *domain.Snapshot
	at    time.Duration
	out   bytes.Buffer
	// starts es cuándo empezó cada aviso.
	starts []time.Duration
}

type brief struct{ *takes }

const briefClip = 1500 * ms

func (v brief) clip(Locale, Intent, uint8) (time.Duration, error) { return briefClip, nil }
func (v brief) play(l Locale, i Intent, variant, volume, noise uint8, now time.Duration) (bool, error) {
	played, err := v.takes.play(l, i, variant, volume, noise, now)
	v.takes.until = now + briefClip
	return played, err
}

func newLane(t *testing.T) *lane {
	r, voice := voiced(t, LocaleEs)
	r.voice = brief{voice}
	return &lane{t: t, r: r, voice: voice, s: moving()}
}

// run avanza d de 50 en 50 ms con un coche en cada lado que se diga.
func (k *lane) run(d time.Duration, left, right bool) {
	k.t.Helper()
	k.s.State.Cars = k.s.State.Cars[:1]
	for id, side := range map[domain.CarID]struct {
		on bool
		y  float64
	}{2: {left, 3}, 3: {right, -3}} {
		if side.on {
			k.s.State.Cars = append(k.s.State.Cars, domain.Car{ID: id, Pose: domain.Reliable(domain.Pose{YM: side.y}),
				VelocityMps: domain.Reliable([2]float64{40, 0}), InPits: domain.Reliable(false)})
		}
	}
	for end := k.at + d; k.at < end; k.at += 50 * ms {
		k.s.Sequence++
		said := len(k.voice.intents)
		ingest(k.t, k.r, k.s, Applied{}, k.at, &k.out)
		if len(k.voice.intents) > said {
			k.starts = append(k.starts, k.at)
		}
	}
}

func (k *lane) cut() (n int) {
	for _, d := range k.r.history {
		if d.Audio == "cancelled" {
			n++
		}
	}
	return n
}

func TestASideCallFinishesAndTheNextOneFollows(t *testing.T) {
	k := newLane(t)
	k.run(500*ms, true, false)
	k.run(3*time.Second, true, true)
	if !slices.Equal(k.voice.intents, []Intent{CarLeft, ThreeWide}) || k.cut() != 0 {
		t.Fatal("cortado", k.voice.intents, k.cut())
	}
	// Justo detrás: en la primera foto en la que el anterior ya acabó.
	if wait := k.starts[1] - briefClip; wait < 0 || wait > 50*ms {
		t.Fatal("hueco", wait, k.starts)
	}
}

func TestASideCallJustStartedIsStillCut(t *testing.T) {
	k := newLane(t)
	k.run(100*ms, true, false)
	k.run(time.Second, true, true)
	if !slices.Equal(k.voice.intents, []Intent{CarLeft, ThreeWide}) || k.cut() != 1 || k.starts[1] > 200*ms {
		t.Fatal(k.voice.intents, k.cut(), k.starts)
	}
}

// Lo que espera detrás se comprueba al empezar: manda lo último.
func TestOnlyTheLatestSideIsSaidAfter(t *testing.T) {
	k := newLane(t)
	k.run(500*ms, true, false)
	k.run(300*ms, true, true)
	k.run(3*time.Second, false, true)
	if !slices.Equal(k.voice.intents, []Intent{CarLeft, CarRight}) || k.cut() != 0 {
		t.Fatal(k.voice.intents, k.cut())
	}
	// Si vuelve a ser lo que ya suena, no hay nada que añadir.
	k = newLane(t)
	k.run(500*ms, true, false)
	k.run(100*ms, false, true)
	k.run(3*time.Second, true, false)
	if !slices.Equal(k.voice.intents, []Intent{CarLeft}) || k.cut() != 0 {
		t.Fatal("repite", k.voice.intents, k.cut())
	}
}

// Si ya no hay nadie, se corta como antes.
func TestASideCallIsCutWhenNobodyIsLeft(t *testing.T) {
	k := newLane(t)
	k.run(500*ms, true, false)
	k.run(time.Second, false, false)
	if k.cut() != 1 {
		t.Fatal(k.voice.intents, k.cut())
	}
}
