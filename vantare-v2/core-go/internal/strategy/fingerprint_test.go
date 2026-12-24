package strategy

// Las 696 huellas de Rust: el SHA-256 del resultado completo de cada caso, con
// claves ordenadas y la duración a cero.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"testing"

	"vantare/core/internal/jsonx"
)

type fingerprintCase struct {
	id     string
	output map[string]any
}

func zeroDuration(v any) {
	switch t := v.(type) {
	case map[string]any:
		if _, ok := t["durationMillis"]; ok {
			t["durationMillis"] = int64(0)
		}
		for _, inner := range t {
			zeroDuration(inner)
		}
	case []any:
		for _, inner := range t {
			zeroDuration(inner)
		}
	}
}

func checkFingerprints(t *testing.T, section string, got []fingerprintCase) {
	t.Helper()
	stored := arr(readJSON(t, "unfixed/"+section+".json"))
	if len(stored) != len(got) {
		t.Fatalf("%s: %d casos, se esperaban %d", section, len(got), len(stored))
	}
	bad := 0
	for i, c := range got {
		zeroDuration(any(c.output))
		data, err := jsonx.Marshal(c.output)
		if err != nil {
			t.Fatal(err)
		}
		digest := sha256.Sum256(data)
		if c.id != str(get(stored[i], "id")) || hex.EncodeToString(digest[:]) != str(get(stored[i], "sha256")) {
			bad++
			if bad <= 5 {
				t.Errorf("%s (guardado %s: %s)\n%.1500s", c.id, str(get(stored[i], "id")), str(get(stored[i], "summary")), data)
			}
		}
	}
	if bad > 0 {
		t.Errorf("%s: %d de %d huellas distintas", section, bad, len(got))
	}
}

func failure(err error) any { return map[string]any{"error": err.Error()} }

func fallible[T any](v T, err error) any {
	if err != nil {
		return failure(err)
	}
	return tree(v)
}

func greedyValue(input *Input) any {
	outcome, refusal := SolveGreedyFallback(input)
	if refusal != nil {
		return map[string]any{"refusal": refusal.Code()}
	}
	return tree(outcome)
}

func recalculated(input *Input, edited *EditedPlan) any {
	outcome, fallback, err := RecalculateEditedPlanDetailed(context.Background(), input, edited)
	if err != nil {
		return failure(err)
	}
	return map[string]any{"outcome": tree(outcome), "fallback": fallback.String()}
}

func oracleCase(t *testing.T, file string, c any) (fingerprintCase, bool) {
	out := fingerprintCase{id: file + "/" + str(get(c, "name"))}
	raw := get(c, "input")
	millis, _ := asU64(get(raw, "budget", "p95Millis"))
	if get(raw, "raceDurationSeconds") != nil || millis < 10_000 {
		return out, false
	}
	input, err := InputFromValue(raw)
	if err != nil {
		out.output = map[string]any{"error": "entrada ilegible"}
		return out, true
	}
	if isObject(get(c, "decision")) {
		var decision DecisionVector
		if err := decodeStrict(get(c, "decision"), &decision); err != nil {
			t.Fatal(err)
		}
		replayed, replayErr := replayCase(t, &input, &decision, c)
		requirements, requirementsErr := ResourceRequirementsV2(&input, &decision)
		out.output = map[string]any{"replay": fallible(replayed, replayErr), "requirements": fallible(requirements, requirementsErr)}
		return out, true
	}
	solved, solveErr := SolveV2(&input)
	grid, gridErr := ManualServiceGrid(&input)
	out.output = map[string]any{"solve": fallible(solved, solveErr), "greedy": greedyValue(&input), "grid": fallible(grid, gridErr)}
	return out, true
}

func oracleFingerprints(t *testing.T, files ...string) []fingerprintCase {
	var out []fingerprintCase
	for _, file := range files {
		name := "solver-" + file + ".json"
		if file == "solver" {
			name = "solver.json"
		}
		for _, c := range cases(t, name) {
			if one, ok := oracleCase(t, file, c); ok {
				out = append(out, one)
			}
		}
	}
	return out
}

func TestFingerprintsScalarOracle(t *testing.T) {
	t.Parallel()
	checkFingerprints(t, "oracle-scalar", oracleFingerprints(t, "solver"))
}

