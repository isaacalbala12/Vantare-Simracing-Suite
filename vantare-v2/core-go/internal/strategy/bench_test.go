package strategy

import (
	"context"
	"fmt"
	"testing"
)

// Fuji a 1, 6 y 24 horas, con el presupuesto de candidatos del Hub y sin que
// mande el reloj.
var raceHours = []struct{ hours, laps uint32 }{{1, 40}, {6, 236}, {24, 944}}

// El cálculo del formulario, con su plan de respaldo.
func BenchmarkManual(b *testing.B) {
	for _, race := range raceHours {
		b.Run(fmt.Sprintf("%dh", race.hours), func(b *testing.B) {
			input := fuji(b, race.laps, true, 250_000)
			prepared, err := PrepareManual(input)
			if err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			for b.Loop() {
				out, err := Calculate(context.Background(), &prepared, SourceOpen)
				if err != nil || !out.Result.Feasible {
					b.Fatal(err)
				}
			}
		})
	}
}

// La búsqueda con todas las dimensiones, por duración.
func BenchmarkExtended(b *testing.B) {
	for _, race := range raceHours {
		b.Run(fmt.Sprintf("%dh", race.hours), func(b *testing.B) {
			input := fujiInput(b)
			input.RaceLaps = race.laps
			input.Extra["raceDurationSeconds"] = int64(race.hours * 3600)
			input.Budget = Budget{P95Millis: 60_000, MaxCandidates: 250_000, MaxIterations: 1_000_000}
			b.ReportAllocs()
			for b.Loop() {
				out, err := SolveV2(&input)
				if err != nil || !out.Result.Feasible {
					b.Fatal(err)
				}
				b.ReportMetric(float64(out.Certificate.ExploredWorkItems), "candidatos")
			}
		})
	}
}
