package strategy

import (
	"context"
	"errors"
	"math"
)

// Unión de candidatos por escenario, ordenada por arrepentimiento minimax.

type WeightedWeatherScenario struct {
	Scenario any `json:"scenario"`
	Weight   F64 `json:"weight"`
}

type WeatherScenarioSet struct {
	Scenarios        []WeightedWeatherScenario `json:"scenarios"`
	Thresholds       RainThresholds            `json:"thresholds" serde:"default"`
	BucketParameters []WeatherBucket           `json:"bucketParameters" serde:"default"`
}

func (s *WeatherScenarioSet) UnmarshalJSON(data []byte) error { return unmarshalStrict(data, s) }

type WeatherScenarioPlan struct {
	ScenarioID string                 `json:"scenarioId"`
	Weight     F64                    `json:"weight"`
	Timeline   List[WeatherCondition] `json:"timeline"`
	Result     SolverOutcome          `json:"result"`
}

type ScenarioEvaluation struct {
	ScenarioID string     `json:"scenarioId"`
	Feasible   bool       `json:"feasible"`
	Evaluation Evaluation `json:"evaluation"`
}

type RobustRecommendation struct {
	Method                      string                   `json:"method"`
	Decision                    DecisionVector           `json:"decision"`
	MaxRegretSeconds            F64                      `json:"maxRegretSeconds"`
	WeightedExpectedLossSeconds F64                      `json:"weightedExpectedLossSeconds"`
	ByScenario                  List[ScenarioEvaluation] `json:"byScenario"`
}

type WeatherThresholdSensitivity struct {
	Parameter          string `json:"parameter"`
	DeltaPercentPoints F64    `json:"deltaPercentPoints"`
	ChangedLaps        int    `json:"changedLaps"`
	ImpactSeconds      F64    `json:"impactSeconds"`
	Feasible           bool   `json:"feasible"`
}

type WeatherScenarioResult struct {
	Plans                List[WeatherScenarioPlan]         `json:"plans"`
	Robust               RobustRecommendation              `json:"robust"`
	ThresholdSensitivity List[WeatherThresholdSensitivity] `json:"thresholdSensitivity"`
}

func withWeather(input *Input, scenario any, thresholds RainThresholds, buckets []WeatherBucket) Input {
	changed := *input
	changed.Extra = map[string]any{}
	for k, v := range input.Extra {
		changed.Extra[k] = v
	}
	changed.Extra["weather"] = tree(WeatherPlan{scenario, thresholds, buckets})
	return changed
}

func SolveWeatherScenarios(input *Input, set *WeatherScenarioSet) (WeatherScenarioResult, error) {
	return SolveWeatherScenariosCancellable(context.Background(), input, set)
}

