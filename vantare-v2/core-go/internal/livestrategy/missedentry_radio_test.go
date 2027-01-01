package livestrategy

import (
	"fmt"
	"io"
	"sync/atomic"
	"testing"
	"time"

	"vantare/core/internal/domain"
	"vantare/core/internal/engineer"
)

type vozEntradaPasada struct{ vozOrden }

func (v *vozEntradaPasada) Clip(l engineer.Locale, i engineer.Intent, n uint8) (time.Duration, error) {
	if i >= engineer.MissedEntry && i <= engineer.MissedEntryNotEnough {
		return time.Second, nil
	}
	return v.vozOrden.Clip(l, i, n)
}

func (v *vozEntradaPasada) Play(l engineer.Locale, i engineer.Intent, n, volume, noise uint8, now time.Duration) (bool, error) {
	if i >= engineer.MissedEntry && i <= engineer.MissedEntryNotEnough {
		v.hasta = now + 2*time.Second
		return true, nil
	}
	return v.vozOrden.Play(l, i, n, volume, noise, now)
}

func TestRadioEntradaPasada(t *testing.T) {
	var seenOneMore, seenNotEnough, seenSilent atomic.Int64
	t.Cleanup(func() {
		if seenOneMore.Load() == 0 || seenNotEnough.Load() == 0 || seenSilent.Load() == 0 {
			t.Errorf("faltan respuestas: te_da=%d no_llegas=%d callados=%d",
				seenOneMore.Load(), seenNotEnough.Load(), seenSilent.Load())
		}
	})
	checkSkip := func(t *testing.T, race r13Race, sim, class string, skipAt int) {
		t.Helper()
		got := carreraEntradaPasadaN(t, race, sim, class, true, 0, skipAt)
		switch got.diagnosis {
		case engineer.MissedEntryOneMoreLap:
			seenOneMore.Add(1)
		case engineer.MissedEntryNotEnough:
			seenNotEnough.Add(1)
		case engineer.IntentNone:
			seenSilent.Add(1)
		}
		if got.warnings != 1 || !got.checked ||
			got.diagnosis != engineer.IntentNone && got.diagnosis != engineer.MissedEntryOneMoreLap && got.diagnosis != engineer.MissedEntryNotEnough ||
			got.diagnosis == engineer.MissedEntryOneMoreLap && !got.arrived ||
			got.diagnosis == engineer.MissedEntryNotEnough && got.arrived {
			t.Fatalf("semilla %d: %+v", race.seed, got)
		}
	}
	for _, car := range []struct {
		sim, class string
		ve         float64
	}{
		{"lmu", "LMP2", 0}, {"lmu", "Hypercar", .85}, {"acc", "GT3", 0},
	} {
		for _, entry := range []float64{.85, .94, .98, .03} {
			for _, timed := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/%s/%g/tiempo=%v", car.sim, car.class, entry, timed), func(t *testing.T) {
					t.Parallel()
					for seed := uint64(1); seed <= 10; seed++ {
						race := orderRace(seed, 24, timed, 0, .03, 0)
						race.acc, race.pitAt, race.step, race.stint, race.ve = car.sim == "acc", entry, .25, 11, car.ve
						if race.acc {
							race.game = 1
						}
						if seed <= 3 {
							for _, delay := range []time.Duration{0, 500 * time.Millisecond} {
								got := carreraEntradaPasadaN(t, race, car.sim, car.class, false, delay, 1)
								if got.warnings != 0 || !got.ordered {
									t.Fatalf("piloto que entra, retraso %v: %+v", delay, got)
								}
							}
						}
						checkSkip(t, race, car.sim, car.class, 1)
					}
				})
			}
		}
	}
	// Combustible claramente insuficiente (< 1 vuelta tras saltarse dos entradas).
	for _, car := range []struct{ sim, class string }{{"lmu", "LMP2"}, {"acc", "GT3"}} {
		for _, entry := range []float64{.30, .50} {
			for _, timed := range []bool{false, true} {
				t.Run(fmt.Sprintf("corto/%s/%s/%g/tiempo=%v", car.sim, car.class, entry, timed), func(t *testing.T) {
					t.Parallel()
					for seed := uint64(1); seed <= 3; seed++ {
						race := orderRace(seed, 24, timed, 0, .03, 0)
						race.acc, race.pitAt, race.step, race.stint = car.sim == "acc", entry, .25, 11
						if race.acc {
							race.game = 1
						}
						got := carreraEntradaPasadaN(t, race, car.sim, car.class, true, 0, 2)
						if got.warnings != 1 || !got.checked || got.diagnosis != engineer.MissedEntryNotEnough || got.arrived {
							t.Fatalf("corto semilla %d: %+v", seed, got)
						}
						seenNotEnough.Add(1)
					}
				})
			}
		}
	}
}

