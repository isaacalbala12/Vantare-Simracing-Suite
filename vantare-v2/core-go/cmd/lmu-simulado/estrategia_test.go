package main

import (
	"bytes"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"vantare/core/internal/livestrategy"
)

func TestEstrategiaCorta(t *testing.T) { strategyMatrix(t, 20*time.Minute) }

func TestEstrategiaLarga(t *testing.T) {
	if os.Getenv("VANTARE_ESTRATEGIA_LARGA") != "1" {
		t.Skip("matriz de resistencia")
	}
	strategyMatrix(t, time.Hour, 6*time.Hour, 24*time.Hour)
}

func strategyMatrix(t *testing.T, durations ...time.Duration) {
	reserve := livestrategy.Reserve{Laps: .25}
	for _, duration := range durations {
		for _, timed := range []bool{false, true} {
			mode := "vueltas"
			if timed {
				mode = "tiempo"
			}
			t.Run(fmt.Sprintf("%v/%s", duration, mode), func(t *testing.T) {
				var combined strategyScore
				for _, late := range []bool{false, true} {
					scenario := strategyScenario{duration, timed, late, 3049, livestrategy.Config{Fuel: reserve, Energy: reserve}}
					score, err := simulateStrategy(scenario, func(time.Duration, livestrategy.Advice) error { return nil })
					if err != nil {
						t.Fatal(err)
					}
					t.Logf("mitad=%v: %+v; cambios/h=%.1f", late, score, float64(score.changes)/duration.Hours())
					if score.falseFinish != 0 || score.limitError > 1 || score.loadError > 1 {
						t.Errorf("error del consejo contra la verdad: %+v", score)
					}
					combined.windows += score.windows
					combined.loads += score.loads
					combined.finishes += score.finishes
					combined.neutral += score.neutral
					combined.rain += score.rain
					combined.pit += score.pit
				}
				if combined.windows == 0 || combined.loads == 0 || combined.finishes == 0 || combined.neutral == 0 || combined.rain == 0 || combined.pit == 0 {
					t.Errorf("cobertura incompleta: %+v", combined)
				}
			})
		}
	}
}

func TestEstrategiaTexto(t *testing.T) {
	var out bytes.Buffer
	if err := estrategia([]string{"-por-tiempo"}, &out); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"coche de seguridad", "parada en curso", "cambio de lluvia", "No llegas", "Llegas", "fin de la carrera simulada"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("falta %q en:\n%s", want, &out)
		}
	}
}
