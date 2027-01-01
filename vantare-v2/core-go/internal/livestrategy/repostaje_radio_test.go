package livestrategy

import (
	"fmt"
	"io"
	"slices"
	"testing"
	"time"

	"vantare/core/internal/domain"
	"vantare/core/internal/engineer"
	"vantare/core/internal/flows"
)

type vozRepostaje struct {
	vozOrden
	repostaje bool
}

func (v *vozRepostaje) Clip(l engineer.Locale, i engineer.Intent, take uint8) (time.Duration, error) {
	if i.Key() == "pitstops.exit_no_refuel" && v.repostaje {
		return time.Second, nil
	}
	return v.vozOrden.Clip(l, i, take)
}

func (v *vozRepostaje) Play(l engineer.Locale, i engineer.Intent, take, vol, noise uint8, now time.Duration) (bool, error) {
	if i.Key() == "pitstops.exit_no_refuel" && v.repostaje {
		v.hasta = now + time.Second
		return true, nil
	}
	return v.vozOrden.Play(l, i, take, vol, noise, now)
}

func TestR13RadioSinRepostar(t *testing.T) {
	for _, mode := range []struct {
		name string
		acc  bool
		ve   float64
	}{
		{"LMU", false, 0}, {"LMU-VE", false, .85}, {"ACC", true, 0},
	} {
		for _, timed := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s_tiempo=%v", mode.name, timed), func(t *testing.T) {
				t.Parallel()
				var loaded, empty, alerts, falseAlerts, orders, windows int
				var maxRise float64
				for s := range uint64(12) {
					seed := 304901 + s
					r := orderRace(seed, 25, timed, 0, .03, 0)
					r.acc, r.ve, r.step, r.stint, r.order = mode.acc, mode.ve, .5, 11, publishedOrder
					if mode.acc {
						r.game = 1
					}
					// 0,02 L por foto: ventana completa de ruido de 0,04 L.
					r.levelNoise = .02 / (90 / r.stint)
					if s%2 == 0 {
						r.partial = 8
					} else {
						r.through = 7
					}
					var in, visiting, loadedThis bool
					var trueLow, measuredLow float64
					var times [2][]instanteOrden
					var radios [2]*engineer.Radio
					var at time.Duration
					var spoke bool
					for j := range radios {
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
						radio.Seed(seed)
						radio.Simulate(&vozRepostaje{vozOrden: vozOrden{ventana: true}, repostaje: j == 1}, func(tr engineer.Trace) {
							if tr.Kind != engineer.TraceStarted {
								return
							}
							switch {
							case tr.Intent.Key() == "pitstops.exit_no_refuel":
								spoke = true
							case tr.Intent >= engineer.BoxNowOrNext && tr.Intent <= engineer.NoStopNeeded || familiaVentana(tr.Intent) != "":
								times[j] = append(times[j], instanteOrden{at, tr.Intent, tr.Variant})
							}
						})
						radios[j] = radio
					}
					var measured float64
					r.radio = func(now time.Duration, photo *domain.Snapshot, progress float64) {
						at = now
						if photo == nil {
							for _, radio := range radios {
								if err := radio.Tick(now, io.Discard); err != nil {
									t.Fatal(err)
								}
							}
							return
						}
						car := photo.State.PlayerCar()
						telemetry := &photo.State.Player.Telemetry
						telemetry.SpeedMps = domain.Reliable(50.0)
						telemetry.Throttle, telemetry.Brake = domain.Reliable(1.0), domain.Reliable(0.0)
						if progress >= .55 && progress < .65 {
							telemetry.Throttle.Value, telemetry.Brake.Value = 0, .6
						}
						var applied engineer.Applied
						if in && !car.InPits.Value {
							applied.Event = &flows.PitEvent{Cursor: flows.Cursor{Epoch: photo.Epoch},
								Session: photo.State.Session.ID, Car: car.ID, Sequence: photo.Sequence, WasInPits: true}
						}
						if car.InPits.Value && !in {
							visiting, loadedThis, spoke = true, false, false
						}
						in = car.InPits.Value
						measured = photo.State.Player.Fuel.LevelL.Value
						for _, radio := range radios {
							if err := radio.Ingest(photo, &applied, now, io.Discard); err != nil {
								t.Fatal(err)
							}
						}
					}
					r.see = func(_ float64, _ int, _, level float64, _ Advice) {
						if visiting {
							loadedThis = loadedThis || level > trueLow+1e-8
							if !loadedThis {
								maxRise = max(maxRise, measured-measuredLow)
							}
							if !in {
								if loadedThis {
									loaded++
								} else {
									empty++
								}
								if spoke {
									alerts++
									if loadedThis {
										falseAlerts++
									}
								}
								visiting = false
							}
							trueLow, measuredLow = min(trueLow, level), min(measuredLow, measured)
						} else {
							trueLow, measuredLow = level, measured
						}
					}
					r13Run(r)
					if !slices.Equal(times[0], times[1]) {
						t.Errorf("semilla %d: cambiaron las órdenes o los avisos de ventana", seed)
					}
					for _, sent := range times[0] {
						if familiaVentana(sent.intent) != "" {
							windows++
						} else {
							orders++
						}
					}
				}
				t.Logf("12 carreras, %d pasos con carga, %d sin carga, %d avisos, %d falsos, subida máxima sin carga %.4f L; %d órdenes y %d avisos de ventana o cuenta",
					loaded, empty, alerts, falseAlerts, maxRise, orders, windows)
				if loaded == 0 || empty == 0 || alerts != empty || falseAlerts != 0 || orders == 0 || windows == 0 {
					t.Error("faltan casos o se avisó después de cargar")
				}
			})
		}
	}
}
