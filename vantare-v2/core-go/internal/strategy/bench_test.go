package strategy

import (
	"context"
	"testing"
)

// El cálculo más pesado del Hub: Fuji 6 h con todas sus dimensiones hasta llenar
// la frontera. Con presupuesto de candidatos, no de reloj.
func BenchmarkFujiExtended(b *testing.B) {
	input := fujiInput(b)
	input.Budget = Budget{P95Millis: 60_000, MaxCandidates: 250_000, MaxIterations: 1_000_000}
	b.ReportAllocs()
	for b.Loop() {
		outcome, err := SolveV2(&input)
		if err != nil || !outcome.Result.Feasible {
			b.Fatal(err)
		}
		b.ReportMetric(float64(outcome.Certificate.ExploredWorkItems), "candidatos")
	}
}

// El cálculo manual del Hub: la escalar agota 250.000 candidatos.
func BenchmarkFujiScalar(b *testing.B) {
	input := fuji(b, 236, true, 250_000)
	prepared, err := PrepareManual(input)
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		if _, err := Calculate(context.Background(), &prepared, SourceOpen); err != nil {
			b.Fatal(err)
		}
	}
}
