package livestrategy

import (
	"fmt"
	"io"
	"math/rand/v2"
	"testing"
	"time"

	"vantare/core/internal/domain"
	"vantare/core/internal/engineer"
)

type vozOrden struct{ hasta time.Duration }

func (*vozOrden) Clip(_ engineer.Locale, i engineer.Intent, _ uint8) (time.Duration, error) {
	if i >= engineer.BoxNowOrNext && i <= engineer.NoStopNeeded {
		return time.Second, nil
	}
	return 0, fmt.Errorf("sin clip")
}

func (v *vozOrden) Play(_ engineer.Locale, i engineer.Intent, _, _, _ uint8, now time.Duration) (bool, error) {
	if i < engineer.BoxNowOrNext || i > engineer.NoStopNeeded {
		return false, nil
	}
	v.hasta = now + time.Second
	return true, nil
}

func (v *vozOrden) Stop() error {
	v.hasta = 0
	return nil
}

func (v *vozOrden) Tick(now time.Duration) (bool, error) {
	if v.hasta == 0 || now < v.hasta {
		return false, nil
	}
	v.hasta = 0
	return true, nil
}

type medidaVoz struct {
	frases, max, primera, segunda, tarde, fueraSector, segundaTarde, espera, falsa int
}

func (m *medidaVoz) carrera(t *testing.T, r r13Race) r13Score {
	t.Helper()
	radio, err := engineer.NewRadio(engineer.LocaleEs, "")
	if err != nil {
		t.Fatal(err)
	}
	settings := engineer.DefaultSettings()
	settings.Enabled = true
	settings.Families.Fuel, settings.Families.Pitstops, settings.Families.Flags = false, false, false
	settings.Spotter = false
	if _, err := radio.Configure(settings); err != nil {
		t.Fatal(err)
	}
	radio.Seed(r.seed)
	var photo *domain.Snapshot
	var start order
	var heard order
	var progress float64
	var count int
	var now, sectorAt time.Duration
	var sector uint8
	radio.Simulate(&vozOrden{}, func(trace engineer.Trace) {
		i := trace.Intent
		if i < engineer.BoxNowOrNext || i > engineer.NoStopNeeded {
			return
		}
		switch trace.Kind {
		case engineer.TraceStarted:
			count++
			car := photo.State.PlayerCar()
			lap := uint64(car.Laps.Value) + 1
			s := photo.State.Player.Strategy.Value
			if s.Held && s.LastStopLap == 0 {
				m.espera++
			}
			start = order{}
			switch i {
			case engineer.BoxNowOrNext, engineer.BoxNextLap:
				if s.Verdict != domain.VerdictStop || uint64(s.LastStopLap) != lap+1 ||
					(i == engineer.BoxNowOrNext) != (s.FirstStopLap != 0 && uint64(s.FirstStopLap) <= lap) {
					m.falsa++
				}
			case engineer.BoxThisLap, engineer.BoxBox:
				withoutWindow := s.LastStopLap == 0 && (s.Alert == domain.StrategyAlertNow ||
					s.Reason == domain.StrategyNoWindow && float64(s.RaceLaps)+s.MarginLaps < 2.06)
				if s.Verdict != domain.VerdictStop || !withoutWindow && uint64(s.LastStopLap) != lap {
					m.falsa++
				}
				start = order{stop: true, last: lap, fuel: s.FuelAddL, energy: s.EnergyAdd, stops: int(s.Stops)}
				if withoutWindow {
					// Sin carga indicada, el piloto llena el depósito como en r13Run.
					start.fuel = photo.State.Player.Fuel.CapacityL.Value
				}
				if i == engineer.BoxThisLap {
					m.primera++
					if progress >= .5 {
						m.tarde++
						t.Logf("primera tarde: vuelta %d, %.1f%%, t=%.1f s", lap, progress*100, now.Seconds())
					}
				} else {
					m.segunda++
					if car.CurrentSector.Value != 2 {
						m.fueraSector++
					}
					if now != sectorAt {
						m.segundaTarde++
						t.Logf("segunda tras el cruce: vuelta %d, +%.1f s", lap, (now - sectorAt).Seconds())
					}
				}
			case engineer.NoStopNeeded:
				if s.Verdict != domain.VerdictFinish {
					m.falsa++
				}
			}
		case engineer.TraceEnded:
			switch i {
			case engineer.BoxThisLap, engineer.BoxBox, engineer.NoStopNeeded:
				heard = start
			}
		}
	})
	r.radio = func(at time.Duration, s *domain.Snapshot, done float64) {
		now = at
		if s == nil {
			if err := radio.Tick(now, io.Discard); err != nil {
				t.Fatal(err)
			}
			return
		}
		photo, progress = s, done
		car := s.State.PlayerCar()
		if sector != car.CurrentSector.Value {
			sector, sectorAt = car.CurrentSector.Value, now
		}
		if car.InPits.Value || heard.last != uint64(car.Laps.Value)+1 {
			heard = order{}
		}
		if err := radio.Ingest(s, &engineer.Applied{}, now, io.Discard); err != nil {
			t.Fatal(err)
		}
	}
	r.order = func(Advice) order { return heard }
	score := r13Run(r)
	m.frases += count
	m.max = max(m.max, count)
	return score
}

