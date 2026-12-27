package main

import (
	"bytes"
	"fmt"
	"math/rand/v2"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"vantare/core/internal/livestrategy"
)

var quarterLap = livestrategy.Config{Fuel: livestrategy.Reserve{Laps: .25}, Energy: livestrategy.Reserve{Laps: .25}}

// strategySeeds reparte semillas en VANTARE_ESTRATEGIA_PARTE=i/n.
func strategySeeds(t testing.TB, normal int) []uint64 {
	t.Helper()
	n := normal
	if v, err := strconv.Atoi(os.Getenv("VANTARE_SEMILLAS")); err == nil {
		n = v
	}
	part, parts := 0, 1
	if v := os.Getenv("VANTARE_ESTRATEGIA_PARTE"); v != "" {
		if _, err := fmt.Sscanf(v, "%d/%d", &part, &parts); err != nil {
			t.Fatal(err)
		}
	}
	var seeds []uint64
	for i := range n {
		if i%parts == part {
			seeds = append(seeds, uint64(i+1))
		}
	}
	if one, err := strconv.ParseUint(os.Getenv("VANTARE_SEMILLA"), 10, 64); err == nil {
		seeds = []uint64{one}
	}
	return seeds
}

// scoreAll corre las semillas de dos en dos y suma sus medidas.
func scoreAll(t *testing.T, seeds []uint64, run func(uint64) (strategyScore, error)) strategyScore {
	t.Helper()
	var all strategyScore
	var mu sync.Mutex
	var wg sync.WaitGroup
	slots := make(chan struct{}, 2)
	for _, seed := range seeds {
		wg.Add(1)
		slots <- struct{}{}
		go func() {
			defer func() { <-slots; wg.Done() }()
			score, err := run(seed)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				t.Error(err)
			}
			if score.falseFinish+score.falseHeld+score.roundTrips+score.dry > 0 {
				t.Logf("semilla %d: falsos %d y %d en espera (faltan %.2f v), ida y vuelta %d, tirados %d", seed, score.falseFinish, score.falseHeld, score.worst, score.roundTrips, score.dry)
			}
			if len(score.raceLaps) > 0 && slices.Min(score.raceLaps) < 0 {
				t.Logf("semilla %d: %.0f vueltas de carrera de menos", seed, -slices.Min(score.raceLaps))
			}
			all.add(score)
		}()
	}
	wg.Wait()
	return all
}

func silent(time.Duration, livestrategy.Advice) error { return nil }

func TestEstrategiaCambios(t *testing.T) {
	durations := []time.Duration{time.Hour, 6 * time.Hour}
	if os.Getenv("VANTARE_ESTRATEGIA_LARGA") == "1" {
		durations = append(durations, 24*time.Hour)
	}
	for _, duration := range durations {
		for _, calm := range []bool{true, false} {
			for _, obey := range []bool{false, true} {
				t.Run(fmt.Sprintf("%v/calma=%v/obedece=%v", duration, calm, obey), func(t *testing.T) {
					score := scoreAll(t, strategySeeds(t, 12), func(seed uint64) (strategyScore, error) {
						return simulateStrategy(strategyScenario{duration: duration, timed: seed%2 == 0, late: seed%4 > 1, seed: seed, config: quarterLap, calm: calm, obey: obey}, silent)
					})
					t.Log(&score)
					strategyFailures(t, &score)
					// En una hora casi todo es calentamiento, parada y su cuenta
					// atrás: queda media hora limpia y se mide contra la carrera.
					rate, race := score.perHour()
					if duration == time.Hour {
						rate = race
					}
					if rate >= 4 {
						t.Errorf("%.2f cambios por hora", rate)
					}
				})
			}
		}
	}
}

func strategyFailures(t *testing.T, s *strategyScore) {
	t.Helper()
	if s.falseFinish+s.falseHeld+s.dry+s.roundTrips > 0 {
		t.Errorf("falsos %d y %d en espera, tirados %d, ida y vuelta %d", s.falseFinish, s.falseHeld, s.dry, s.roundTrips)
	}
	if s.finishes == 0 || len(s.limit) == 0 {
		t.Error("sin consejos que medir")
	}
}

// Carreras por tiempo con un líder de otra clase que dobla al piloto de 1 a 10
// veces, cambia con las paradas, a veces abandona y a veces para justo al final.
func multiclass(seed uint64, neutral bool) strategyScenario {
	rng := rand.New(rand.NewPCG(seed, 4))
	const pace = 120.0
	s := strategyScenario{timed: true, calm: true, seed: seed, config: quarterLap, pace: pace, obey: seed%2 == 0,
		duration: seconds(3600 * (.75 + 2*rng.Float64())), stint: 18 + 14*rng.Float64()}
	laps := s.duration.Seconds() / pace
	doubled := float64(1 + seed%10)
	fast := pace * laps / (laps + doubled)
	for i := range 3 {
		s.rivals = append(s.rivals, strategyRival{pace: fast * (1 + .001*float64(i)), ahead: .3 - .05*float64(i)*rng.Float64(),
			every: 14 + rng.IntN(20), atTheEnd: rng.IntN(2) == 0})
	}
	if seed%4 == 0 {
		s.rivals[0].retires = s.duration.Seconds() * rng.Float64()
	}
	if neutral { // hasta la mitad de la carrera tras el coche de seguridad
		at := s.duration.Seconds() * (.2 + .4*rng.Float64())
		s.neutral = [][2]float64{{at, at + s.duration.Seconds()*(.1+.25*rng.Float64())}}
	}
	return s
}

func TestEstrategiaMulticlase(t *testing.T) {
	for _, neutral := range []bool{false, true} {
		for _, group := range [][2]uint64{{1, 3}, {4, 6}, {7, 10}} {
			t.Run(fmt.Sprintf("neutralizada=%v/doblado=%d-%d", neutral, group[0], group[1]), func(t *testing.T) {
				var seeds []uint64
				for _, seed := range strategySeeds(t, 40) {
					if k := 1 + seed%10; k >= group[0] && k <= group[1] {
						seeds = append(seeds, seed)
					}
				}
				score := scoreAll(t, seeds, func(seed uint64) (strategyScore, error) {
					return simulateStrategy(multiclass(seed, neutral), silent)
				})
				t.Log(&score)
				strategyFailures(t, &score)
				if short := -slices.Min(score.raceLaps); short > 0 {
					t.Errorf("se quedó corto de %.0f vueltas de carrera", short)
				}
			})
		}
	}
}

func TestEstrategiaTexto(t *testing.T) {
	var out bytes.Buffer
	if err := estrategia([]string{"-por-tiempo", "-duracion", "1h"}, &out); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"coche de seguridad", "parada en curso", "cambio de lluvia", "No llegas", "Llegas", "En espera desde", "fin de la carrera simulada"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("falta %q en:\n%s", want, &out)
		}
	}
}
