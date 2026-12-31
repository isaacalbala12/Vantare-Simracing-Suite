package engineer

import (
	"slices"
	"testing"
	"time"

	"vantare/core/internal/domain"
	"vantare/core/internal/ipc"
)

// outcomes es cómo acabó cada vez que sonó ese aviso.
func outcomes(r *Radio, intent Intent) (all []ipc.AudioOutcome) {
	for _, d := range r.history {
		if d.Message.Intent == intent.Key() {
			all = append(all, d.Audio)
		}
	}
	return all
}

var whole = []ipc.AudioOutcome{ipc.AudioOutcomeFinished}

// Lo empezado termina aunque deje de ser verdad a media frase.
func TestAStartedMessageFinishesEvenIfItStopsBeingTrue(t *testing.T) {
	for name, c := range map[string]struct {
		intent     Intent
		start, end func(*domain.Snapshot)
	}{
		"limitador quitado": {DisengageLimiter,
			func(s *domain.Snapshot) {
				s.State.Cars[0].CurrentSector = domain.Reliable(uint8(0))
				s.State.Player.PitLimiterActive = domain.Reliable(true)
			},
			func(s *domain.Snapshot) { s.State.Player.PitLimiterActive = domain.Reliable(false) }},
		"bandera retirada": {Yellow,
			func(s *domain.Snapshot) { s.State.Flags = domain.Reliable([]domain.Flag{yellow(session)}) },
			func(s *domain.Snapshot) { s.State.Flags = domain.Reliable([]domain.Flag{}) }},
		"repostado": {FuelOne,
			func(s *domain.Snapshot) { s.State.Player.Fuel = domain.Fuel{LevelL: domain.Reliable(1.0)} },
			func(s *domain.Snapshot) { s.State.Player.Fuel = domain.Fuel{LevelL: domain.Reliable(40.0)} }},
	} {
		k := newTalk(t)
		c.start(k.s)
		k.run(700 * ms)
		c.end(k.s)
		k.run(8 * time.Second)
		if got := outcomes(k.r, c.intent); !slices.Equal(got, whole) {
			t.Error(name, got)
		}
	}
}

// «Coche a la izquierda» también se acaba si el coche se va a media frase.
func TestASideCallFinishesWhenNobodyIsLeft(t *testing.T) {
	k := newLane(t)
	k.run(100*ms, true, false)
	k.run(4*time.Second, false, false)
	if got := outcomes(k.r, CarLeft); !slices.Equal(got, whole) {
		t.Fatal(got)
	}
	// Y el que venga después es otro coche: se dice.
	k.run(time.Second, true, false)
	if !slices.Equal(k.voice.intents, []Intent{CarLeft, CarLeft}) {
		t.Fatal(k.voice.intents)
	}
}

// Un dato que parpadea a media frase no la hace sonar dos veces.
func TestAFlickerWhileSayingItDoesNotSayItTwice(t *testing.T) {
	k := newTalk(t)
	k.s.State.Flags = domain.Reliable([]domain.Flag{yellow(session)})
	k.run(time.Second)
	k.s.State.Flags = domain.Reliable([]domain.Flag{})
	k.run(100 * ms)
	k.s.State.Flags = domain.Reliable([]domain.Flag{yellow(session)})
	k.run(8 * time.Second)
	if !slices.Equal(k.voice.intents, []Intent{Yellow}) {
		t.Fatal(k.voice.intents)
	}
}

// Lo que vacía la radio entera sí corta.
func TestANewSessionStillCuts(t *testing.T) {
	k := newTalk(t)
	k.s.State.Flags = domain.Reliable([]domain.Flag{yellow(session)})
	k.run(700 * ms)
	k.s.State.Session.ID++
	k.s.State.Flags = domain.Reliable([]domain.Flag{})
	k.run(time.Second)
	if got := outcomes(k.r, Yellow); !slices.Equal(got, []ipc.AudioOutcome{ipc.AudioOutcomeCancelled}) {
		t.Fatal(got)
	}
}

// El coche al lado entra a 10 m/s y no se va hasta bajar de 8.
func TestTheSpotterHasSpeedHysteresis(t *testing.T) {
	k := newLane(t)
	at := func(speed float64, d time.Duration, left bool) []Intent {
		before := len(k.voice.intents)
		k.s.State.Player.Telemetry.SpeedMps = domain.Reliable(speed)
		k.s.State.Cars[0].VelocityMps = domain.Reliable([2]float64{speed, 0})
		k.s.State.Cars = k.s.State.Cars[:1]
		if left {
			k.s.State.Cars = append(k.s.State.Cars, domain.Car{ID: 2, Pose: domain.Reliable(domain.Pose{YM: 3}),
				VelocityMps: domain.Reliable([2]float64{speed, 0}), InPits: domain.Reliable(false)})
		}
		for end := k.at + d; k.at < end; k.at += 50 * ms {
			k.s.Sequence++
			ingest(k.t, k.r, k.s, Applied{}, k.at, &k.out)
		}
		return k.voice.intents[before:]
	}
	if got := at(9, 2*time.Second, true); len(got) != 0 {
		t.Fatal("a 9 sin haber pasado de 10", got)
	}
	if got := at(10, 2*time.Second, true); !slices.Equal(got, []Intent{CarLeft}) {
		t.Fatal("a 10 entra", got)
	}
	at(8, time.Second, false)
	if got := at(8.5, 2*time.Second, true); !slices.Equal(got, []Intent{CarLeft}) {
		t.Fatal("de 8 para arriba sigue", got)
	}
	if k.r.spotter != ipc.SpotterReady {
		t.Fatal("el estado dice otra cosa", k.r.spotter)
	}
	at(7.9, time.Second, false)
	if got := at(9.9, 2*time.Second, true); len(got) != 0 || k.r.spotter != ipc.SpotterWaitingLowSpeed {
		t.Fatal("bajó de 8: vuelve a pedir 10", got, k.r.spotter)
	}
}