func TestFingerprintsExtendedOracle(t *testing.T) {
	t.Parallel()
	got := oracleFingerprints(t, "resources", "tyres", "drivers", "weather", "projection", "extended", "optimality", "boundaries")
	for _, c := range cases(t, "solver-scenarios.json") {
		input := inputOf(t, get(c, "input"))
		var set WeatherScenarioSet
		if err := decodeStrict(get(c, "set"), &set); err != nil {
			t.Fatal(err)
		}
		result, err := SolveWeatherScenarios(&input, &set)
		got = append(got, fingerprintCase{"scenarios/" + str(get(c, "name")), object(fallible(result, err))})
	}
	checkFingerprints(t, "oracle-extended", got)
}

func fujiInput(t testing.TB) Input { return inputOf(t, readJSON(t, "fuji-1450-input.json")) }

// fuji es la entrada manual de Fuji: manda el límite de candidatos, no el reloj.
func fuji(t testing.TB, laps uint32, energy bool, candidates int) Input {
	input := fujiInput(t)
	input.Extra = map[string]any{}
	input.RaceLaps = laps
	input.Budget = Budget{P95Millis: 60_000, MaxCandidates: candidates, MaxIterations: 1_000_000}
	if !energy {
		input.VECapacityPercent.Value, input.VEPerLapPercent.Value = 0, 0
	}
	return input
}

// witness es el calendario de referencia de Fuji 6 h, con una parada movida.
func witness(index, delta int) *EditedPlan {
	edited := &EditedPlan{Stints: []uint32{43, 42, 42, 43, 42, 24}, PitStopLaps: []uint32{43, 85, 127, 170, 212}}
	if index >= 0 {
		edited.PitStopLaps[index] += uint32(delta)
		edited.Stints[index] += uint32(delta)
		edited.Stints[index+1] -= uint32(delta)
	}
	return edited
}

func TestFingerprintsManual(t *testing.T) {
	t.Parallel()
	var got []fingerprintCase
	add := func(id string, output any) { got = append(got, fingerprintCase{id, object(output)}) }
	for _, c := range []struct {
		laps       uint32
		energy     bool
		candidates int
	}{{60, false, 250_000}, {160, false, 250_000}, {236, false, 250_000}, {240, false, 250_000},
		{60, true, 250_000}, {160, true, 60_000}, {236, true, 250_000}, {240, true, 60_000}, {480, true, 20_000}} {
		prepared, err := PrepareManual(fuji(t, c.laps, c.energy, c.candidates))
		if err != nil {
			t.Fatal(err)
		}
		calculation, err := CalculateDetailed(context.Background(), &prepared, SourceOpen)
		var output any
		if err != nil {
			output = failure(err)
		} else {
			output = map[string]any{"outcome": tree(calculation.Outcome), "route": string(calculation.Route), "fallback": calculation.Fallback.String()}
		}
		add(fmt.Sprintf("calcular/fuji-%d-energia-%t-%d", c.laps, c.energy, c.candidates), output)
	}
	for _, c := range [][2]int{{-1, 0}, {0, -1}, {1, 1}, {3, -1}, {4, -1}} {
		for _, energy := range []bool{true, false} {
			index := "None"
			if c[0] >= 0 {
				index = fmt.Sprintf("Some(%d)", c[0])
			}
			input := fuji(t, 236, energy, 20_000)
			add(fmt.Sprintf("recalcular/fuji-236-energia-%t-%s-%d", energy, index, c[1]), recalculated(&input, witness(c[0], c[1])))
		}
	}
	for _, c := range []struct {
		energy     bool
		candidates int
	}{{true, 1}, {false, 250_000}} {
		input := fuji(t, 236, c.energy, c.candidates)
		add(fmt.Sprintf("recalcular/imposible-energia-%t", c.energy),
			recalculated(&input, &EditedPlan{Stints: []uint32{100, 136}, PitStopLaps: []uint32{100}}))
	}
	checkFingerprints(t, "manual", got)
}

// El generador congruente de Rust, con el mismo orden de consultas.
type rng struct{ state uint64 }

func (r *rng) below(bound uint64) uint64 {
	r.state = r.state*6_364_136_223_846_793_005 + 1_442_695_040_888_963_407
	return (r.state >> 33) % bound
}

func pick[T any](r *rng, options ...T) T { return options[r.below(uint64(len(options)))] }

