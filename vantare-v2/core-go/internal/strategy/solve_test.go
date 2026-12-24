package strategy

// Presupuestos, plazos, cancelación y respaldo.

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
	"time"
)

func manual(t testing.TB, laps uint32, energy bool) Input {
	input := fuji(t, laps, energy, 250_000)
	input.Budget.P95Millis = 2_000
	return input
}

func TestFujiSearchWithinHubBudget(t *testing.T) {
	input := fujiInput(t)
	input.Budget.P95Millis, input.Budget.MaxCandidates = 2_000, 250_000
	witnessDecision := decisionOfValue(t, readJSON(t, "fuji-1458-witness-decision.json"))
	reference, err := ReplayDecisionV2(&input, &witnessDecision)
	if err != nil || !reference.Feasible {
		t.Fatal(err)
	}
	outcome, err := SolveV2(&input)
	if err != nil || outcome.Result.Best == nil {
		t.Fatal("sin plan", err)
	}
	replayed, err := ReplayDecisionV2(&input, outcome.Result.Best)
	if err != nil || !replayed.Feasible {
		t.Fatal(err)
	}
	laps := uint32(0)
	for _, s := range outcome.Result.Best.Stints {
		laps += s.Laps
	}
	if laps < 236 || replayed.Evaluation.TotalSeconds > reference.Evaluation.TotalSeconds+5 ||
		outcome.Certificate.Status != NotProven || outcome.Certificate.Proof.LowerBoundSeconds != nil {
		t.Fatal(laps, replayed.Evaluation.TotalSeconds, outcome.Certificate.Status)
	}
}

func TestTimedRacesFromOneToTwentyFourHours(t *testing.T) {
	for hours := 1; hours <= 24; hours++ {
		input := fujiInput(t)
		input.RaceLaps = uint32(hours * 40)
		input.Extra["raceDurationSeconds"] = int64(hours * 3600)
		input.Budget.P95Millis, input.Budget.MaxCandidates = 2_000, 1
		outcome, err := SolveV2(&input)
		if err != nil || outcome.Result.Best == nil {
			t.Fatal(hours, err, outcome.Certificate.Reason)
		}
		r, err := ReplayDecisionV2(&input, outcome.Result.Best)
		if err != nil || !r.Feasible || !r.Reserve.Satisfied || float64(r.FinalLapStartSeconds) >= float64(hours*3600) ||
			float64(r.Evaluation.TotalSeconds) < float64(hours*3600) || outcome.Certificate.Status != NotProven {
			t.Fatal(hours, err, r.Reasons)
		}
	}
}

func TestRetainedHistoryLimit(t *testing.T) {
	for _, laps := range []uint32{0, 240, 960} {
		input := fujiInput(t)
		if laps > 0 {
			delete(input.Extra, "raceDurationSeconds")
			input.RaceLaps = laps
		}
		input.Budget = Budget{P95Millis: 20_000, MaxCandidates: 100_000_000, MaxIterations: 1_000_000_000}
		outcome, err := SolveV2(&input)
		if err != nil {
			t.Fatal(err)
		}
		c := outcome.Certificate
		if c.Status != NotProven || c.Reason == nil || *c.Reason != "frontier_memory_budget_exhausted" || c.Proof.SearchCompleted {
			t.Fatal(laps, c.Status, c.Reason)
		}
		if laps == 0 && !outcome.Result.Feasible {
			t.Fatal("sin plan")
		}
		if best := outcome.Result.Best; best != nil {
			if r, err := ReplayDecisionV2(&input, best); err != nil || !r.Feasible {
				t.Fatal(err)
			}
		}
	}
}

func TestHugeLapCeilingStillSeeds(t *testing.T) {
	input := fujiInput(t)
	input.RaceLaps = 100_000
	input.Budget.P95Millis, input.Budget.MaxCandidates = 2_000, 1
	outcome, err := SolveV2(&input)
	if err != nil || outcome.Result.Best == nil {
		t.Fatal(err)
	}
	if r, err := ReplayDecisionV2(&input, outcome.Result.Best); err != nil || !r.Feasible {
		t.Fatal(err)
	}
}