func TestR13PilotoDeRadio(t *testing.T) {
	for _, acc := range []bool{false, true} {
		for _, timed := range []bool{false, true} {
			for _, ve := range []float64{0, .85} {
				if acc && ve != 0 { // ACC no tiene energía virtual
					continue
				}
				t.Run(fmt.Sprintf("ACC=%v_tiempo=%v_energia=%.2f", acc, timed, ve), func(t *testing.T) {
					var m medidaVoz
					n, dryScreen, dryVoice, extraScreen, extraVoice, differences := 0, 0, 0, 0, 0, 0
					closed := 0
					for _, open := range []float64{0, .018, .5} {
						for _, variant := range []string{"limpia", "lluvia", "amarilla", "hueco", "cero"} {
							for seed := range uint64(2) {
								r := orderRace(seed+1, 24, timed, 0, .03, open)
								r.acc, r.ve, r.stint, r.step, r.order = acc, ve, 11, .5, publishedOrder
								if acc {
									r.game = 1
								}
								switch variant {
								case "lluvia":
									r.rains = [][2]float64{{860, 1100}}
								case "amarilla":
									r.yellows = [][2]float64{{860, 1010}}
								case "hueco":
									r.losses = [][2]float64{{860, 866}}
								case "cero":
									r.zeroLevel = []float64{860}
								}
								screen, voice := r13Run(r), m.carrera(t, r)
								ds, dv := screen.dry+screen.dryBlind, voice.dry+voice.dryBlind
								dryScreen, dryVoice = dryScreen+ds, dryVoice+dv
								closed += voice.dryClosed
								extraScreen, extraVoice = extraScreen+max(0, screen.extra), extraVoice+max(0, voice.extra)
								n++
								if ds != dv || max(0, screen.extra) != max(0, voice.extra) {
									differences++
									t.Logf("%s, abre %.1f%%, semilla %d: secos %d/%d, paradas %d/%d, extra %d/%d, voz %s",
										variant, 100*open, seed+1, ds, dv, screen.stops, voice.stops, screen.extra, voice.extra, voice.fact)
								}
							}
						}
					}
					t.Logf("%d carreras, secos pantalla/voz %d/%d (%d antes de abrir), extra %d/%d, diferencias %d, frases %d media %.2f máx %d, primeras %d tardías %d, segundas %d después del cruce %d fuera de sector %d, espera %d, contradicciones %d",
						n, dryScreen, dryVoice, closed, extraScreen, extraVoice, differences, m.frases, float64(m.frases)/float64(n), m.max,
						m.primera, m.tarde, m.segunda, m.segundaTarde, m.fueraSector, m.espera, m.falsa)
					if dryVoice > dryScreen || extraScreen != extraVoice || m.primera == 0 || m.segunda == 0 || m.espera != 0 || m.falsa != 0 || m.fueraSector != 0 {
						t.Error("regresión de carrera u órdenes fuera de lo publicado")
					}
				})
			}
		}
	}
}

func TestR13PilotoDeRadioCuandoLlegaLaLluvia(t *testing.T) {
	var m medidaVoz
	seeds := []uint64{300052} // la voz callaba en espera y dejaba seco al piloto
	for i := range uint64(22) {
		seeds = append(seeds, 200001+i, 300001+i)
	}
	for _, seed := range seeds {
		g := rand.New(rand.NewPCG(seed, 99))
		laps := 6 + g.IntN(30)
		r := orderRace(seed, laps, g.IntN(2) == 0, 0, .01+.02*g.Float64(), 0)
		r.stint = 5 + g.Float64()*float64(laps)
		r.step, r.order = .5, publishedOrder
		r.acc = g.IntN(3) == 0
		if r.acc {
			r.game = 1
		}
		r.rivals[0].pace = 97 + 6*g.Float64()
		start := float64(laps) * 100 * g.Float64() * .9
		r.rains = [][2]float64{{start, start + 100 + 600*g.Float64()}}

		screen, voice := r13Run(r), m.carrera(t, r)
		ds := screen.dry + screen.dryBlind - screen.dryClosed
		dv := voice.dry + voice.dryBlind - voice.dryClosed
		if dv > ds || max(0, voice.extra) > max(0, screen.extra) {
			t.Errorf("semilla %d: secos pantalla/voz %d/%d, extra %d/%d", seed, ds, dv, screen.extra, voice.extra)
		}
	}
	if m.espera != 0 || m.falsa != 0 {
		t.Errorf("órdenes en espera sin vuelta %d, contradicciones %d", m.espera, m.falsa)
	}
}
