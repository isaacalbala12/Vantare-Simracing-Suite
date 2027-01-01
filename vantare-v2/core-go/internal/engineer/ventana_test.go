package engineer

import (
	"bytes"
	"slices"
	"strings"
	"testing"
	"time"

	"vantare/core/internal/domain"
)

func prepararVentana(t *testing.T) (*Radio, *takes, *domain.Snapshot) {
	t.Helper()
	r, voice, s := prepararOrden(t)
	s.State.Session.TrackLengthM = domain.Reliable(4000.0)
	s.State.Cars[0].LapDistanceM = domain.Reliable(2000.0)
	s.State.Player.Strategy.Value = domain.Strategy{
		Verdict: domain.VerdictStop, Confidence: domain.ConfidenceProbable, FirstStopLap: 8, LastStopLap: 14,
	}
	fotosOrden(t, r, s, 0, 1)
	r.straight.learned = lapZones{zones: [maxZones]zone{{3000, 3200}}, n: 1}
	return r, voice, s
}

func avisosVentana(voice *takes) []string {
	var keys []string
	for _, intent := range voice.intents {
		if key := intent.Key(); strings.HasPrefix(key, "strategy.") {
			keys = append(keys, key)
		}
	}
	return keys
}

func TestVentanaEstableYEnOrden(t *testing.T) {
	r, voice, s := prepararVentana(t)
	fotosOrden(t, r, s, 1, 15)
	s.State.Player.Strategy.Value.FirstStopLap = 9
	fotosOrden(t, r, s, 15, 35)
	if got := avisosVentana(voice); len(got) != 0 {
		t.Fatal(got)
	}
	fotosOrden(t, r, s, 35, 60)
	want := []string{"strategy.window_opens.9", "strategy.window_last.14"}
	if got := avisosVentana(voice); !slices.Equal(got, want) {
		t.Fatalf("avisos %v, quería %v", got, want)
	}
	s.State.Player.Strategy.Value.FirstStopLap, s.State.Player.Strategy.Value.LastStopLap = 10, 15
	fotosOrden(t, r, s, 60, 100)
	if got := avisosVentana(voice); !slices.Equal(got, want) {
		t.Fatal("cambio de una vuelta", got)
	}
	s.State.Player.Strategy.Value.FirstStopLap, s.State.Player.Strategy.Value.LastStopLap = 11, 16
	fotosOrden(t, r, s, 100, 140)
	s.State.Player.Strategy.Value.FirstStopLap, s.State.Player.Strategy.Value.LastStopLap = 13, 18
	fotosOrden(t, r, s, 140, 180)
	want = append(want, "strategy.window_opens.11", "strategy.window_last.16")
	if got := avisosVentana(voice); !slices.Equal(got, want) {
		t.Fatalf("avisos %v, quería %v", got, want)
	}
}

func TestCuentaDeParadaSePierdeAlCambiarDeVuelta(t *testing.T) {
	r, voice, s := prepararVentana(t)
	q := &s.State.Player.Strategy.Value
	q.FirstStopLap, q.LastStopLap = 7, 10
	s.State.Player.Telemetry.Brake = domain.Reliable(.5)
	fotosOrden(t, r, s, 1, 120)
	s.State.Cars[0].Laps.Value = 5
	s.State.Player.Telemetry.Brake.Value = 0
	fotosOrden(t, r, s, 120, 130)
	if got := avisosVentana(voice); len(got) != 0 {
		t.Fatal("aviso tarde o en frenada", got)
	}
	s.State.Cars[0].Laps.Value = 6
	fotosOrden(t, r, s, 130, 170)
	s.State.Cars[0].Laps.Value = 8
	q.LastStopLap = 12
	fotosOrden(t, r, s, 170, 210)
	q.Verdict = domain.VerdictFinish
	fotosOrden(t, r, s, 210, 230)
	want := []string{"strategy.pit_in_3", "strategy.no_stop_needed"}
	if got := avisosVentana(voice); !slices.Equal(got, want) {
		t.Fatalf("avisos %v, quería %v", got, want)
	}
}

func TestVentanaAbiertaNoCuentaComoOrden(t *testing.T) {
	r, voice, s := prepararVentana(t)
	s.State.Player.Strategy.Value.FirstStopLap = 5
	fotosOrden(t, r, s, 1, 45)
	s.State.Player.Strategy.Value.Verdict = domain.VerdictFinish
	fotosOrden(t, r, s, 45, 70)
	want := []string{"strategy.window_last.14"}
	if got := avisosVentana(voice); !slices.Equal(got, want) {
		t.Fatalf("avisos %v, quería %v", got, want)
	}
}

func TestVentanaFuturaNoCuentaComoOrden(t *testing.T) {
	r, voice, s := prepararVentana(t)
	fotosOrden(t, r, s, 1, 60)
	s.State.Player.Strategy.Value.Verdict = domain.VerdictFinish
	fotosOrden(t, r, s, 60, 90)
	want := []string{"strategy.window_opens.8", "strategy.window_last.14"}
	if got := avisosVentana(voice); !slices.Equal(got, want) {
		t.Fatalf("avisos %v, quería %v", got, want)
	}
}

