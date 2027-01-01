package livestrategy

import (
	"bytes"
	"fmt"
	"io"
	"math/rand/v2"
	"slices"
	"testing"
	"time"

	"vantare/core/internal/domain"
	"vantare/core/internal/engineer"
)

type vozConPractica struct {
	vozOrden
	repostaje bool
	practica  bool
}

func (v *vozConPractica) esPractica(i engineer.Intent) bool {
	return i >= engineer.FuelLaps5 && i <= engineer.EnergyHalf
}

func (v *vozConPractica) Clip(l engineer.Locale, i engineer.Intent, take uint8) (time.Duration, error) {
	if i.Key() == "pitstops.exit_no_refuel" && v.repostaje || v.esPractica(i) && v.practica || i == engineer.FuelHalf && v.practica {
		return time.Second, nil
	}
	return v.vozOrden.Clip(l, i, take)
}

func (v *vozConPractica) Play(l engineer.Locale, i engineer.Intent, take, vol, noise uint8, now time.Duration) (bool, error) {
	if i.Key() == "pitstops.exit_no_refuel" && v.repostaje || v.esPractica(i) && v.practica || i == engineer.FuelHalf && v.practica {
		v.hasta = now + time.Second
		return true, nil
	}
	return v.vozOrden.Play(l, i, take, vol, noise, now)
}