func generatedReserve(r *rng) any {
	evidence := map[string]any{
		"provenance": map[string]any{"kind": "manual", "sourceId": "test:e5e"},
		"confidence": map[string]any{"level": "low", "basis": "corpus generado"},
	}
	with := func(kind string, value float64) any {
		return map[string]any{"kind": kind, kind: map[string]any{"value": F64(value), "evidence": evidence}, "selection": evidence}
	}
	switch r.below(5) {
	case 0:
		return nil
	case 1:
		return map[string]any{"kind": "none", "selection": evidence}
	case 2:
		return with("laps", pick(r, 0.5, 0.8, 1.0, 2.0))
	case 3:
		return with("amount", pick(r, 0.5, 1.0, 3.0))
	}
	return with("percent", pick(r, 1.0, 2.5, 5.0))
}

func generated(t testing.TB, r *rng, small bool) Input {
	input := fuji(t, 0, true, 0)
	span := uint64(38)
	if small {
		span = 10
	}
	laps := uint32(3 + r.below(span))
	input.RaceLaps = laps
	input.BaseLapSeconds = ManualScalar(pick(r, 60.0, 90.472412109375, 121.5))
	if small {
		input.FuelCapacityLiters = ManualScalar(pick(r, 10.0, 17.5, 20.0, 30.0))
		input.FuelPerLapLiters = ManualScalar(pick(r, 1.5, 1.8301201320829845, 2.5, 3.3, 4.0))
		input.Discretization.FuelLiters = F64(pick(r, 2.0, 2.5, 5.0))
	} else {
		input.FuelCapacityLiters = ManualScalar(pick(r, 6.0, 10.0, 17.5, 30.0, 40.0, 82.0))
		input.FuelPerLapLiters = ManualScalar(pick(r, 1.0, 1.5, 1.8301201320829845, 2.0, 2.5, 3.3))
		input.Discretization.FuelLiters = F64(pick(r, 0.0, 0.5, 1.0, 2.0, 5.0))
	}
	switch {
	case r.below(3) == 0:
		input.VECapacityPercent, input.VEPerLapPercent = ManualScalar(0), ManualScalar(0)
	case small:
		input.VECapacityPercent = ManualScalar(100)
		input.VEPerLapPercent = ManualScalar(pick(r, 10.0, 12.5, 17.0, 33.0))
		input.Discretization.VEPercent = F64(pick(r, 20.0, 25.0, 50.0))
	default:
		input.VECapacityPercent = ManualScalar(pick(r, 100.0, 100.0, 80.0))
		input.VEPerLapPercent = ManualScalar(pick(r, 2.315803641364688, 5.0, 10.0, 12.5, 33.0))
		input.Discretization.VEPercent = F64(pick(r, 0.0, 1.0, 2.0, 5.0, 10.0))
	}
	input.TyreLifeLaps = ManualScalar(pick(r, 0.0, 0.0, 5.0, 8.0, 12.0, 43.0))
	input.DegradationPerLapSeconds = ManualScalar(pick(r, 0.0, 0.0, 0.05, 0.25))
	input.PitCost.TransitSeconds = ManualScalar(pick(r, 5.0, 20.0, 25.0))
	input.PitCost.TyreSeconds = ManualScalar(pick(r, 0.0, 10.0, 30.0))
	input.PitCost.ServiceMode = pick(r, "parallel", "sequential")
	input.Formation.Seconds = ManualScalar(pick(r, 0.0, 95.0))
	input.FuelReserve = generatedReserve(r)
	input.VirtualEnergyReserve = generatedReserve(r)
	input.EventRules = Rules{}
	switch r.below(5) {
	case 0:
		n := int(r.below(4))
		input.EventRules.MinPitStops = &n
	case 1:
		n := int(r.below(5))
		input.EventRules.MaxPitStops = &n
	case 2:
		minimum := int(r.below(3))
		maximum := minimum + int(r.below(3))
		input.EventRules.MinPitStops, input.EventRules.MaxPitStops = &minimum, &maximum
	}
	for range r.below(3) {
		if laps < 3 {
			break
		}
		from := uint32(1 + r.below(uint64(laps-1)))
		to := min(from+uint32(r.below(4)), laps-1)
		input.EventRules.RequiredWindows = append(input.EventRules.RequiredWindows, Window{from, to})
	}
	if small {
		input.Budget.MaxCandidates = pick(r, 0, 1_000_000, 1_000_000, 2_000)
	} else {
		input.Budget.MaxCandidates = pick(r, 0, 300, 5_000, 60_000)
	}
	return input
}

