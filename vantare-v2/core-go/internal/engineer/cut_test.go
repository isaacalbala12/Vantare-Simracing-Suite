package engineer

import (
	"slices"
	"strings"
	"testing"
	"time"

	"vantare/core/internal/domain"
	"vantare/core/internal/ipc"
)

// mute es una voz de 1,5 s a la que le faltan los clips de un aviso: sale escrito.
type mute struct {
	brief
	missing Intent
}

func (v mute) clip(l Locale, i Intent, n uint8) (time.Duration, error) {
	if i == v.missing {
		return 0, clipError{"NotFound", "falta"}
	}
	return v.brief.clip(l, i, n)
}

func (v mute) play(l Locale, i Intent, variant, volume, noise uint8, now time.Duration) (bool, error) {
	if i == v.missing {
		return false, clipError{"NotFound", "falta"}
	}
	return v.brief.play(l, i, variant, volume, noise, now)
}

func (k *lane) flags(flags ...domain.Flag) {
	k.s.State.Flags = domain.Reliable(append([]domain.Flag{}, flags...))
}

// Lo que dejó de ser verdad mientras sonaba no vuelve, aunque lo corte un aviso
// que no tiene clip y sale en el mismo instante.
func TestWhatStoppedBeingTrueWhileSoundingDoesNotComeBack(t *testing.T) {
	for name, c := range map[string]func(*lane){
		"repostado": func(k *lane) { k.s.State.Player.Fuel = domain.Fuel{LevelL: domain.Reliable(60.0)} },
		"en boxes":  func(k *lane) { k.s.State.Cars[0].InPits = domain.Reliable(true) },
	} {
		k := newLane(t)
		k.r.voice = mute{brief{k.voice}, Yellow}
		k.s.State.Player.Fuel = domain.Fuel{LevelL: domain.Reliable(1.0)}
		k.run(200*ms, false, false)
		c(k)
		k.run(100*ms, false, false)
		k.flags(yellow(session))
		k.run(6*time.Second, false, false)
		if got := outcomes(k.r, FuelOne); len(got) != 1 {
			t.Error(name, "se dice otra vez", got)
		}
	}
}

// Una bandera quitada y vuelta a sacar mientras sonaba la anterior no está dicha:
// si la cortan, se repite. También si la que sonaba ya era la repetición.
func TestAFlagRaisedAgainWhileSoundingIsNotCountedAsSaid(t *testing.T) {
	again := func(k *lane) {
		k.flags()
		k.run(100*ms, false, false)
		k.flags(yellow(session))
		k.run(100*ms, false, false)
		k.run(100*ms, true, false) // un coche la corta
		k.run(20*time.Second, false, false)
	}
	last := func(k *lane) (got []ipc.AudioOutcome) {
		got = outcomes(k.r, Yellow)
		if len(got) == 0 {
			return nil
		}
		return got[len(got)-1:]
	}
	k := newLane(t)
	k.flags(yellow(session))
	k.run(900*ms, false, false) // pasada la mitad: no habría repetición
	again(k)
	if !slices.Equal(last(k), whole) {
		t.Error("primera", outcomes(k.r, Yellow))
	}
	k = newLane(t)
	k.flags(yellow(session))
	k.run(300*ms, false, false)
	k.run(100*ms, true, false) // la corta: se repite al despejarse
	k.run(1700*ms, false, false)
	again(k)
	if !slices.Equal(last(k), whole) {
		t.Error("repetición", outcomes(k.r, Yellow))
	}
}

// Sobre un aviso de lado que ya es falso, el coche nuevo corta al instante; sobre
// uno que sigue siendo verdad, espera. La amarilla espera en los dos casos.
func TestANewCarCutsASideCallThatIsAlreadyFalse(t *testing.T) {
	k := newLane(t)
	k.run(100*ms, true, false)
	k.run(550*ms, false, false)
	k.run(4*time.Second, false, true)
	if !slices.Equal(k.voice.intents, []Intent{CarLeft, CarRight}) || k.cut() != 1 || k.starts[1] > 700*ms {
		t.Error("falso", k.voice.intents, k.starts, k.cut())
	}
	k = newLane(t)
	k.run(650*ms, true, false)
	k.run(4*time.Second, true, true)
	if k.cut() != 0 {
		t.Error("verdad", k.voice.intents, k.starts)
	}
	k = newLane(t)
	k.run(100*ms, true, false)
	k.run(600*ms, false, false)
	k.flags(yellow(session))
	k.run(5*time.Second, false, false)
	if k.cut() != 0 || k.starts[1] < briefClip {
		t.Error("amarilla", k.voice.intents, k.starts)
	}
}

// El texto se queda mientras suena, aunque haya dejado de ser verdad.
func TestTheTextStaysWhileItSounds(t *testing.T) {
	k := newLane(t)
	k.flags(yellow(session))
	k.run(300*ms, false, false)
	k.out.Reset()
	k.flags()
	k.run(500*ms, false, false)
	if k.r.presentation == nil || strings.Contains(k.out.String(), `"clear":true`) {
		t.Fatal("se borra sonando", k.out.String())
	}
	k.run(3*time.Second, false, false)
	if k.r.presentation != nil || !strings.Contains(k.out.String(), `"clear":true`) {
		t.Fatal("se queda después", k.out.String())
	}
}