// TestR13PracticaVueltasYMediaEnergia simula prácticas con semillas fijas para
// LMU (sin y con energía virtual) y ACC con consumo variable (±3 % y ±5 %),
// comprobando 0 casos en que se anuncien más vueltas de las que da de verdad.
func TestR13PracticaVueltasYMediaEnergia(t *testing.T) {
	for _, sc := range []struct {
		name      string
		sim       string
		class     string
		baseFuel  float64
		capFuel   float64
		baseVE    float64 // 0 = sin energía
		variation float64
		stints    int
	}{
		{"LMU ±3%", "lmu", "LMP2", 3.5, 75, 0, 0.03, 250},
		{"LMU ±5%", "lmu", "LMP2", 3.5, 75, 0, 0.05, 250},
		{"LMU-VE ±3%", "lmu", "Hypercar", 3.8, 100, 0.06, 0.03, 250},
		{"LMU-VE ±5%", "lmu", "Hypercar", 3.8, 100, 0.06, 0.05, 250},
		{"ACC ±3%", "acc", "GT3", 3.2, 120, 0, 0.03, 250},
		{"ACC ±5%", "acc", "GT3", 3.2, 120, 0, 0.05, 250},
	} {
		t.Run(sc.name, func(t *testing.T) {
			t.Parallel()
			rng := rand.New(rand.NewPCG(3049, uint64(len(sc.name)*131+int(sc.variation*1000))))
			counts := map[int]int{}
			minExtra := map[int]int{5: 99, 3: 99, 2: 99, 1: 99}
			sumExtra := map[int]int{}
			maxExtra := map[int]int{}
			misses := 0
			for st := range sc.stints {
				r, err := engineer.NewRadio(engineer.LocaleEs, "")
				if err != nil {
					t.Fatal(err)
				}
				settings := engineer.DefaultSettings()
				settings.Enabled, settings.Spotter = true, false
				settings.Families.Pitstops, settings.Families.Flags = false, false
				settings.Families.Fuel = true
				if _, err := r.Configure(settings); err != nil {
					t.Fatal(err)
				}
				r.Seed(uint64(3049 + st))
				var spoken []engineer.Intent
				r.Simulate(&vozConPractica{practica: true}, func(tr engineer.Trace) {
					if tr.Kind == engineer.TraceStarted && tr.Intent >= engineer.FuelLaps5 && tr.Intent <= engineer.EnergyLaps1 {
						spoken = append(spoken, tr.Intent)
					}
				})
				nLaps := 40
				fuelBurns := make([]float64, nLaps)
				veBurns := make([]float64, nLaps)
				for i := range nLaps {
					fuelBurns[i] = sc.baseFuel * (1 + (rng.Float64()*2-1)*sc.variation)
					if sc.baseVE > 0 {
						veBurns[i] = sc.baseVE * (1 + (rng.Float64()*2-1)*sc.variation)
					}
				}
				fuel := min(sc.capFuel, sc.baseFuel*(9.0+6.0*rng.Float64()))
				ve := 0.0
				if sc.baseVE > 0 {
					ve = min(1.0, sc.baseVE*(9.0+6.0*rng.Float64()))
				}
				s := &domain.Snapshot{Epoch: 1}
				s.Origin.Source.Simulator = sc.sim
				s.State.SourceState = domain.SourceStateLive
				s.State.DrivingSituation = domain.DrivingSituationOnTrack
				s.State.Session.ID = 1
				s.State.Session.Kind = domain.Reliable(domain.SessionKind{Tag: domain.SessionKindPractice})
				s.State.Session.State = domain.Reliable(domain.SessionStateRunning)
				s.State.Cars = []domain.Car{{
					ID: 1, Class: &domain.Class{ID: 1, Name: sc.class},
					Laps: domain.Reliable(uint32(0)), InPits: domain.Reliable(false),
				}}
				s.State.Player = &domain.Player{
					Car: 1,
					Telemetry: domain.Telemetry{
						SpeedMps: domain.Reliable(50.0), Throttle: domain.Reliable(1.0), Brake: domain.Reliable(0.0),
					},
					Fuel: domain.Fuel{LevelL: domain.Reliable(fuel), CapacityL: domain.Reliable(sc.capFuel)},
				}
				if sc.baseVE > 0 {
					s.State.Player.Fuel.Energy = domain.Reliable(ve)
				}
				var hist []domain.FuelLap
				var veHist []float64
				now := time.Second
				// Vuelta 0 es salida de boxes: se ingiere para que la radio vea el
				// cruce 0->1 y mida la energía desde la vuelta 1, igual que core/fuel.go.
				if err := r.Ingest(s, &engineer.Applied{}, now, io.Discard); err != nil {
					t.Fatal(err)
				}
				now += 200 * time.Millisecond
				fuel -= fuelBurns[0]
				if sc.baseVE > 0 {
					ve -= veBurns[0]
					s.State.Player.Fuel.Energy = domain.Reliable(ve)
				}
				s.State.Player.Fuel.LevelL = domain.Reliable(fuel)
				s.State.Cars[0].Laps = domain.Reliable(uint32(1))
				s.Sequence++
				if err := r.Ingest(s, &engineer.Applied{}, now, io.Discard); err != nil {
					t.Fatal(err)
				}
				now += 200 * time.Millisecond
				for lap := 1; lap < nLaps && fuel > 0 && (sc.baseVE == 0 || ve > 0); lap++ {
					fuel -= fuelBurns[lap]
					if sc.baseVE > 0 {
						ve -= veBurns[lap]
						veHist = append(veHist, veBurns[lap])
						n := min(len(veHist), 3)
						sum := 0.0
						for _, b := range veHist[len(veHist)-n:] {
							sum += b
						}
						s.State.Player.Fuel.EnergyPerLap = domain.Estimated(sum / float64(n))
						s.State.Player.Fuel.Energy = domain.Reliable(ve)
					}
					if fuel <= 0 || sc.baseVE > 0 && ve <= 0 {
						break
					}
					hist = append(hist, domain.FuelLap{Lap: uint32(lap), Liters: fuelBurns[lap], Ok: true})
					var arr [10]domain.FuelLap
					start := max(0, len(hist)-10)
					copy(arr[:], hist[start:])
					s.State.Player.Fuel.History = arr
					s.State.Player.Fuel.LevelL = domain.Reliable(fuel)
					s.State.Cars[0].Laps = domain.Reliable(uint32(lap + 1))
					s.Sequence++
					before := len(spoken)
					if err := r.Ingest(s, &engineer.Applied{}, now, io.Discard); err != nil {
						t.Fatal(err)
					}
					for range 8 {
						now += 200 * time.Millisecond
						s.Sequence++
						if err := r.Ingest(s, &engineer.Applied{}, now, io.Discard); err != nil {
							t.Fatal(err)
						}
					}
					now += 200 * time.Millisecond
					// Contar vueltas reales enteras que aún da desde aquí.
					remF, remE := fuel, ve
					actual := 0
					for j := lap + 1; j < nLaps; j++ {
						if remF >= fuelBurns[j] && (sc.baseVE == 0 || remE >= veBurns[j]) {
							remF -= fuelBurns[j]
							if sc.baseVE > 0 {
								remE -= veBurns[j]
							}
							actual++
						} else {
							break
						}
					}
					for _, it := range spoken[before:] {
						var n int
						switch it {
						case engineer.FuelLaps5, engineer.EnergyLaps5:
							n = 5
						case engineer.FuelLaps3, engineer.EnergyLaps3:
							n = 3
						case engineer.FuelLaps2, engineer.EnergyLaps2:
							n = 2
						case engineer.FuelLaps1, engineer.EnergyLaps1:
							n = 1
						}
						counts[n]++
						extra := actual - n
						sumExtra[n] += extra
						if extra < minExtra[n] {
							minExtra[n] = extra
						}
						if extra > maxExtra[n] {
							maxExtra[n] = extra
						}
						if actual < n {
							misses++
							t.Errorf("tanda %d vuelta %d: dijo %s (%d), solo dio %d (fuel=%.2f ve=%.4f)",
								st, lap, it.Key(), n, actual, fuel, ve)
						}
					}
				}
			}
			for _, n := range []int{5, 3, 2, 1} {
				if counts[n] == 0 {
					t.Errorf("no salió N=%d", n)
					continue
				}
				t.Logf("N=%d: %d avisos, vueltas reales extra mín=%d media=%.2f máx=%d",
					n, counts[n], minExtra[n], float64(sumExtra[n])/float64(counts[n]), maxExtra[n])
			}
			if misses != 0 {
				t.Fatalf("%d avisos prometieron más vueltas de las reales", misses)
			}
		})
	}
}