func decisionOfResult(r *ResultV2) DecisionVector {
	if r.Best != nil {
		return DecisionVector{slices.Clone(r.Best.PitStops), slices.Clone(r.Best.Stints)}
	}
	var d DecisionVector
	for i, laps := range r.Stints {
		d.Stints = append(d.Stints, StintDecision{Index: i, Laps: laps})
	}
	for _, s := range r.PitStops {
		d.PitStops = append(d.PitStops, PitDecision{Lap: s.Lap, FuelLiters: s.FuelLiters, VEPercent: s.VEPercent, ChangeTyres: s.ChangeTyres})
	}
	return d
}

// everything es todo lo que el paquete dice de una entrada.
func everything(input *Input) map[string]any {
	solved, solveErr := SolveV2(input)
	grid, gridErr := ManualServiceGrid(input)
	output := map[string]any{"greedy": greedyValue(input), "grid": fallible(grid, gridErr), "solve": fallible(solved, solveErr)}
	var plan *ResultV2
	if solveErr == nil && solved.Result.Feasible {
		plan = &solved.Result
	} else if outcome, refusal := SolveGreedyFallback(input); refusal == nil {
		plan = &outcome.Result
	}
	if plan == nil {
		return output
	}
	decision := decisionOfResult(plan)
	replayed, err := ReplayDecisionV2(input, &decision)
	output["replay"] = fallible(replayed, err)
	requirements, err := ResourceRequirementsV2(input, &decision)
	output["requirements"] = fallible(requirements, err)
	replayed, err = ReplayDecisionV2WithResources(input, &decision, float64(plan.FuelStartLiters)/2, float64(plan.VEStartPercent)/2)
	output["shortStart"] = fallible(replayed, err)
	broken := DecisionVector{slices.Clone(decision.PitStops), decision.Stints}
	if len(broken.PitStops) > 0 {
		broken.PitStops[0].FuelLiters = 0
		replayed, err = ReplayDecisionV2(input, &broken)
		output["noFuelAtFirstStop"] = fallible(replayed, err)
	}
	if n := len(decision.PitStops); n > 0 {
		last := &decision.PitStops[n-1]
		last.VEPercent, last.ChangeTyres = 0, false
		replayed, err = ReplayDecisionV2(input, &decision)
		output["noEnergyNorTyresAtLastStop"] = fallible(replayed, err)
	}
	edited := EditedPlan{Stints: slices.Clone(plan.Stints)}
	for _, s := range plan.PitStops {
		edited.PitStopLaps = append(edited.PitStopLaps, s.Lap)
	}
	output["recalculate"] = recalculated(input, &edited)
	if len(edited.Stints) > 1 && edited.Stints[1] > 1 {
		edited.Stints[0]++
		edited.Stints[1]--
		edited.PitStopLaps[0]++
		output["recalculateMoved"] = recalculated(input, &edited)
	}
	return output
}

func TestFingerprintsGenerated(t *testing.T) {
	t.Parallel()
	r := &rng{0x2690_E5E0}
	var got []fingerprintCase
	for i := range 320 {
		input := generated(t, r, i%4 != 0)
		got = append(got, fingerprintCase{fmt.Sprintf("generado-%03d", i), everything(&input)})
	}
	checkFingerprints(t, "generated", got)
}

// Pasos finos: el presupuesto engorda la rejilla y decide la búsqueda extendida.
func TestFingerprintsCoarsened(t *testing.T) {
	t.Parallel()
	r := &rng{0x0E5E_2690}
	var got []fingerprintCase
	for i := range 24 {
		input := generated(t, r, false)
		input.RaceLaps = min(input.RaceLaps, 14)
		input.EventRules.RequiredWindows = nil
		input.FuelCapacityLiters = ManualScalar(pick(r, 82.0, 110.0))
		input.Discretization.FuelLiters = F64(pick(r, 0.25, 0.4))
		input.Budget.MaxCandidates = 20_000
		got = append(got, fingerprintCase{fmt.Sprintf("rejilla-engordada-%02d", i), everything(&input)})
	}
	checkFingerprints(t, "coarsened", got)
}
