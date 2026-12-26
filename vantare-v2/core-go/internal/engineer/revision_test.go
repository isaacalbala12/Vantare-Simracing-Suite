package engineer

import (
	"bytes"
	"path/filepath"
	"testing"
	"time"

	"vantare/core/internal/domain"
	"vantare/core/internal/ipc"
)

// Con el juego cerrado siguen llegando fotos sin fuente: no cortan una prueba de voz.
func TestPreviewSurvivesPhotosWithoutTheGame(t *testing.T) {
	r := radio(t, LocaleEs, "fixture")
	voice := &countedVoice{}
	r.voice = voice
	configure(t, r, func(c *ipc.EngineerSettings2) { c.Volume = 100 })
	var out bytes.Buffer
	for _, source := range []domain.SourceState{domain.SourceStateWaiting, domain.SourceStateLost, domain.SourceStateStale} {
		s := fuelSession(1, 1)
		s.State.SourceState = source
		ingest(t, r, s, Applied{}, 0, &out)
		if got := r.Preview("fuel.low_1l", 0); got != ipc.PreviewPlayed || voice.until == 0 {
			t.Fatal(source, got)
		}
		for range 3 {
			s.Sequence++
			ingest(t, r, s, Applied{}, ms, &out)
		}
		if voice.until == 0 {
			t.Error("cortada", source)
		}
		check(t, r.Clear())
	}
}

// Fuera de pista la tecla es del resto de programas.
func TestMuteKeyIsHeldOnlyWithTheGame(t *testing.T) {
	r := radio(t, LocaleEs, "fixture")
	local := NewLocal(filepath.Join(t.TempDir(), "engineer.json"), DefaultSettings(), "")
	keys := &fakeKeyboard{}
	local.mute.keys = keys
	configure(t, r, func(c *ipc.EngineerSettings2) { c.MuteKey = "f5" })
	check(t, local.Keyboard(r, true, time.Now()))
	if len(keys.calls) != 0 || local.status.Mute.State != ipc.MuteKeyWaiting {
		t.Fatal("cogida sin juego", keys.calls, local.status.Mute)
	}
	var out bytes.Buffer
	s := fuelSession(1, 1)
	ingest(t, r, s, Applied{}, 0, &out)
	check(t, local.Keyboard(r, true, time.Now()))
	if local.status.Mute.State != ipc.MuteKeyRegistered {
		t.Fatal(local.status.Mute)
	}
	check(t, r.Clear())
	check(t, local.Keyboard(r, true, time.Now()))
	if local.mute.held || local.status.Mute.State != ipc.MuteKeyWaiting {
		t.Fatal("sigue cogida", local.status.Mute)
	}
}

// Ocupada por otro programa, se vuelve a probar sin que nadie toque los ajustes.
func TestMuteKeyIsRetriedWhenItIsFreed(t *testing.T) {
	keys := &fakeKeyboard{busy: true}
	mute := muteKey{keys: keys}
	start := time.Now()
	mute.apply("f5", start)
	mute.apply("f5", start.Add(time.Second))
	if mute.state != ipc.MuteKeyInUse || len(keys.calls) != 1 {
		t.Fatal(mute.state, keys.calls)
	}
	keys.busy = false
	mute.apply("f5", start.Add(muteRetry))
	if mute.state != ipc.MuteKeyRegistered || len(keys.calls) != 2 {
		t.Fatal(mute.state, keys.calls)
	}
}

// Callado en pista y ya fuera del juego, «Probar la voz» suena.
func TestPreviewIsHeardOnceTheGameIsGone(t *testing.T) {
	r := radio(t, LocaleEs, "fixture")
	r.voice = &countedVoice{}
	configure(t, r, func(c *ipc.EngineerSettings2) { c.Volume = 100 })
	var out bytes.Buffer
	s := fuelSession(1, 1)
	ingest(t, r, s, Applied{}, 0, &out)
	check(t, r.ToggleMute())
	if got := r.Preview("fuel.low_1l", 0); got != ipc.PreviewMuted {
		t.Fatal("en pista", got)
	}
	check(t, r.Clear())
	if got := r.Preview("fuel.low_1l", 0); got != ipc.PreviewPlayed || !r.muted {
		t.Fatal("fuera", got, r.muted)
	}
}