// Enumeración independiente de toda partición y carga en un modelo diminuto.
func TestTimedOptimaMatchExhaustive(t *testing.T) {
	for _, duration := range []float64{5_399.999, 5_400, 5_400.001, 9_000, 9_003, 9_003.001} {
		input := fujiInput(t)
		input.RaceLaps = 6
		input.BaseLapSeconds = ManualScalar(1_800)
		input.FuelCapacityLiters, input.FuelPerLapLiters = ManualScalar(3), ManualScalar(1)
		input.VECapacityPercent, input.VEPerLapPercent = ManualScalar(0), ManualScalar(0)
		input.TyreLifeLaps = ManualScalar(6)
		input.FuelReserve, input.VirtualEnergyReserve = nil, nil
		input.PitCost.TransitSeconds = ManualScalar(1)
		input.PitCost.RefuelRateLPerS = ManualScalar(1)
		input.PitCost.TyreSeconds = ManualScalar(0)
		delete(input.Extra, "driverProfiles")
		delete(input.Extra, "driverSequence")
		input.Extra["initialFuelLiters"] = tree(ManualScalar(3))
		input.Extra["initialVEPercent"] = tree(ManualScalar(0))
		input.Extra["raceDurationSeconds"] = F64(duration)
		input.Budget.P95Millis = 20_000
		bestLaps, bestSeconds := uint32(0), 0.0
		var d DecisionVector
		var walk func(lap uint32)
		walk = func(lap uint32) {
			for laps := uint32(1); laps <= input.RaceLaps-lap; laps++ {
				d.Stints = append(d.Stints, StintDecision{Index: len(d.Stints), Laps: laps})
				end := lap + laps
				if r, err := ReplayDecisionV2(&input, &d); err == nil && r.Feasible {
					s := float64(r.Evaluation.TotalSeconds)
					if end > bestLaps || (end == bestLaps && s < bestSeconds) {
						bestLaps, bestSeconds = end, s
					}
				}
				if end < input.RaceLaps {
					for fuel := range 4 {
						d.PitStops = append(d.PitStops, PitDecision{Lap: end, FuelLiters: F64(fuel), ChangeTyres: true})
						walk(end)
						d.PitStops = d.PitStops[:len(d.PitStops)-1]
					}
				}
				d.Stints = d.Stints[:len(d.Stints)-1]
			}
		}
		walk(0)
		actual, err := SolveV2(&input)
		if err != nil || actual.Certificate.Status != Proven {
			t.Fatal(duration, err, actual.Certificate.Status)
		}
		laps := uint32(0)
		for _, n := range actual.Result.Stints {
			laps += n
		}
		if laps != bestLaps || !close9(float64(actual.Result.Expected.TotalSeconds), bestSeconds) {
			t.Fatal(duration, laps, bestLaps)
		}
	}
}

func baseExtended(t *testing.T) Input {
	input := inputOf(t, get(cases(t, "solver-resources.json")[0], "input"))
	delete(input.Extra, "fuelWeight")
	input.Extra["baseLapClimateBucket"] = "dry"
	return input
}

func reasonOf(o SolverOutcome) string {
	if o.Certificate.Reason == nil {
		return ""
	}
	return *o.Certificate.Reason
}

