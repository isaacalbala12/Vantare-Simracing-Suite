package engineer

import (
	"bytes"
	"slices"
	"testing"
	"time"

	"vantare/core/internal/domain"
)

func TestOrdenDeParar(t *testing.T) {
	r, voice := voiced(t, LocaleEs)
	r.voice = brief{voice}
	s := moving()
	s.State.Cars = s.State.Cars[:1]
	s.State.Session.Kind = domain.Reliable(domain.SessionKind{Tag: domain.SessionKindRace})
	s.State.Session.State = domain.Reliable(domain.SessionStateRunning)
	car := &s.State.Cars[0]
	car.LastSectorsS = []domain.Quality[float64]{domain.Reliable(30.0), domain.Reliable(30.0)}
	var out bytes.Buffer
	run := func(lap uint32, from, to int, sector uint8, advice domain.Strategy) {
		t.Helper()
		car.Laps = domain.Reliable(lap - 1)
		car.CurrentSector = domain.Reliable(sector)
		s.State.Player.Strategy = domain.Estimated(advice)
		for tenth := from; tenth < to; tenth++ {
			s.Sequence++
			car.LapElapsedS = domain.Reliable(float64(tenth%900) / 10)
			ingest(t, r, s, Applied{}, time.Duration(tenth)*100*time.Millisecond, &out)
		}
	}
	stop := domain.Strategy{Verdict: domain.VerdictStop, FirstStopLap: 4, LastStopLap: 5}
	run(3, 0, 900, 0, stop)
	run(4, 900, 1800, 0, stop)
	run(5, 1800, 2400, 0, stop)
	run(5, 2400, 2450, 2, stop)
	run(5, 2450, 2500, 2, domain.Strategy{Verdict: domain.VerdictFinish, Held: true})
	run(5, 2500, 2550, 2, domain.Strategy{Verdict: domain.VerdictFinish})
	var keys []string
	for _, intent := range voice.intents {
		keys = append(keys, intent.Key())
	}
	want := []string{"strategy.box_now_or_next", "strategy.box_this_lap", "strategy.box_box", "strategy.no_stop_needed"}
	if !slices.Equal(keys, want) {
		t.Errorf("avisos %v, quería %v", keys, want)
	}
}

func TestOrdenDePararGuardas(t *testing.T) {
	for _, test := range []struct {
		name  string
		spoil func(*domain.Snapshot)
	}{
		{"espera sin vuelta", func(s *domain.Snapshot) {
			s.State.Player.Strategy.Value = domain.Strategy{Verdict: domain.VerdictStop, Alert: domain.StrategyAlertNow, Held: true}
		}},
		{"llega en espera", func(s *domain.Snapshot) {
			s.State.Player.Strategy.Value = domain.Strategy{Verdict: domain.VerdictFinish, LastStopLap: 5, Held: true}
		}},
		{"pasada", func(s *domain.Snapshot) { s.State.Player.Strategy.Value.LastStopLap-- }},
		{"sin ventana", func(s *domain.Snapshot) { s.State.Player.Strategy.Value.LastStopLap = 0 }},
		{"sin ventana con margen", func(s *domain.Snapshot) {
			s.State.Player.Strategy.Value = domain.Strategy{
				Verdict: domain.VerdictStop, Reason: domain.StrategyNoWindow, RaceLaps: 5, MarginLaps: -2,
			}
		}},
		{"sin foto actual", func(s *domain.Snapshot) { s.State.Player.Strategy.Level = domain.QualityStale }},
		{"clasificación", func(s *domain.Snapshot) { s.State.Session.Kind.Value.Tag = domain.SessionKindQualifying }},
		{"formación", func(s *domain.Snapshot) {
			s.State.Session.Timing.StartPhase = domain.Reliable(domain.StartPhaseFormation)
		}},
		{"roja", func(s *domain.Snapshot) {
			s.State.Flags = domain.Reliable([]domain.Flag{{Kind: domain.FlagKind{Tag: domain.FlagKindRed}, Scope: session}})
		}},
		{"cuadros", func(s *domain.Snapshot) {
			s.State.Flags = domain.Reliable([]domain.Flag{{Kind: domain.FlagKind{Tag: domain.FlagKindCheckered}, Scope: session}})
		}},
		{"boxes", func(s *domain.Snapshot) { s.State.Cars[0].InPits.Value = true }},
		{"llega sin aviso previo", func(s *domain.Snapshot) { s.State.Player.Strategy.Value.Verdict = domain.VerdictFinish }},
	} {
		t.Run(test.name, func(t *testing.T) {
			r, voice, s := prepararOrden(t)
			test.spoil(s)
			fotosOrden(t, r, s, 0, 25)
			for _, intent := range voice.intents {
				if intent.stopAdvice() {
					t.Errorf("aviso indebido: %s", intent.Key())
				}
			}
		})
	}
}