// TestR13OrdenesIgualesConClipsNuevos comprueba que las órdenes de parar,
// ventana y «sin repostar» salen iguales y a la misma hora con y sin los clips
// de práctica y media energía.
func TestR13OrdenesIgualesConClipsNuevos(t *testing.T) {
	for _, mode := range []struct {
		name string
		acc  bool
		ve   float64
	}{
		{"LMU", false, 0}, {"LMU-VE", false, .85}, {"ACC", true, 0},
	} {
		t.Run(mode.name, func(t *testing.T) {
			t.Parallel()
			for s := range uint64(4) {
				seed := 304901 + s
				r := orderRace(seed, 25, false, 0, .03, 0)
				r.acc, r.ve, r.step, r.stint, r.order = mode.acc, mode.ve, .5, 11, publishedOrder
				if mode.acc {
					r.game = 1
				}
				r.through = 7
				var times [2][]instanteOrden
				var radios [2]*engineer.Radio
				var at time.Duration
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
					radio.Simulate(&vozConPractica{vozOrden: vozOrden{ventana: true}, repostaje: true, practica: j == 1}, func(tr engineer.Trace) {
						if tr.Kind != engineer.TraceStarted {
							return
						}
						if tr.Intent >= engineer.BoxNowOrNext && tr.Intent <= engineer.NoStopNeeded ||
							familiaVentana(tr.Intent) != "" || tr.Intent.Key() == "pitstops.exit_no_refuel" {
							times[j] = append(times[j], instanteOrden{at, tr.Intent, tr.Variant})
						}
					})
					radios[j] = radio
				}
				var out [2]bytes.Buffer
				r.radio = func(now time.Duration, photo *domain.Snapshot, progress float64) {
					at = now
					if photo == nil {
						for j, radio := range radios {
							if err := radio.Tick(now, &out[j]); err != nil {
								t.Fatal(err)
							}
						}
						return
					}
					telemetry := &photo.State.Player.Telemetry
					telemetry.SpeedMps = domain.Reliable(50.0)
					telemetry.Throttle, telemetry.Brake = domain.Reliable(1.0), domain.Reliable(0.0)
					if progress >= .55 && progress < .65 {
						telemetry.Throttle.Value, telemetry.Brake.Value = 0, .6
					}
					for j, radio := range radios {
						if err := radio.Ingest(photo, &engineer.Applied{}, now, &out[j]); err != nil {
							t.Fatal(err)
						}
					}
				}
				r13Run(r)
				if !slices.Equal(times[0], times[1]) {
					t.Errorf("semilla %d: cambiaron las órdenes o ventana:\n sin=%v\n con=%v", seed, times[0], times[1])
				}
				if len(times[0]) == 0 {
					t.Errorf("semilla %d: sin órdenes", seed)
				}
			}
			_ = fmt.Sprint(time.Second)
		})
	}
}