func SolveWeatherScenariosCancellable(ctx context.Context, input *Input, set *WeatherScenarioSet) (WeatherScenarioResult, error) {
	var none WeatherScenarioResult
	if err := require(len(set.Scenarios) > 0 && len(set.Scenarios) <= 16, "weather scenarios 1..16"); err != nil {
		return none, err
	}
	thresholds, err := set.Thresholds.normalized()
	if err != nil {
		return none, err
	}
	total := 0.0
	for _, s := range set.Scenarios {
		total += float64(s.Weight)
	}
	if err := require(finite(total) && total > 0, "weather scenario weight total"); err != nil {
		return none, err
	}
	seen := map[string]bool{}
	var out WeatherScenarioResult
	var inputs []Input
	union := map[string]DecisionVector{}
	add := func(d *DecisionVector) { union[decisionKey(d)] = *d }
	for _, weighted := range set.Scenarios {
		weight := float64(weighted.Weight)
		if err := require(finite(weight) && weight > 0, "weather scenario weight"); err != nil {
			return none, err
		}
		id, ok := get(weighted.Scenario, "scenarioId").(string)
		if !ok {
			return none, errors.New("invalid_input: scenarioId")
		}
		if err := require(!seen[id], "duplicate scenarioId"); err != nil {
			return none, err
		}
		seen[id] = true
		adjusted := withWeather(input, weighted.Scenario, thresholds, set.BucketParameters)
		result, err := solveExtended(ctx, &adjusted, nil, true, int64(min(adjusted.Budget.P95Millis, math.MaxInt64)))
		if err != nil {
			return none, err
		}
		if err := require(result.Certificate.Status != NotProven, "weather scenario optimum not proven"); err != nil {
			return none, err
		}
		if err := require(result.Result.Feasible, "no feasible weather scenario plan"); err != nil {
			return none, err
		}
		for i := range result.Result.Candidates {
			add(&result.Result.Candidates[i])
		}
		if best := result.Result.Best; best != nil {
			add(best)
		}
		out.Plans = append(out.Plans, WeatherScenarioPlan{id, F64(weight / total), timeline(weighted.Scenario, adjusted.RaceLaps, thresholds), result})
		inputs = append(inputs, adjusted)
	}
	var best *RobustRecommendation
	bestKey := ""
	for _, key := range sortedKeys(union) {
		if cancelled(ctx.Done()) {
			return none, errCancelled
		}
		decision := union[key]
		maxRegret, loss, feasible := 0.0, 0.0, true
		var byScenario []ScenarioEvaluation
		for i := range inputs {
			replayed, err := ReplayDecisionV2(&inputs[i], &decision)
			if err != nil {
				return none, err
			}
			byScenario = append(byScenario, ScenarioEvaluation{out.Plans[i].ScenarioID, replayed.Feasible, replayed.Evaluation})
			if !replayed.Feasible {
				feasible = false
				break
			}
			regret := max(float64(replayed.Evaluation.TotalSeconds-out.Plans[i].Result.Result.Expected.TotalSeconds), 0)
			maxRegret = max(maxRegret, regret)
			loss += float64(float64(out.Plans[i].Weight) * regret)
		}
		if !feasible {
			continue
		}
		better := best == nil
		if !better {
			top, expected := float64(best.MaxRegretSeconds), float64(best.WeightedExpectedLossSeconds)
			better = maxRegret < top-1e-9 || (math.Abs(maxRegret-top) <= 1e-9 &&
				(loss < expected-1e-9 || (math.Abs(loss-expected) <= 1e-9 && key < bestKey)))
		}
		if better {
			best, bestKey = &RobustRecommendation{"minimax_regret", decision, F64(maxRegret), F64(loss), byScenario}, key
		}
	}
	if best == nil {
		return none, errors.New("infeasible: no candidate feasible in every scenario")
	}
	out.Robust = *best
	out.ThresholdSensitivity, err = sensitivity(input, set, thresholds, &best.Decision, out.Plans)
	return out, err
}

func sensitivity(input *Input, set *WeatherScenarioSet, thresholds RainThresholds, decision *DecisionVector, plans []WeatherScenarioPlan) ([]WeatherThresholdSensitivity, error) {
	baseline := 0.0
	for i, s := range set.Scenarios {
		adjusted := withWeather(input, s.Scenario, thresholds, set.BucketParameters)
		r, err := ReplayDecisionV2(&adjusted, decision)
		if err != nil {
			return nil, err
		}
		baseline += float64(float64(plans[i].Weight) * float64(r.Evaluation.TotalSeconds))
	}
	var out []WeatherThresholdSensitivity
	for _, delta := range []float64{-5, 5} {
		moved := RainThresholds{thresholds.HumidPercent, thresholds.WetPercent + F64(delta)}
		if moved.WetPercent <= moved.HumidPercent {
			continue
		}
		changed, cost, feasible := 0, 0.0, true
		for i, s := range set.Scenarios {
			after := timeline(s.Scenario, input.RaceLaps, moved)
			for lap, c := range plans[i].Timeline {
				if lap < len(after) && c.Bucket != after[lap].Bucket {
					changed++
				}
			}
			adjusted := withWeather(input, s.Scenario, moved, set.BucketParameters)
			if r, err := ReplayDecisionV2(&adjusted, decision); err == nil && r.Feasible {
				cost += float64(float64(plans[i].Weight) * float64(r.Evaluation.TotalSeconds))
			} else {
				feasible = false
			}
		}
		impact := 0.0
		if feasible {
			impact = cost - baseline
		}
		out = append(out, WeatherThresholdSensitivity{"wetRainChancePercent", F64(delta), changed, F64(impact), feasible})
	}
	return out, nil
}