func TestVentanaGuardas(t *testing.T) {
	for name, spoil := range map[string]func(*domain.Snapshot){
		"espera":        func(s *domain.Snapshot) { s.State.Player.Strategy.Value.Held = true },
		"indicativa":    func(s *domain.Snapshot) { s.State.Player.Strategy.Value.Confidence = domain.ConfidenceIndicative },
		"sin parada":    func(s *domain.Snapshot) { s.State.Player.Strategy.Value.Verdict = domain.VerdictFinish },
		"clasificación": func(s *domain.Snapshot) { s.State.Session.Kind.Value.Tag = domain.SessionKindQualifying },
		"formación": func(s *domain.Snapshot) {
			s.State.Session.Timing.StartPhase = domain.Reliable(domain.StartPhaseFormation)
		},
		"roja": func(s *domain.Snapshot) {
			s.State.Flags = domain.Reliable([]domain.Flag{{Kind: domain.FlagKind{Tag: domain.FlagKindRed}, Scope: session}})
		},
		"cuadros": func(s *domain.Snapshot) {
			s.State.Flags = domain.Reliable([]domain.Flag{{Kind: domain.FlagKind{Tag: domain.FlagKindCheckered}, Scope: session}})
		},
		"boxes": func(s *domain.Snapshot) { s.State.Cars[0].InPits.Value = true },
		"fuera de catálogo": func(s *domain.Snapshot) {
			s.State.Player.Strategy.Value.FirstStopLap, s.State.Player.Strategy.Value.LastStopLap = 61, 65
		},
	} {
		t.Run(name, func(t *testing.T) {
			r, voice, s := prepararVentana(t)
			spoil(s)
			fotosOrden(t, r, s, 1, 50)
			if got := avisosVentana(voice); len(got) != 0 {
				t.Fatal(got)
			}
		})
	}
}

func TestCuentaDeParadaSeRearmaEnBoxes(t *testing.T) {
	r, voice, s := prepararVentana(t)
	q := &s.State.Player.Strategy.Value
	q.LastStopLap = 10
	fotosOrden(t, r, s, 1, 60)
	q.LastStopLap = 11
	s.State.Cars[0].Laps.Value++
	fotosOrden(t, r, s, 60, 110)
	s.State.Cars[0].InPits.Value = true
	fotosOrden(t, r, s, 110, 115)
	s.State.Cars[0].InPits.Value = false
	fotosOrden(t, r, s, 115, 160)
	q.LastStopLap = 9
	fotosOrden(t, r, s, 160, 205)
	q.LastStopLap = 10
	s.State.Cars[0].Laps.Value++
	fotosOrden(t, r, s, 205, 250)
	want := []string{"strategy.pit_in_5", "strategy.pit_in_5", "strategy.pit_in_3"}
	if got := avisosVentana(voice); !slices.Equal(got, want) {
		t.Fatalf("avisos %v, quería %v", got, want)
	}
}

func TestVentanaEsperaRectaYFinDePelea(t *testing.T) {
	r, voice, s := prepararVentana(t)
	race(s, .8, 9)
	fotosOrden(t, r, s, 1, 60)
	if got := avisosVentana(voice); len(got) != 0 {
		t.Fatal("habló en pelea", got)
	}
	s.State.Cars[0].GapAhead = domain.Reliable(domain.GapTime(1.5))
	// El mapa permite salir antes de la frenada solo si cabe la frase.
	r.straight.learned.zones[0] = zone{2050, 2150}
	fotosOrden(t, r, s, 60, 180)
	if got := avisosVentana(voice); len(got) != 0 {
		t.Fatal("no cabía antes de frenar", got)
	}
	r.straight.learned.zones[0] = zone{3000, 3200}
	fotosOrden(t, r, s, 180, 230)
	want := []string{"strategy.window_opens.8", "strategy.window_last.14"}
	if got := avisosVentana(voice); !slices.Equal(got, want) {
		t.Fatalf("avisos %v, quería %v", got, want)
	}
}

func TestVentanaCedeAnteAvisosUrgentes(t *testing.T) {
	for _, intent := range []Intent{BoxThisLap, Yellow, Green, BlueRepeat, CarLeft} {
		if preempts(WindowOpens, intent) || !preempts(intent, WindowOpens) {
			t.Error(intent.Key())
		}
	}
}

type vozSinVentana struct{ brief }

func (v vozSinVentana) clip(l Locale, i Intent, variant uint8) (time.Duration, error) {
	if i.windowAdvice() {
		return 0, clipError{"NotFound", "ausente"}
	}
	return v.brief.clip(l, i, variant)
}

func TestVentanaSinClipNoEntraEnCola(t *testing.T) {
	r, voice, s := prepararVentana(t)
	r.voice = vozSinVentana{brief{voice}}
	var out bytes.Buffer
	s.State.Player.Strategy.Value.LastStopLap = 10
	for tenth := 1; tenth < 50; tenth++ {
		s.Sequence++
		ingest(t, r, s, Applied{}, time.Duration(tenth)*100*time.Millisecond, &out)
	}
	if out.Len() != 0 || len(voice.intents) != 0 || len(r.queue.pending) != 0 {
		t.Fatalf("sin clip: salida %q, voz %v, cola %v", out.String(), voice.intents, r.queue.pending)
	}
}

func TestVentanaInterrumpidaNoSeRepite(t *testing.T) {
	r, voice, s := prepararVentana(t)
	fotosOrden(t, r, s, 1, 21)
	s.State.Flags = domain.Reliable([]domain.Flag{blue(session)})
	fotosOrden(t, r, s, 21, 22)
	s.State.Flags.Value = nil
	fotosOrden(t, r, s, 22, 65)
	want := []string{"strategy.window_opens.8"}
	if got := avisosVentana(voice); !slices.Equal(got, want) {
		t.Fatalf("avisos %v, quería %v", got, want)
	}
	s.State.Cars[0].Laps.Value = 7
	fotosOrden(t, r, s, 65, 110)
	want = append(want, "strategy.window_last.14")
	if got := avisosVentana(voice); !slices.Equal(got, want) {
		t.Fatalf("avisos %v, quería %v", got, want)
	}
}
