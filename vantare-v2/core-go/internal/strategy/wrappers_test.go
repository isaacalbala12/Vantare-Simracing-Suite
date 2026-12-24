package strategy

import (
	"context"
	"strconv"
	"strings"
)

// Atajos que solo usan las pruebas.

// deepCopy es normalize: un valor ya canónico sale igual.
func deepCopy(v any) any { return normalize(v) }

// String es el formato Debug de Rust.
func (f Fallback) String() string {
	if f.Kind != FallbackRefused {
		return string(f.Kind)
	}
	var name strings.Builder
	for _, word := range strings.Split(string(f.Refusal.Reason), "_") {
		name.WriteString(strings.ToUpper(word[:1]) + word[1:])
	}
	reason := name.String()
	switch f.Refusal.Reason {
	case GreedyMaxStops:
		reason = "MaxStops"
	case GreedyMinStops:
		reason = "MinStops"
	case GreedyFixedAmountUnreachable:
		reason += " { stop: " + strconv.Itoa(f.Refusal.Stop) + " }"
	}
	return "Refused(" + reason + ")"
}

func Calculate(ctx context.Context, prepared *PreparedCalculation, source SourceStatus) (SolverOutcome, error) {
	c, err := CalculateDetailed(ctx, prepared, source)
	return c.Outcome, err
}

// RecalculateEditedPlan recalcula con los tramos editados como paradas fijas.
func RecalculateEditedPlan(ctx context.Context, input *Input, edited *EditedPlan) (SolverOutcome, error) {
	r, err := RecalculateEditedPlanFixed(ctx, input, edited, nil)
	return r.Outcome, err
}

func RecalculateEditedPlanDetailed(ctx context.Context, input *Input, edited *EditedPlan) (SolverOutcome, Fallback, error) {
	r, err := RecalculateEditedPlanFixed(ctx, input, edited, nil)
	return r.Outcome, r.Fallback, err
}

// SolveGreedyFallback da un plan viable sin prueba (`not_proven`).
func SolveGreedyFallback(input *Input) (SolverOutcome, *GreedyRefusal) {
	return SolveGreedyFallbackFixed(input, nil)
}

// ResourceRequirementsV2 es el consumo y la carga mínima de un plan.
func ResourceRequirementsV2(input *Input, decision *DecisionVector) (DecisionResourceRequirements, error) {
	m, err := newModel(input)
	if err != nil {
		return DecisionResourceRequirements{}, err
	}
	if err := validateShape(input, decision); err != nil {
		return DecisionResourceRequirements{}, err
	}
	return requirements(m, decision)
}

// SolveV2 lleva el certificado del modelo y el coste visible.
func SolveV2(input *Input) (SolverOutcome, error) {
	return SolveV2Fixed(context.Background(), input, nil)
}

// SolveV2Cancellable devuelve el mejor plan completo cuando vence el
// presupuesto; cancelar o una entrada no válida no publican nada.
func SolveV2Cancellable(ctx context.Context, input *Input) (SolverOutcome, error) {
	return SolveV2Fixed(ctx, input, nil)
}
