package main

import (
	"bytes"
	"fmt"
	"os"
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