type missedRaceResult struct {
	warnings                  int
	diagnosis                 engineer.Intent
	ordered, checked, arrived bool
}

func carreraEntradaPasadaN(t *testing.T, race r13Race, sim, class string, skip bool, delay time.Duration, skipAt int) (result missedRaceResult) {
	t.Helper()
	radio, err := engineer.NewRadio(engineer.LocaleEs, "")
	if err != nil {
		t.Fatal(err)
	}
	settings := engineer.DefaultSettings()
	settings.Enabled, settings.Spotter = true, false
	settings.Families.Fuel, settings.Families.Pitstops, settings.Families.Flags = false, false, false
	if _, err := radio.Configure(settings); err != nil {
		t.Fatal(err)
	}
	radio.Seed(race.seed)
	var photo *domain.Snapshot
	var started, heard, skipped order
	var priorFuel, priorEnergy float64
	var recovered, warningOnSkippedLap bool
	var pitsSince time.Duration
	skipCount := 0
	radio.Simulate(&vozEntradaPasada{}, func(trace engineer.Trace) {
		switch trace.Kind {
		case engineer.TraceStarted:
			if trace.Intent == engineer.MissedEntry {
				warningOnSkippedLap = skipped.stop && uint64(photo.State.PlayerCar().Laps.Value)+1 == skipped.last
			}
			if trace.Intent == engineer.BoxThisLap || trace.Intent == engineer.BoxBox {
				a := photo.State.Player.Strategy.Value
				lap := uint64(photo.State.PlayerCar().Laps.Value) + 1
				started = order{stop: true, last: max(lap, uint64(a.LastStopLap)), fuel: a.FuelAddL, energy: a.EnergyAdd, stops: int(a.Stops)}
				if a.LastStopLap == 0 {
					started.fuel = photo.State.Player.Fuel.CapacityL.Value
				}
			}
		case engineer.TraceEnded:
			switch trace.Intent {
			case engineer.BoxThisLap, engineer.BoxBox:
				heard = started
				result.ordered = true
			case engineer.NoStopNeeded:
				heard = order{}
			case engineer.MissedEntry:
				if !skip || warningOnSkippedLap {
					result.warnings++
				}
			case engineer.MissedEntryOneMoreLap, engineer.MissedEntryNotEnough:
				if warningOnSkippedLap && result.diagnosis == engineer.IntentNone {
					result.diagnosis = trace.Intent
				}
			}
		}
	})
	offset := learnRadioEntry(t, radio, sim, race.pitAt)
	race.radio = func(at time.Duration, s *domain.Snapshot, progress float64) {
		now := offset + at
		if s == nil {
			if err := radio.Tick(now, io.Discard); err != nil {
				t.Fatal(err)
			}
			return
		}
		photo = s
		s.Origin.Source.Simulator = sim
		s.State.Session.TrackName = domain.Reliable(radioPitTrack)
		s.State.Session.State = domain.Reliable(domain.SessionStateRunning)
		car := s.State.PlayerCar()
		car.Class = &domain.Class{Name: class}
		pace := car.EstimatedLapS.Value
		s.State.Player.Telemetry.SpeedMps = domain.Reliable(5000 / pace)
		lap := uint64(car.Laps.Value) + 1
		actualPits := car.InPits.Value
		if actualPits {
			if pitsSince == 0 {
				pitsSince = now
			}
			car.InPits.Value = now-pitsSince >= delay
		} else {
			pitsSince = 0
		}
		if heard.last < lap || actualPits {
			heard = order{}
		}
		f := s.State.Player.Fuel
		if skipped.stop && !result.checked {
			// El simulador vuelve a llenar de golpe si el piloto se queda seco.
			recovered = recovered || f.LevelL.Value > priorFuel+1 || race.ve > 0 && f.Energy.Value > priorEnergy+.05
			if lap == skipped.last+1 && progress >= race.pitAt {
				result.checked = true
				result.arrived = !recovered && f.LevelL.Value > 0 && (race.ve == 0 || f.Energy.Value > 0)
			}
		}
		priorFuel, priorEnergy = f.LevelL.Value, f.Energy.Value
		if err := radio.Ingest(s, &engineer.Applied{}, now, io.Discard); err != nil {
			t.Fatal(err)
		}
	}
	race.order = func(Advice) order {
		car := photo.State.PlayerCar()
		lap := uint64(car.Laps.Value) + 1
		if skip && !skipped.stop && heard.stop && heard.last == lap {
			skipCount++
			if skipCount == skipAt {
				skipped = heard
			}
			return order{}
		}
		if skipped.stop && lap == skipped.last+1 {
			// Entra en la siguiente sin repostar durante la prueba.
			return order{stop: true, last: lap}
		}
		return heard
	}
	r13Run(race)
	return result
}
