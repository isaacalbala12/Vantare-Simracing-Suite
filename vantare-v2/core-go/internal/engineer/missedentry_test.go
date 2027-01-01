package engineer

import (
	"slices"
	"testing"
	"time"

	"vantare/core/internal/domain"
)

type missingPitClips struct {
	brief
	missing Intent
}

func (v missingPitClips) clip(l Locale, i Intent, n uint8) (time.Duration, error) {
	if i == v.missing || v.missing == BoxBox && i == BoxThisLap {
		return 0, clipError{"NotFound", "sin clip"}
	}
	return v.brief.clip(l, i, n)
}

func TestEntradaPasadaRadio(t *testing.T) {
	for _, tc := range []struct {
		name    string
		missing Intent
		change  func(*domain.Snapshot, int)
		want    []Intent
	}{
		{name: "una vez y seguidas", want: []Intent{MissedEntry, MissedEntryOneMoreLap}},
		{name: "sin diagnóstico grabado", missing: MissedEntryOneMoreLap, want: []Intent{MissedEntry}},
		{name: "sin aviso grabado", missing: MissedEntry},
		{name: "sin orden oída", missing: BoxBox},
		{name: "entrada desconocida"},
		{name: "dato de boxes caducado", change: func(s *domain.Snapshot, n int) {
			if n >= 3 {
				s.State.Cars[0].InPits = domain.Stale(false)
			}
		}},
		{name: "distancia caducada", change: func(s *domain.Snapshot, n int) {
			if n >= 3 {
				s.State.Cars[0].LapDistanceM.Level = domain.QualityStale
			}
		}},
		{name: "entra con boxes retrasado medio segundo", change: func(s *domain.Snapshot, n int) {
			s.State.Cars[0].InPits = domain.Reliable(n >= 9)
		}},
		{name: "retira justo al pasar", change: func(s *domain.Snapshot, n int) {
			if n >= 4 {
				s.State.Player.Strategy.Value = domain.Strategy{Verdict: domain.VerdictFinish}
			}
		}},
		{name: "una sola foto al otro lado", change: func(s *domain.Snapshot, n int) {
			if n > 7 && n != 8 {
				s.State.Cars[0].LapDistanceM.Value = 4265
			}
		}},
		{name: "salto de posición", change: func(s *domain.Snapshot, n int) {
			if n >= 3 {
				s.State.Cars[0].LapDistanceM.Value += 200
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, voice, s := prepararOrden(t)
			r.voice = missingPitClips{brief{voice}, tc.missing}
			pitCircuit(s)
			s.State.Session.Kind.Value.Tag = domain.SessionKindRace
			if tc.name != "entrada desconocida" {
				r.pitEntry.track, r.pitEntry.entry = pitTrackOf(s), entryRange{4250, 4256}
			}
			s.State.Player.Telemetry.SpeedMps = domain.Reliable(50.0)
			f := &s.State.Player.Fuel
			f.LevelL = domain.Reliable(4.0)
			f.History[0], f.History[1] = domain.FuelLap{Ok: true, Liters: 2}, domain.FuelLap{Ok: true, Liters: 2}
			car := s.State.PlayerCar()
			car.LapDistanceM, car.InPits = domain.Reliable(4230.0), domain.Reliable(false)
			car.CurrentSector.Value = 2
			if tc.change != nil {
				tc.change(s, 0)
			}
			fotosOrden(t, r, s, 0, 45)
			var traces []Trace
			r.trace = func(trace Trace) {
				if trace.Intent.missedEntry() {
					traces = append(traces, trace)
				}
			}
			for n := 0; n < 50; n++ {
				car.LapDistanceM = domain.Reliable(4230 + 5*float64(n))
				if tc.change != nil {
					tc.change(s, n)
				}
				fotosOrden(t, r, s, 45+n, 46+n)
			}
			var got []Intent
			for _, intent := range voice.intents {
				if intent.missedEntry() {
					got = append(got, intent)
				}
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("oído %v, esperado %v (radio completa %v)", got, tc.want, voice.intents)
			}
			if len(tc.want) == 2 && (len(traces) != 4 || traces[1].Kind != TraceEnded ||
				traces[2].Kind != TraceStarted || traces[1].Intent != MissedEntry ||
				traces[2].Created != traces[0].Created+briefClip) {
				t.Fatalf("el diagnóstico no salió pegado al aviso: %+v", traces)
			}
			if len(tc.want) == 2 {
				car.LapDistanceM.Value, car.Laps.Value = 1000, 5
				car.CurrentSector.Value = 0
				s.State.Player.Strategy.Value.LastStopLap = 6
				fotosOrden(t, r, s, 95, 145)
				if voice.intents[len(voice.intents)-1] != BoxThisLap {
					t.Fatal("faltó la orden siguiente", voice.intents)
				}
			}
		})
	}
}

func TestEntradaPasadaRecursos(t *testing.T) {
	s := moving()
	s.Origin.Source.Simulator = "lmu"
	f := &s.State.Player.Fuel
	f.History[0], f.History[1] = domain.FuelLap{Ok: true, Liters: 2}, domain.FuelLap{Ok: true, Liters: 2}
	s.State.PlayerCar().Class = &domain.Class{Name: "Hypercar"}
	for _, tc := range []struct {
		name               string
		fuel, energy, rate domain.Quality[float64]
		want               Intent
	}{
		{"ambos", domain.Reliable(3.0), domain.Reliable(.2), domain.Estimated(.1), MissedEntryOneMoreLap},
		{"combustible insuficiente", domain.Reliable(1.83), domain.Reliable(.2), domain.Estimated(.1), MissedEntryNotEnough},
		{"energía insuficiente", domain.Reliable(3.0), domain.Reliable(.091), domain.Estimated(.1), MissedEntryNotEnough},
		{"combustible en zona intermedia", domain.Reliable(2.15), domain.Reliable(.2), domain.Estimated(.1), IntentNone},
		{"combustible sobre umbral favorable", domain.Reliable(1.85), domain.Reliable(.2), domain.Estimated(.1), IntentNone},
		{"energía en zona intermedia", domain.Reliable(3.0), domain.Reliable(.1075), domain.Estimated(.1), IntentNone},
		{"energía sobre umbral favorable", domain.Reliable(3.0), domain.Reliable(.093), domain.Estimated(.1), IntentNone},
		{"consumo de energía desconocido", domain.Reliable(1.0), domain.Reliable(.2), domain.Stale(.1), IntentNone},
		{"energía desconocida", domain.Reliable(3.0), domain.Stale(.2), domain.Estimated(.1), IntentNone},
		{"combustible desconocido", domain.Stale(3.0), domain.Reliable(.2), domain.Estimated(.1), IntentNone},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f.LevelL, f.Energy, f.EnergyPerLap = tc.fuel, tc.energy, tc.rate
			if got := missedEntryResource(s, .99); got != tc.want {
				t.Errorf("aviso %v, esperado %v", got, tc.want)
			}
		})
	}
}

func TestEntradaPasadaPrioridadYVariantes(t *testing.T) {
	a, b := newDecks(3049), newDecks(3049)
	for _, i := range []Intent{MissedEntry, MissedEntryNotEnough, MissedEntryOneMoreLap} {
		if !preempts(CarLeft, i) || preempts(Yellow, i) || !preempts(i, FuelOne) {
			t.Fatalf("prioridad de %v", i)
		}
		a.peek(i, 0)
	}
	for _, i := range []Intent{Blue, FuelOne, BoxThisLap, WindowOpens, PitExitNoRefuel, FuelLaps1} {
		for range 10 {
			x, _ := a.peek(i, 0)
			y, _ := b.peek(i, 0)
			if x != y {
				t.Fatalf("cambió el reparto de %v", i)
			}
			a.spend(i, x)
			b.spend(i, y)
		}
	}
}