func TestProofDistinguishesExhaustionAndInfeasibility(t *testing.T) {
	input := baseExtended(t)
	complete, err := SolveV2(&input)
	if err != nil || complete.Certificate.Status != Proven || !complete.Certificate.Proof.SearchCompleted ||
		*complete.Certificate.Proof.LowerBoundSeconds != *complete.CostSeconds || *complete.Certificate.Proof.AbsoluteGapSeconds != 0 {
		t.Fatal(err, complete.Certificate)
	}
	input.Budget.MaxCandidates = 1
	partial, _ := SolveV2(&input)
	if partial.Certificate.Status != NotProven || reasonOf(partial) != "candidate_budget_exhausted" ||
		partial.Certificate.Proof.SearchCompleted || partial.Certificate.Proof.LowerBoundSeconds != nil {
		t.Fatal(partial.Certificate)
	}
	// Sin permiso de parciales, agotar el presupuesto es un error.
	if _, err := solveInternal(context.Background(), &input, nil, false, -1); err == nil {
		t.Fatal("parcial aceptado")
	}
	input.Budget.MaxCandidates, input.Budget.MaxIterations = 10_000_000, 1
	partial, _ = SolveV2(&input)
	if partial.Certificate.Status != NotProven || reasonOf(partial) != "iteration_budget_exhausted" {
		t.Fatal(partial.Certificate)
	}
	input.Budget.MaxIterations = 100_000_000
	input.FuelCapacityLiters.Value, input.FuelPerLapLiters.Value = 0.5, 1
	none, _ := SolveV2(&input)
	if none.Certificate.Status != NoSolution || none.Result.Feasible || !none.Certificate.Proof.SearchCompleted || none.CostSeconds != nil {
		t.Fatal(none.Certificate)
	}
}

func TestAutomaticFuelWeightNeverClaimsOptimum(t *testing.T) {
	list := cases(t, "solver-optimality.json")
	input := inputOf(t, get(list[0], "input"))
	decision := decisionOfValue(t, get(list[1], "decision"))
	better, err := ReplayDecisionV2(&input, &decision)
	if err != nil || !better.Feasible || float64(better.Evaluation.TotalSeconds) >= f64Or(get(list[0], "result", "expected", "totalSeconds")) {
		t.Fatal(err)
	}
	r, _ := SolveV2(&input)
	p := r.Certificate.Proof
	if r.Certificate.Status != NotProven || reasonOf(r) != "automatic_initial_load_optimality_not_proven" ||
		!p.SearchCompleted || p.LowerBoundSeconds != nil || p.AbsoluteGapSeconds != nil {
		t.Fatal(r.Certificate)
	}
}

func TestServiceGridFollowsBudget(t *testing.T) {
	input := baseExtended(t)
	input.FuelCapacityLiters.Value = 100
	input.Discretization.FuelLiters = 0.1
	input.Budget.P95Millis = 10
	effective, requested := effectiveInput(&input)
	if requested.FuelLiters != 0.1 || effective.Discretization.FuelLiters != 12.8 || input.Discretization.FuelLiters != 0.1 {
		t.Fatal(effective.Discretization)
	}
	input.Discretization.VEPercent, input.Budget.P95Millis = 0, 1
	effective, requested = effectiveInput(&input)
	if requested.VEPercent != 1 || effective.Discretization.FuelLiters != 25.6 {
		t.Fatal(effective.Discretization)
	}
	for _, coarse := range []bool{false, true} {
		input := fujiInput(t)
		if coarse {
			input.Discretization = Discretization{0.1, 0.1}
			input.Budget.P95Millis = 10
		}
		grid, err := ManualServiceGrid(&input)
		if err != nil {
			t.Fatal(err)
		}
		changed, _ := effectiveInput(&input)
		m, err := newModel(&changed)
		if err != nil || float64(grid.FuelLiters) != amount(m.res[0].step) || float64(grid.VEPercent) != amount(m.res[1].step) {
			t.Fatal(grid, err)
		}
		if coarse && (grid.FuelLiters < 8.2 || grid.VEPercent < 10) {
			t.Fatal(grid)
		}
	}
}

func TestBudgetPartialIsDeterministic(t *testing.T) {
	input := inputOf(t, get(cases(t, "solver.json")[0], "input"))
	input.RaceLaps = 7
	input.FuelCapacityLiters.Value, input.FuelPerLapLiters.Value, input.Discretization.FuelLiters = 6, 2, 1
	input.VECapacityPercent.Value, input.VEPerLapPercent.Value = 0, 0
	input.Budget = Budget{P95Millis: 5_000, MaxCandidates: 500, MaxIterations: 100_000}
	first, err := solveWithoutDeadline(&input)
	if err != nil || first.Certificate.Status != NotProven || first.Certificate.ExploredWorkItems != 501 || !first.Result.Feasible {
		t.Fatal(err, first.Certificate)
	}
	for range 50 {
		next, _ := solveWithoutDeadline(&input)
		a, _ := json.Marshal(next.Result)
		b, _ := json.Marshal(first.Result)
		if string(a) != string(b) || next.Certificate.ExploredWorkItems != 501 {
			t.Fatal("no determinista")
		}
	}
}