func TestOrdenDePararSinVentana(t *testing.T) {
	for _, strategy := range []domain.Strategy{
		{Verdict: domain.VerdictStop, Reason: domain.StrategyNoWindow, RaceLaps: 3, MarginLaps: -1.2},
		{Verdict: domain.VerdictStop, Reason: domain.StrategyFuelOnly, Alert: domain.StrategyAlertNow, RaceLaps: 4, MarginLaps: -.2},
		{Verdict: domain.VerdictStop, Reason: domain.StrategyNoWindow, RaceLaps: 1, MarginLaps: -.2},
	} {
		r, voice, s := prepararOrden(t)
		s.State.Player.Strategy.Value = strategy
		s.State.Player.Strategy.Value.Held = true
		fotosOrden(t, r, s, 0, 25)
		s.State.Player.Strategy.Value.Held = false
		fotosOrden(t, r, s, 25, 35)
		if len(voice.intents) != 0 {
			t.Fatal("orden en espera o antes de confirmarse", voice.intents)
		}
		s.State.Player.Strategy.Value.LastStopLap = 5
		fotosOrden(t, r, s, 35, 46)
		if !slices.Equal(voice.intents, []Intent{BoxThisLap}) {
			t.Fatal("la misma orden debe conservar el comienzo de la confirmación", voice.intents)
		}
		s.State.Player.Strategy.Value = strategy
		fotosOrden(t, r, s, 46, 70)
		s.State.Cars[0].CurrentSector.Value = 2
		fotosOrden(t, r, s, 70, 80)
		s.State.Player.Strategy.Value.LastStopLap = 5
		fotosOrden(t, r, s, 80, 110)
		if !slices.Equal(voice.intents, []Intent{BoxThisLap, BoxBox}) {
			t.Fatal("las órdenes deben salir una vez aunque cambie la ventana", voice.intents)
		}
	}
}

func prepararOrden(t *testing.T) (*Radio, *takes, *domain.Snapshot) {
	t.Helper()
	r, voice := voiced(t, LocaleEs)
	r.voice = brief{voice}
	s := moving()
	s.State.Cars = s.State.Cars[:1]
	s.State.Session.Kind = domain.Reliable(domain.SessionKind{Tag: domain.SessionKindRace})
	s.State.Session.State = domain.Reliable(domain.SessionStateRunning)
	s.State.Cars[0].Laps = domain.Reliable(uint32(4))
	s.State.Cars[0].CurrentSector = domain.Reliable(uint8(1))
	s.State.Cars[0].LapElapsedS = domain.Reliable(35.0)
	s.State.Cars[0].LastSectorsS = []domain.Quality[float64]{domain.Reliable(30.0), domain.Reliable(30.0)}
	s.State.Player.Strategy = domain.Estimated(domain.Strategy{Verdict: domain.VerdictStop, FirstStopLap: 5, LastStopLap: 5})
	return r, voice, s
}

func fotosOrden(t *testing.T, r *Radio, s *domain.Snapshot, from, to int) {
	t.Helper()
	var out bytes.Buffer
	for tenth := from; tenth < to; tenth++ {
		s.Sequence++
		ingest(t, r, s, Applied{}, time.Duration(tenth)*100*time.Millisecond, &out)
	}
}

func TestOrdenDePararEstabilidadYPelea(t *testing.T) {
	r, voice, s := prepararOrden(t)
	race(s, .5, .5)
	s.State.Cars[0].Laps.Value = 4
	s.State.Player.Telemetry.Brake = domain.Reliable(1.0)
	fotosOrden(t, r, s, 0, 19)
	if len(voice.intents) != 0 {
		t.Fatal("habla antes de 2 s", voice.intents)
	}
	s.State.Player.Strategy.Value.LastStopLap = 0
	fotosOrden(t, r, s, 19, 20)
	s.State.Player.Strategy.Value.LastStopLap = 5
	fotosOrden(t, r, s, 20, 40)
	if len(voice.intents) != 0 {
		t.Fatal("no reinicia la confirmación", voice.intents)
	}
	fotosOrden(t, r, s, 40, 45)
	if !slices.Equal(voice.intents, []Intent{BoxThisLap}) {
		t.Fatal("falta la orden tras el cambio súbito en plena pelea", voice.intents)
	}
	fotosOrden(t, r, s, 45, 60)
	s.State.Cars[0].CurrentSector.Value = 2
	fotosOrden(t, r, s, 60, 61)
	if !slices.Equal(voice.intents, []Intent{BoxThisLap, BoxBox}) {
		t.Fatal("falta la segunda orden al entrar al sector frenando", voice.intents)
	}
}

