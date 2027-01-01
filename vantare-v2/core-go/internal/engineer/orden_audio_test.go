package engineer

import (
	"slices"
	"strings"
	"testing"
	"time"
)

type vozConFallo struct {
	brief
	attempts []time.Duration
	failures int
}

func (v *vozConFallo) play(l Locale, i Intent, variant, volume, noise uint8, now time.Duration) (bool, error) {
	if i == BoxThisLap {
		v.attempts = append(v.attempts, now)
		if len(v.attempts) <= v.failures {
			return false, clipError{"Other", "fallo de prueba"}
		}
	}
	return v.brief.play(l, i, variant, volume, noise, now)
}

func TestOrdenConFalloDeAudio(t *testing.T) {
	for _, failures := range []int{1, 2} {
		r, voice, s := prepararOrden(t)
		speaker := &vozConFallo{brief: brief{voice}, failures: failures}
		r.voice = speaker
		fotosOrden(t, r, s, 0, 21)
		if !strings.Contains(r.VoiceError(), "fallo de prueba") || len(r.history) != 0 {
			t.Errorf("fallo sin registrar o aviso publicado: error=%q, historial=%v", r.VoiceError(), r.history)
		}
		fotosOrden(t, r, s, 21, 100)
		if !slices.Equal(speaker.attempts, []time.Duration{2 * time.Second, 3 * time.Second}) {
			t.Errorf("intentos: %v", speaker.attempts)
		}
		if len(voice.intents) != 2-failures {
			t.Errorf("avisos oídos: %v tras %d fallos", voice.intents, failures)
		}
	}
}

func TestOrdenConFalloDeAudioEnLaVueltaAnterior(t *testing.T) {
	r, voice, s := prepararOrden(t)
	speaker := &vozConFallo{brief: brief{voice}, failures: 2}
	r.voice = speaker
	fotosOrden(t, r, s, 0, 40)
	s.State.PlayerCar().Laps.Value++
	s.State.Player.Strategy.Value.LastStopLap++
	fotosOrden(t, r, s, 40, 85)
	if !slices.Equal(speaker.attempts, []time.Duration{2 * time.Second, 3 * time.Second, 6 * time.Second}) ||
		!slices.Equal(voice.intents, []Intent{BoxThisLap}) {
		t.Errorf("intentos %v, avisos %v", speaker.attempts, voice.intents)
	}
}