// Cancelar gana a la validación y nunca publica un plan, en ningún camino.
func TestCancellationPublishesNothing(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	base := inputOf(t, get(cases(t, "solver.json")[0], "input"))
	invalid := base
	invalid.RaceLaps = 0
	extended := baseExtended(t)
	for _, input := range []Input{base, invalid, extended} {
		if _, err := SolveV2Cancellable(ctx, &input); err != errCancelled {
			t.Error(err)
		}
	}
	set := WeatherScenarioSet{}
	scenario := cases(t, "solver-scenarios.json")[0]
	if err := decodeStrict(get(scenario, "set"), &set); err != nil {
		t.Fatal(err)
	}
	input := inputOf(t, get(scenario, "input"))
	if _, err := SolveWeatherScenariosCancellable(ctx, &input, &set); err != errCancelled {
		t.Error(err)
	}
	// Antes y durante el respaldo.
	exhaustedInput := manual(t, 236, true)
	exhaustedInput.Budget.MaxCandidates = 1
	for _, before := range []bool{true, false} {
		ctx, cancel := context.WithCancel(context.Background())
		ran := false
		hook := hooks{after: func() { ran = true }}
		if before {
			hook.before = cancel
		} else {
			hook.after = func() { ran = true; cancel() }
		}
		_, _, err := solveWithFallback(ctx, &exhaustedInput, nil, hook)
		if err != errCancelled || ran == before {
			t.Error(before, ran, err)
		}
		cancel()
	}
}

// La cancelación a mitad de la búsqueda la corta, y el plazo devuelve lo que hay.
func TestCancellationAndDeadlineStopTheSearch(t *testing.T) {
	input := fujiInput(t)
	input.Budget = Budget{P95Millis: 60_000, MaxCandidates: 100_000_000, MaxIterations: 1_000_000_000}
	input.RaceLaps = 960
	delete(input.Extra, "raceDurationSeconds")
	ctx, cancel := context.WithTimeout(context.Background(), time.Millisecond)
	defer cancel()
	if _, err := SolveV2Cancellable(ctx, &input); err != errCancelled {
		t.Error(err)
	}
	// Más plazo y un equipo rápido llega antes al tope de estados que al plazo.
	input.Budget.P95Millis = 1
	started := time.Now()
	outcome, err := SolveV2(&input)
	if err != nil || outcome.Certificate.Status != NotProven || reasonOf(outcome) != "deadline_exceeded" || time.Since(started) > 2*time.Second {
		t.Error(err, reasonOf(outcome), time.Since(started))
	}
}

