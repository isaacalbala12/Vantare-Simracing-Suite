package strategy

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
)

// PreparedCalculation es una entrada manual ya validada.
type PreparedCalculation struct{ input Input }

func (p *PreparedCalculation) Input() *Input { return &p.input }

type SourceStatus string

const (
	SourceOpen   SourceStatus = "Open"
	SourceClosed SourceStatus = "Closed"
)

type AnalysisRevisionRef struct {
	SessionID  string `json:"sessionId"`
	BaseDigest string `json:"baseDigest"`
	RevisionID string `json:"revisionId"`
	SnapshotID string `json:"snapshotId"`
}

func (r *AnalysisRevisionRef) UnmarshalJSON(data []byte) error { return unmarshalStrict(data, r) }

// ValidateAnalysisRevisions exige el conjunto exacto de instantáneas elegidas.
func ValidateAnalysisRevisions(sessions []string, revisions []AnalysisRevisionRef) error {
	invalid := errors.New("invalid_source_revisions")
	if len(sessions) == 0 || len(revisions) != len(sessions) {
		return invalid
	}
	remaining := map[string]bool{}
	for _, s := range sessions {
		if strings.TrimSpace(s) == "" || len(s) > 256 || remaining[s] {
			return invalid
		}
		remaining[s] = true
	}
	for _, r := range revisions {
		if !remaining[r.SessionID] || !isDigest(r.BaseDigest) || !isDigest(r.RevisionID) || !isDigest(r.SnapshotID) {
			return invalid
		}
		delete(remaining, r.SessionID)
	}
	if len(remaining) > 0 {
		return invalid
	}
	return nil
}

func PrepareManual(input Input) (PreparedCalculation, error) {
	if err := input.Validate(); err != nil {
		return PreparedCalculation{}, err
	}
	return PreparedCalculation{input}, nil
}

// CalculationRoute es diagnóstico; no forma parte de ningún contrato.
type CalculationRoute string

const (
	RouteScalar CalculationRoute = "Scalar"
	RouteGreedy CalculationRoute = "Greedy"
)

type FallbackKind string

const (
	FallbackNotApplicable FallbackKind = "NotApplicable"
	FallbackApplied       FallbackKind = "Applied"
	FallbackRefused       FallbackKind = "Refused"
)

// Fallback es qué pasó con el plan de respaldo; Refusal solo si se negó.
type Fallback struct {
	Kind    FallbackKind
	Refusal GreedyRefusal
}

var (
	notApplicable = Fallback{Kind: FallbackNotApplicable}
	applied       = Fallback{Kind: FallbackApplied}
)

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

type Calculation struct {
	Outcome  SolverOutcome
	Route    CalculationRoute
	Fallback Fallback
}

func Calculate(ctx context.Context, prepared *PreparedCalculation, source SourceStatus) (SolverOutcome, error) {
	c, err := CalculateDetailed(ctx, prepared, source)
	return c.Outcome, err
}

func CalculateWithRoute(ctx context.Context, prepared *PreparedCalculation, source SourceStatus) (SolverOutcome, CalculationRoute, error) {
	c, err := CalculateDetailed(ctx, prepared, source)
	return c.Outcome, c.Route, err
}

func CalculateDetailed(ctx context.Context, prepared *PreparedCalculation, source SourceStatus) (Calculation, error) {
	if source != SourceOpen {
		return Calculation{}, errors.New("source_not_open")
	}
	outcome, fallback, err := solveWithFallback(ctx, &prepared.input, nil, hooks{})
	if err != nil {
		return Calculation{}, err
	}
	route := RouteScalar
	if fallback.Kind == FallbackApplied {
		route = RouteGreedy
	}
	return Calculation{outcome, route, fallback}, nil
}

// hooks deja a las pruebas cancelar justo antes y después del respaldo.
type hooks struct{ before, after func() }

// solveWithFallback: solo una búsqueda sin presupuesto y sin ningún plan recibe
// el respaldo; un plan o un «sin solución» probado se devuelven tal cual.
func solveWithFallback(ctx context.Context, input *Input, fixed []FixedStop, hook hooks) (SolverOutcome, Fallback, error) {
	outcome, err := SolveV2Fixed(ctx, input, fixed)
	if err != nil {
		return outcome, notApplicable, err
	}
	if outcome.Certificate.Status != NotProven || outcome.Result.Feasible {
		return outcome, notApplicable, nil
	}
	if RunsExtendedSearch(input) {
		// La búsqueda extendida ya corrió; el respaldo solo sabe el modelo escalar.
		return outcome, Fallback{FallbackRefused, GreedyRefusal{Reason: GreedyNotScalar}}, nil
	}
	if hook.before != nil {
		hook.before()
	}
	if cancelled(ctx.Done()) {
		return SolverOutcome{}, notApplicable, errCancelled
	}
	plan, refusal := SolveGreedyFallbackFixed(input, fixed)
	if hook.after != nil {
		hook.after()
	}
	// Distinto de Rust en Calculate: si además el respaldo se niega, allí sale el
	// resultado sin plan; aquí se cancela igual que en el recálculo.
	if cancelled(ctx.Done()) {
		return SolverOutcome{}, notApplicable, errCancelled
	}
	if refusal == nil {
		return plan, applied, nil
	}
	cause := "greedy_plan_unavailable: " + refusal.Code()
	if reason := outcome.Certificate.Reason; reason != nil {
		cause = *reason + "; " + cause
	}
	outcome.Certificate.Reason = &cause
	return outcome, Fallback{FallbackRefused, *refusal}, nil
}

const maxPitStops = 16

type EditedPlan struct {
	// Vueltas de cada tramo; suman raceLaps.
	Stints List[uint32] `json:"stints"`
	// Vuelta completada justo antes de cada parada.
	PitStopLaps List[uint32] `json:"pitStopLaps"`
}