// Con lluvia el motor queda en espera y la pantalla mantiene la vuelta: quien
// solo oye la voz tiene que recibir la misma orden.
func TestOrdenDePararEnEsperaConVuelta(t *testing.T) {
	r, voice, s := prepararOrden(t)
	fotosOrden(t, r, s, 0, 10)
	s.State.Player.Strategy.Value.Held = true
	fotosOrden(t, r, s, 10, 25)
	s.State.Cars[0].CurrentSector.Value = 2
	fotosOrden(t, r, s, 25, 50)
	if !slices.Equal(voice.intents, []Intent{BoxThisLap, BoxBox}) {
		t.Fatal("calla una orden que la pantalla mantiene", voice.intents)
	}
}

// Una foto sin vuelta al entrar en el último sector no puede comerse la
// segunda orden si la primera ya se dijo.
func TestOrdenDePararHuecoAntesDeLaSegunda(t *testing.T) {
	r, voice, s := prepararOrden(t)
	fotosOrden(t, r, s, 0, 45)
	s.State.Cars[0].CurrentSector.Value = 2
	s.State.Player.Strategy.Value.Held, s.State.Player.Strategy.Value.LastStopLap = true, 0
	fotosOrden(t, r, s, 45, 46)
	s.State.Player.Strategy.Value.LastStopLap = 5
	fotosOrden(t, r, s, 46, 47)
	if !slices.Equal(voice.intents, []Intent{BoxThisLap, BoxBox}) {
		t.Fatal("un hueco de una foto retrasa la segunda orden", voice.intents)
	}
}

// Ese hueco no da por buena una orden aplazada o retirada.
func TestOrdenDePararUnaFotoNoDevuelveLaOrden(t *testing.T) {
	stop := func(first, last uint32) domain.Strategy {
		return domain.Strategy{Verdict: domain.VerdictStop, FirstStopLap: first, LastStopLap: last}
	}
	for name, between := range map[string]domain.Strategy{
		"aplazada":      stop(5, 6),
		"retirada":      {Verdict: domain.VerdictFinish},
		"confirmando":   {Verdict: domain.VerdictFinish, Held: true},
		"hueco largo":   {Verdict: domain.VerdictStop, Held: true},
		"hueco y aviso": stop(6, 6),
	} {
		t.Run(name, func(t *testing.T) {
			r, voice, s := prepararOrden(t)
			fotosOrden(t, r, s, 0, 45)
			s.State.Player.Strategy.Value = between
			fotosOrden(t, r, s, 45, 80)
			s.State.Cars[0].CurrentSector.Value = 2
			fotosOrden(t, r, s, 80, 85)
			s.State.Player.Strategy.Value = stop(5, 5)
			fotosOrden(t, r, s, 85, 86)
			s.State.Player.Strategy.Value = between
			fotosOrden(t, r, s, 86, 120)
			if slices.Contains(voice.intents, BoxBox) {
				t.Fatal("una foto suelta devuelve la orden", voice.intents)
			}
		})
	}
}

func TestOrdenDePararConBoxesCaducado(t *testing.T) {
	r, voice, s := prepararOrden(t)
	s.State.Cars[0].InPits = domain.Reliable(false).StaleIf(true)
	s.State.Player.Strategy.Value.Held = true
	fotosOrden(t, r, s, 0, 45)
	s.State.Cars[0].CurrentSector.Value = 2
	fotosOrden(t, r, s, 45, 70)
	if !slices.Equal(voice.intents, []Intent{BoxThisLap, BoxBox}) {
		t.Fatal("calla mientras la pantalla mantiene la orden", voice.intents)
	}
}

func TestOrdenDePararUrgenteYRearmada(t *testing.T) {
	r, voice, s := prepararOrden(t)
	s.State.Cars[0].LapElapsedS.Value = 41
	fotosOrden(t, r, s, 0, 19)
	if len(voice.intents) != 0 {
		t.Fatal("la prisa no salta la confirmación", voice.intents)
	}
	fotosOrden(t, r, s, 19, 35)
	if !slices.Equal(voice.intents, []Intent{BoxThisLap}) {
		t.Fatal("falta la orden con 19 s para el sector", voice.intents)
	}
	s.State.Cars[0].InPits.Value = true
	fotosOrden(t, r, s, 35, 45)
	s.State.Cars[0].InPits.Value = false
	s.State.Cars[0].Laps.Value++
	s.State.Cars[0].LapElapsedS.Value = 0
	s.State.Cars[0].CurrentSector.Value = 0
	s.State.Player.Strategy.Value.Verdict = domain.VerdictFinish
	fotosOrden(t, r, s, 45, 55)
	s.State.Player.Strategy.Value = domain.Strategy{Verdict: domain.VerdictStop, FirstStopLap: 7, LastStopLap: 7}
	fotosOrden(t, r, s, 55, 80)
	if !slices.Equal(voice.intents, []Intent{BoxThisLap, BoxNextLap}) {
		t.Fatal("tras la parada debe armar la siguiente y distinguir la ventana cerrada", voice.intents)
	}
}