// verify recorre un plan de respaldo y comprueba cada regla sin código del cálculo.
func verify(t *testing.T, input *Input, r *ResultV2) {
	t.Helper()
	if !r.Feasible || len(r.PitStops)+1 != len(r.Stints) {
		t.Fatal("sin plan")
	}
	done := uint32(0)
	for i, n := range r.Stints {
		done += n
		if n == 0 || (input.TyreLifeLaps.Value > 0 && float64(n) > float64(input.TyreLifeLaps.Value)) {
			t.Fatal("tramo", i, n)
		}
		if i < len(r.PitStops) {
			s := r.PitStops[i]
			if s.Lap != done || s.Lap >= input.RaceLaps || !s.ChangeTyres || s.ServiceMode != input.PitCost.ServiceMode {
				t.Fatal("parada", i, s)
			}
		}
	}
	rules := input.EventRules
	if done != input.RaceLaps || (rules.MinPitStops != nil && len(r.PitStops) < *rules.MinPitStops) ||
		(rules.MaxPitStops != nil && len(r.PitStops) > *rules.MaxPitStops) {
		t.Fatal("vueltas o paradas", done, len(r.PitStops))
	}
	for _, w := range rules.RequiredWindows {
		if !slices.ContainsFunc(r.PitStops, func(s PitStop) bool { return s.Lap >= w.FromLap && s.Lap <= w.ToLap }) {
			t.Fatal("ventana", w)
		}
	}
	// El cálculo redondea cada consumo a 1e-6.
	eps := 1e-6 * float64(input.RaceLaps)
	for _, res := range []struct {
		capacity, perLap, start, rest F64
		reserve                       any
		load                          func(PitStop) F64
	}{
		{input.FuelCapacityLiters.Value, input.FuelPerLapLiters.Value, r.FuelStartLiters, r.FuelRemainingLiters, input.FuelReserve, func(s PitStop) F64 { return s.FuelLiters }},
		{input.VECapacityPercent.Value, input.VEPerLapPercent.Value, r.VEStartPercent, r.VERemainingPercent, input.VirtualEnergyReserve, func(s PitStop) F64 { return s.VEPercent }},
	} {
		reserve := 0.0
		switch str(get(res.reserve, "kind")) {
		case "laps":
			reserve = f64Or(get(res.reserve, "laps", "value")) * float64(res.perLap)
		case "amount":
			reserve = f64Or(get(res.reserve, "amount", "value"))
		}
		if res.capacity == 0 && res.perLap == 0 {
			continue
		}
		level := float64(res.start)
		for i, n := range r.Stints {
			if level > float64(res.capacity)+eps {
				t.Fatal("sobre capacidad", i)
			}
			level -= float64(n) * float64(res.perLap)
			if level < -eps {
				t.Fatal("sin recurso", i)
			}
			if i < len(r.PitStops) {
				level += float64(res.load(r.PitStops[i]))
			}
		}
		if level < reserve-eps || level-float64(res.rest) > eps || float64(res.rest)-level > eps {
			t.Fatal("reserva o resto", level, reserve, res.rest)
		}
	}
	e := r.Expected
	seconds := float64(input.Formation.Seconds.Value)
	for _, n := range r.Stints {
		seconds += float64(n)*float64(input.BaseLapSeconds.Value) + float64(input.DegradationPerLapSeconds.Value)*float64(n)*float64(n-1)/2
	}
	for _, s := range r.PitStops {
		f := float64(s.FuelLiters) / float64(input.PitCost.RefuelRateLPerS.Value)
		v := float64(s.VEPercent) / float64(input.PitCost.VERatePPerS.Value)
		tyre := float64(input.PitCost.TyreSeconds.Value)
		if input.PitCost.ServiceMode == "parallel" {
			seconds += max(f, v, tyre)
		} else {
			seconds += f + v + tyre
		}
		seconds += float64(input.PitCost.TransitSeconds.Value)
	}
	if !close9(seconds, float64(e.TotalSeconds)) {
		t.Fatal("tiempo", seconds, e.TotalSeconds)
	}
}

func planOf(t *testing.T, input Input) ResultV2 {
	t.Helper()
	outcome, refusal := SolveGreedyFallback(&input)
	if refusal != nil || outcome.Certificate.Status != NotProven {
		t.Fatal(refusal)
	}
	verify(t, &input, &outcome.Result)
	return outcome.Result
}