func (p *EditedPlan) UnmarshalJSON(data []byte) error { return unmarshalStrict(data, p) }

type FixedRecalculation struct {
	Outcome  SolverOutcome
	Fallback Fallback
	// Primera parada fijada con la que deja de haber plan; nil si hay plan, la
	// causa es otra o no se puede saber.
	UnreachableStop *int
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

// RecalculateEditedPlanFixed: el plan lleva exactamente lo fijado o no hay plan.
func RecalculateEditedPlanFixed(ctx context.Context, input *Input, edited *EditedPlan, fixed []FixedStop) (FixedRecalculation, error) {
	var none FixedRecalculation
	constrained, err := constrain(input, edited, fixed)
	if err != nil {
		return none, err
	}
	outcome, fallback, err := solveWithFallback(ctx, &constrained, fixed, hooks{})
	if err != nil {
		return none, err
	}
	if outcome.Result.Feasible {
		same := slices.Equal(outcome.Result.Stints, edited.Stints) && len(outcome.Result.PitStops) == len(edited.PitStopLaps)
		for i := 0; same && i < len(edited.PitStopLaps); i++ {
			same = outcome.Result.PitStops[i].Lap == edited.PitStopLaps[i]
		}
		if !same {
			return none, errors.New("solver_did_not_preserve_edited_schedule")
		}
		for i := range min(len(fixed), len(outcome.Result.PitStops)) {
			if !fixed[i].keptBy(outcome.Result.PitStops[i]) {
				return none, errors.New("solver_did_not_preserve_fixed_stops")
			}
		}
	}
	return FixedRecalculation{outcome, fallback, unreachableStop(&constrained, fixed, &outcome, fallback)}, nil
}

// constrain añade el calendario editado como restricción. Recálculo y límites
// parten de aquí: rechazan lo mismo y con el mismo texto.
func constrain(input *Input, edited *EditedPlan, fixed []FixedStop) (Input, error) {
	var out Input
	if err := input.Validate(); err != nil {
		return out, err
	}
	if err := validateEditedPlan(input.RaceLaps, edited); err != nil {
		return out, err
	}
	stops := len(edited.PitStopLaps)
	for i := stops; i < len(fixed); i++ {
		if !fixed[i].IsAutomatic() {
			return out, errors.New("fixed_stop_outside_edited_schedule")
		}
	}
	rules := input.EventRules
	if (rules.MinPitStops != nil && stops < *rules.MinPitStops) || (rules.MaxPitStops != nil && stops > *rules.MaxPitStops) {
		return out, errors.New("edited_stop_count_conflicts_with_event_rules")
	}
	out = *input
	out.EventRules.MinPitStops, out.EventRules.MaxPitStops = &stops, &stops
	windows := slices.Clone(rules.RequiredWindows)
	for _, lap := range edited.PitStopLaps {
		if !slices.Contains(windows, Window{lap, lap}) {
			windows = append(windows, Window{lap, lap})
		}
	}
	out.EventRules.RequiredWindows = windows
	if len(windows) > maxPitStops {
		return out, errors.New("too_many_required_pit_windows")
	}
	return out, nil
}

// FixedStopBounds son los límites de cada parada del calendario editado; nil
// sin error cuando decide la búsqueda extendida.
func FixedStopBounds(input *Input, edited *EditedPlan, fixed []FixedStop) ([]StopBounds, error) {
	constrained, err := constrain(input, edited, fixed)
	if err != nil {
		return nil, err
	}
	if RunsExtendedSearch(&constrained) {
		return nil, nil
	}
	return stopBounds(&constrained, edited.Stints, fixed)
}

// FixedStopTyres son las ruedas de cada parada del calendario editado.
func FixedStopTyres(input *Input, edited *EditedPlan, fixed []FixedStop) ([]TyreBounds, error) {
	constrained, err := constrain(input, edited, fixed)
	if err != nil {
		return nil, err
	}
	invalid, err := CheckFixedStops(&constrained, fixed)
	if err != nil {
		return nil, err
	}
	if invalid != nil {
		return nil, invalid
	}
	return stopTyres(&constrained, edited.Stints, fixed)
}

// unreachableStop: si la búsqueda terminó sin plan por su cuenta, se pregunta
// al respaldo, que con el calendario fijo es exacto.
func unreachableStop(constrained *Input, fixed []FixedStop, outcome *SolverOutcome, fallback Fallback) *int {
	if outcome.Result.Feasible || !slices.ContainsFunc(fixed, func(f FixedStop) bool { return !f.IsAutomatic() }) {
		return nil
	}
	refusal := fallback.Refusal
	if fallback.Kind != FallbackRefused {
		_, r := SolveGreedyFallbackFixed(constrained, fixed)
		if r == nil {
			return nil
		}
		refusal = *r
	}
	if refusal.Reason != GreedyFixedAmountUnreachable {
		return nil
	}
	return &refusal.Stop
}

func validateEditedPlan(raceLaps uint32, edited *EditedPlan) error {
	invalid := errors.New("invalid_edited_stint_schedule")
	n := len(edited.Stints)
	if n == 0 || n > maxPitStops+1 || len(edited.PitStopLaps)+1 != n {
		return invalid
	}
	var completed uint64
	for i, laps := range edited.Stints {
		if laps == 0 {
			return invalid
		}
		completed += uint64(laps)
		if completed > 1<<32-1 || (i < len(edited.PitStopLaps) && completed != uint64(edited.PitStopLaps[i])) {
			return invalid
		}
	}
	if completed != uint64(raceLaps) || (n > 1 && edited.PitStopLaps[n-2] == raceLaps) {
		return invalid
	}
	return nil
}
