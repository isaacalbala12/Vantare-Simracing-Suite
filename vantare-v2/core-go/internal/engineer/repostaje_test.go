package engineer

import (
	"bytes"
	"slices"
	"testing"
	"time"

	"vantare/core/internal/domain"
	"vantare/core/internal/flows"
)

type vozRepostaje struct {
	brief
	sinClip bool
}

func (v vozRepostaje) clip(l Locale, i Intent, take uint8) (time.Duration, error) {
	if v.sinClip && i == PitExitNoRefuel {
		return 0, clipError{"NotFound", "sin clip"}
	}
	return v.brief.clip(l, i, take)
}

func TestSalidaSinRepostar(t *testing.T) {
	for _, c := range []struct {
		name, sim             string
		reason                domain.StrategyReason
		fuel, energy          float64 // incremento en la parada
		before, entry, during func(*domain.Snapshot)
		gap, sinClip, warn    bool
	}{
		{name: "LMU sin carga y con oscilación", sim: "lmu", reason: domain.StrategyFuel, fuel: .039, warn: true},
		{name: "ACC sin carga", sim: "acc", reason: domain.StrategyFuelOnly, warn: true},
		{name: "carga completa", sim: "lmu", reason: domain.StrategyFuel, fuel: 20},
		{name: "ACC carga parcial que se consume antes de salir", sim: "acc", reason: domain.StrategyFuelOnly, fuel: .12},
		{name: "energía sin carga", sim: "lmu", reason: domain.StrategyEnergy, energy: .0019, warn: true},
		{name: "energía recargada aunque no entre gasolina", sim: "lmu", reason: domain.StrategyEnergy, energy: .1},
		{name: "energía parcial", sim: "lmu", reason: domain.StrategyEnergy, energy: .003},
		{name: "gasolina parcial con energía limitante", sim: "lmu", reason: domain.StrategyEnergy, fuel: .12},
		{name: "energía ausente", reason: domain.StrategyEnergy, before: func(s *domain.Snapshot) {
			s.State.Player.Fuel.Energy.Level = domain.QualityUnavailable
		}},
		{name: "nivel caducado dentro", reason: domain.StrategyFuel, during: func(s *domain.Snapshot) {
			s.State.Player.Fuel.LevelL.Level = domain.QualityStale
		}},
		{name: "sanción conocida antes de entrar", reason: domain.StrategyFuel, before: func(s *domain.Snapshot) {
			s.State.Cars[0].PendingPenalties = domain.Estimated(uint32(1))
		}},
		{name: "sanción conocida al entrar", reason: domain.StrategyFuel, entry: func(s *domain.Snapshot) {
			s.State.Cars[0].PendingPenalties = domain.Reliable(uint32(1))
		}},
		{name: "paso por garaje", reason: domain.StrategyFuel, during: func(s *domain.Snapshot) {
			s.State.DrivingSituation = domain.DrivingSituationGarage
		}},
		{name: "sin carrera", reason: domain.StrategyFuel, before: func(s *domain.Snapshot) {
			s.State.Session.Kind.Value.Tag = domain.SessionKindQualifying
		}},
		{name: "formación", reason: domain.StrategyFuel, before: func(s *domain.Snapshot) {
			s.State.Session.Timing.StartPhase = domain.Reliable(domain.StartPhaseFormation)
		}},
		{name: "sin necesidad de parar", reason: domain.StrategyFuel, before: func(s *domain.Snapshot) {
			s.State.Player.Strategy.Value.Verdict = domain.VerdictFinish
		}},
		{name: "sin vuelta límite ni ahora", reason: domain.StrategyFuel, before: func(s *domain.Snapshot) {
			s.State.Player.Strategy.Value.LastStopLap = 0
		}},
		{name: "ahora sin vuelta límite", sim: "acc", reason: domain.StrategyFuel, before: func(s *domain.Snapshot) {
			s.State.Player.Strategy.Value.LastStopLap = 0
			s.State.Player.Strategy.Value.Alert = domain.StrategyAlertNow
		}, warn: true},
		{name: "corte", reason: domain.StrategyFuel, gap: true},
		{name: "sin clip", reason: domain.StrategyFuel, sinClip: true},
		{name: "fuente limitante desconocida", sim: "lmu", reason: domain.StrategyNoWindow},
		{name: "cambio de sesión", reason: domain.StrategyFuel, entry: func(s *domain.Snapshot) {
			s.State.Session.ID++
		}},
		{name: "cambio de época", reason: domain.StrategyFuel, entry: func(s *domain.Snapshot) {
			s.Epoch++
		}},
		{name: "cambio de coche", reason: domain.StrategyFuel, entry: func(s *domain.Snapshot) {
			s.State.Player.Car++
			s.State.Cars[0].ID++
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			r, voice, s := prepararOrden(t)
			r.Seed(3049)
			r.voice = vozRepostaje{brief{voice}, c.sinClip}
			s.Origin.Source.Simulator = c.sim
			s.State.Session.ID = 1
			s.State.Player.Strategy.Value.Reason = c.reason
			s.State.Player.Fuel.LevelL = domain.Reliable(10.0)
			s.State.Player.Fuel.Energy = domain.Reliable(.2)
			car := s.State.PlayerCar()
			var out bytes.Buffer
			photo := func(at time.Duration, event *flows.PitEvent) {
				t.Helper()
				s.Sequence++
				ingest(t, r, s, Applied{Event: event}, at, &out)
			}
			if c.before != nil {
				c.before(s)
			}
			photo(time.Second, nil)
			car.InPits.Value = true
			car.PendingPenalties = domain.Reliable(uint32(0))
			if c.entry != nil {
				c.entry(s)
			}
			s.State.Player.Strategy = domain.Estimated(domain.Strategy{Reason: domain.StrategyPits})
			s.State.Player.Fuel.LevelL.Value = 9.95
			photo(1100*ms, nil)
			if c.during != nil {
				c.during(s)
			}
			car.PendingPenalties = domain.Reliable(uint32(0))
			s.State.Player.Fuel.LevelL.Value += c.fuel
			s.State.Player.Fuel.Energy.Value += c.energy
			photo(1200*ms, nil)
			s.State.DrivingSituation = domain.DrivingSituationOnTrack
			car.InPits.Value = false
			s.State.Player.Fuel.LevelL = domain.Reliable(9.9)
			at := 1300 * ms
			if c.gap {
				at += time.Second
			}
			exit := &flows.PitEvent{Cursor: flows.Cursor{Epoch: s.Epoch}, Session: s.State.Session.ID,
				Car: car.ID, Sequence: s.Sequence + 1, WasInPits: true}
			// El hecho acompaña una foto posterior a la del cambio.
			s.Sequence++
			photo(at, exit)
			photo(at+100*ms, nil)
			want := PitExit
			if c.warn {
				want = PitExitNoRefuel
			}
			if !slices.Equal(voice.intents, []Intent{want}) {
				t.Errorf("avisos %v, quería %s, salida %s", voice.intents, want.Key(), out.String())
			}
			if c.sinClip && bytes.Contains(out.Bytes(), []byte(PitExitNoRefuel.Key())) {
				t.Errorf("aviso escrito sin clip: %s", out.String())
			}
		})
	}
}