func TestGreedyLimits(t *testing.T) {
	plainRace := func(laps uint32) Input {
		input := manual(t, laps, false)
		input.TyreLifeLaps.Value = 0
		return input
	}
	tankInput := plainRace(100)
	tankInput.FuelCapacityLiters.Value = 30
	if r := planOf(t, tankInput); r.Stints[0] != 16 || slices.Max(r.Stints) > 16 {
		t.Error("depósito", r.Stints)
	}
	battery := manual(t, 100, true)
	battery.TyreLifeLaps.Value, battery.VEPerLapPercent.Value = 0, 5
	if r := planOf(t, battery); r.Stints[0] != 20 || slices.Max(r.Stints) > 20 {
		t.Error("batería", r.Stints)
	}
	tyres := manual(t, 100, true)
	tyres.TyreLifeLaps.Value = 10
	if r := planOf(t, tyres); r.Stints[0] != 10 || slices.Max(r.Stints) > 10 {
		t.Error("ruedas", r.Stints)
	}
	for _, mode := range []string{"parallel", "sequential"} {
		priced := manual(t, 120, true)
		priced.DegradationPerLapSeconds.Value, priced.Formation.Seconds.Value, priced.PitCost.ServiceMode = 0.07, 12.5, mode
		planOf(t, priced)
	}
	// Alcance sin límite: la suma de vueltas no desborda.
	free := plainRace(50)
	free.FuelCapacityLiters.Value, free.FuelPerLapLiters.Value = 0, 0
	free.VECapacityPercent.Value, free.VEPerLapPercent.Value = 0, 0
	free.EventRules.RequiredWindows = []Window{{10, 12}, {30, 32}}
	if r := planOf(t, free); len(r.PitStops) != 2 || r.PitStops[0].Lap != 12 || r.PitStops[1].Lap != 32 {
		t.Error("ventanas", r.PitStops)
	}
	// El límite exacto de la reserva.
	for _, laps := range []uint32{6, 7} {
		input := plainRace(laps)
		input.FuelCapacityLiters.Value, input.FuelPerLapLiters.Value = 16, 2
		input.FuelReserve = object(deepCopy(input.FuelReserve))
		object(get(input.FuelReserve, "laps"))["value"] = F64(2)
		if r := planOf(t, input); len(r.PitStops) != int(laps-6) {
			t.Error(laps, r.PitStops)
		}
	}
	for _, laps := range []uint32{240, 480, 960} {
		input := manual(t, laps, true)
		started := time.Now()
		planOf(t, input)
		if time.Since(started) > 100*time.Millisecond {
			t.Error("respaldo lento", time.Since(started))
		}
	}
}

func TestGeneratedGreedyPlansAreValid(t *testing.T) {
	r := &rng{0x2627}
	plans, refused := 0, 0
	for range 1_500 {
		input := generated(t, r, false)
		if r.below(2) == 0 {
			input.RaceLaps = uint32(1 + r.below(400))
		}
		if input.Validate() != nil {
			continue
		}
		outcome, refusal := SolveGreedyFallback(&input)
		if refusal != nil {
			refused++
			continue
		}
		plans++
		verify(t, &input, &outcome.Result)
	}
	if plans < 300 || refused < 100 {
		t.Fatal("corpus pobre", plans, refused)
	}
}

func TestFallbackReporting(t *testing.T) {
	exhaustedInput := func(laps uint32) Input {
		input := manual(t, laps, true)
		input.Budget.MaxCandidates = 1
		return input
	}
	maxStops := exhaustedInput(240)
	three := 3
	maxStops.EventRules.MaxPitStops = &three
	minStops := exhaustedInput(5)
	ten := 10
	minStops.EventRules.MinPitStops = &ten
	small := exhaustedInput(240)
	small.FuelCapacityLiters.Value = 20
	small.FuelReserve = object(deepCopy(small.FuelReserve))
	object(get(small.FuelReserve, "laps"))["value"] = F64(10.5)
	fine := manual(t, 240, true)
	fine.Discretization.FuelLiters = 0.1
	extra := manual(t, 240, true)
	for _, key := range []string{"initialFuelLiters", "initialVEPercent"} {
		extra.Extra[key] = fujiInput(t).Extra[key]
	}
	window := exhaustedInput(240)
	one := 1
	window.EventRules = Rules{MinPitStops: &one, MaxPitStops: &one, RequiredWindows: []Window{{100, 100}}}
	impossible := manual(t, 5, false)
	impossible.FuelCapacityLiters.Value = 1
	for _, c := range []struct {
		name     string
		input    Input
		fallback string
		route    CalculationRoute
	}{
		{"plan", manual(t, 20, false), "NotApplicable", RouteScalar},
		{"parcial", manual(t, 40, true), "NotApplicable", RouteScalar},
		{"sin solución", impossible, "NotApplicable", RouteScalar},
		{"aplicado", manual(t, 240, true), "Applied", RouteGreedy},
		{"máximo", maxStops, "Refused(MaxStops)", RouteScalar},
		{"mínimo", minStops, "Refused(MinStops)", RouteScalar},
		{"recurso", small, "Refused(ResourceTooSmall)", RouteScalar},
		{"ventana", window, "Refused(MaxStops)", RouteScalar},
		{"rejilla fina", fine, "Refused(NotScalar)", RouteScalar},
		{"dimensión extra", extra, "Refused(NotScalar)", RouteScalar},
	} {
		prepared, err := PrepareManual(c.input)
		if err != nil {
			t.Fatal(c.name, err)
		}
		got, err := CalculateDetailed(context.Background(), &prepared, SourceOpen)
		if err != nil || got.Fallback.String() != c.fallback || got.Route != c.route {
			t.Error(c.name, got.Fallback, got.Route, err)
		}
		if c.name == "máximo" && reasonOf(got.Outcome) != "candidate_budget_exhausted; greedy_plan_unavailable: max_pit_stops" {
			t.Error(reasonOf(got.Outcome))
		}
	}
	prepared, _ := PrepareManual(manual(t, 20, false))
	if _, err := Calculate(context.Background(), &prepared, SourceClosed); err == nil || err.Error() != "source_not_open" {
		t.Error(err)
	}
}