func TestOrdenDePararCortadaPorUnCoche(t *testing.T) {
	r, voice, s := prepararOrden(t)
	r.voice = sized{voice, 2 * time.Second}
	s.State.Cars[0].CurrentSector.Value = 2
	fotosOrden(t, r, s, 0, 32) // confirmación y más de media frase
	rival := moving().State.Cars[1]
	s.State.Cars = append(s.State.Cars, rival)
	fotosOrden(t, r, s, 32, 55)
	s.State.Cars[1].Pose.Value.XM = -30
	fotosOrden(t, r, s, 55, 110)
	var orders int
	for _, intent := range voice.intents {
		if intent == BoxBox {
			orders++
		}
	}
	if !slices.ContainsFunc(voice.intents, Intent.beside) || orders != 2 {
		t.Fatal("la orden cortada debe repetirse al despejarse", voice.intents)
	}
}

func TestOrdenDePararSinGrabaciones(t *testing.T) {
	for _, clips := range []bool{false, true} {
		r, voice, s := prepararOrden(t)
		r.clipsConfigured = clips
		r.voice = noExtra{sized{voice, time.Second}}
		s.State.Cars[0].CurrentSector.Value = 2
		if r.WantsStrategy() {
			t.Error("pide cálculo sin grabaciones")
		}
		s.State.Flags = domain.Reliable([]domain.Flag{blue(session)})
		fotosOrden(t, r, s, 0, 25)
		if len(r.history) != 1 || r.history[0].Message.Intent != Blue.Key() {
			t.Fatal("la orden sin clip afecta a lo que se publica", r.history)
		}
	}
}

func TestOrdenDePararContadorAdelantado(t *testing.T) {
	r, voice, s := prepararOrden(t)
	car := &s.State.Cars[0]
	s.State.Session.TrackLengthM = domain.Reliable(4000.0)
	car.Laps.Value = 3
	car.LapDistanceM = domain.Reliable(3200.0)
	car.CurrentSector.Value = 2
	fotosOrden(t, r, s, 0, 21)
	car.LapDistanceM.Value = 3900
	car.Laps.Value++ // la vuelta 5 aún no ha empezado
	fotosOrden(t, r, s, 21, 45)
	if len(voice.intents) != 0 {
		t.Fatal("la orden se adelanta a la meta", voice.intents)
	}
	car.LapDistanceM.Value, car.LapElapsedS.Value, car.CurrentSector.Value = 10, 0, 0
	fotosOrden(t, r, s, 45, 70)
	if len(voice.intents) != 0 {
		t.Fatal("la primera orden sale antes de 10 s", voice.intents)
	}
	car.LapDistanceM.Value, car.LapElapsedS.Value = 400, 10
	fotosOrden(t, r, s, 70, 71)
	if !slices.Equal(voice.intents, []Intent{BoxThisLap}) {
		t.Fatal("falta la primera orden al entrar en la vuelta 5", voice.intents)
	}
}

func TestOrdenDePararRetiradaMientrasEspera(t *testing.T) {
	r, voice, s := prepararOrden(t)
	s.State.Player.Strategy.Value.LastStopLap = 6
	fotosOrden(t, r, s, 0, 40)
	if !slices.Equal(voice.intents, []Intent{BoxNowOrNext}) {
		t.Fatal("falta el aviso previo", voice.intents)
	}
	s.State.Cars[0].Laps.Value++
	s.State.Cars[0].CurrentSector.Value = 2
	s.State.Cars = append(s.State.Cars, moving().State.Cars[1])
	fotosOrden(t, r, s, 40, 60)
	s.State.Player.Strategy.Value.Held, s.State.Player.Strategy.Value.LastStopLap = true, 0
	s.State.Cars[1].Pose.Value.XM = -30
	fotosOrden(t, r, s, 60, 110)
	s.State.Player.Strategy.Value.Verdict = domain.VerdictFinish
	fotosOrden(t, r, s, 110, 125)
	for _, i := range voice.intents {
		if i.stopAdvice() && i != BoxNowOrNext {
			t.Fatal("la orden retirada sigue en cola o se dijo que llega sin confirmación", voice.intents)
		}
	}
	s.State.Player.Strategy.Value.Held = false
	fotosOrden(t, r, s, 125, 150)
	if voice.intents[len(voice.intents)-1] != NoStopNeeded {
		t.Fatal("falta «ya llegas» confirmado", voice.intents)
	}
}