// El desgaste sigue la edad de las ruedas: cuenta vuelta a vuelta aparte.
func TestReplayWearFollowsTyreAge(t *testing.T) {
	r := &rng{0x2691}
	feasibleCount := 0
	for range 500 {
		laps := uint32(4 + r.below(20))
		wear, base, life := pick(r, 0.0, 0.05, 0.25, 0.8), pick(r, 60.0, 90.5), uint32(pick(r, 0, 0, 6, 9, 14))
		transit, tyreSeconds, formation := pick(r, 5.0, 20.0), pick(r, 0.0, 3.0, 10.0), pick(r, 0.0, 30.0)
		input := fuji(t, laps, false, 1)
		input.FuelReserve, input.VirtualEnergyReserve = nil, nil
		input.FuelCapacityLiters, input.FuelPerLapLiters = ManualScalar(float64(laps)*2), ManualScalar(1)
		input.BaseLapSeconds, input.DegradationPerLapSeconds = ManualScalar(base), ManualScalar(wear)
		input.TyreLifeLaps, input.Formation.Seconds = ManualScalar(float64(life)), ManualScalar(formation)
		input.PitCost.TransitSeconds, input.PitCost.TyreSeconds = ManualScalar(transit), ManualScalar(tyreSeconds)
		var d DecisionVector
		age, lap, expectedWear, expected, fits := uint32(0), uint32(0), 0.0, formation, true
		for left := laps; left > 0; {
			n := 1 + uint32(r.below(uint64(min(left, 8))))
			left -= n
			d.Stints = append(d.Stints, StintDecision{Index: len(d.Stints), Laps: n})
			for range n {
				age++
				expectedWear += wear * float64(age-1)
			}
			fits = fits && (life == 0 || age <= life)
			expected += float64(n) * base
			lap += n
			if left > 0 {
				change := r.below(2) == 0
				d.PitStops = append(d.PitStops, PitDecision{Lap: lap, ChangeTyres: change})
				expected += transit
				if change {
					expected += tyreSeconds
					age = 0
				}
			}
		}
		got, err := ReplayDecisionV2(&input, &d)
		if err != nil || got.Feasible != fits {
			t.Fatal(err, got.Reasons, fits)
		}
		if fits {
			feasibleCount++
			if !close9(float64(got.Evaluation.DegradationSeconds), expectedWear) || !close9(float64(got.Evaluation.TotalSeconds), expected+expectedWear) {
				t.Fatal(got.Evaluation.DegradationSeconds, expectedWear, got.Evaluation.TotalSeconds, expected+expectedWear)
			}
		}
	}
	if feasibleCount < 150 {
		t.Fatal("corpus pobre", feasibleCount)
	}
}
