package strategy

import (
	"math"
	"slices"
	"strings"
)

// Un único escenario adverso y coherente, con las mismas autoridades.

type SolverRisk struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type CandidateDetail struct {
	Decision          DecisionVector   `json:"decision"`
	Evaluation        Evaluation       `json:"evaluation"`
	WorstCase         Evaluation       `json:"worstCase"`
	Feasible          bool             `json:"feasible"`
	WorstCaseFeasible bool             `json:"worstCaseFeasible"`
	Risks             List[SolverRisk] `json:"risks,omitempty"`
}

type WorstCaseTolerance struct {
	AllowHardRisk            bool `json:"allowHardRisk"`
	MaxExpectedSlowdownRatio *F64 `json:"maxExpectedSlowdownRatio,omitempty"`
}

type SolverVariant struct {
	Kind              string             `json:"kind"`
	Tolerance         WorstCaseTolerance `json:"tolerance"`
	Decision          DecisionVector     `json:"decision"`
	Expected          Evaluation         `json:"expected"`
	WorstCase         Evaluation         `json:"worstCase"`
	WorstCaseFeasible bool               `json:"worstCaseFeasible"`
	Risks             List[SolverRisk]   `json:"risks,omitempty"`
}

func raise(value any, key string, upper float64) {
	if v, ok := asF64(get(value, key)); ok {
		object(value)[key] = F64(max(v, upper))
	}
}

func envelope(input *Input, resources bool) Input {
	changed := *input
	changed.Extra = object(normalize(objectOrEmpty(input.Extra)))
	if p := object(changed.Extra["projection"]); p != nil {
		if resources {
			for _, key := range []string{"fuelConsumption", "virtualEnergyConsumption"} {
				f := p[key]
				if str(get(f, "presence")) != "valid" {
					continue
				}
				mean, upper := f64Or(get(f, "meanPerLap")), f64Or(get(f, "rangeUpper"))
				if mean > 0 && upper > mean {
					object(f)["meanPerLap"] = F64(upper)
					buckets := object(get(f, "byClimateBucket"))
					for bucket, value := range buckets {
						if v, ok := asF64(value); ok {
							buckets[bucket] = F64(v * upper / mean)
						}
					}
				}
			}
			tyre := p["tyreDegradation"]
			if str(get(tyre, "presence")) == "valid" {
				if lower, ok := asF64(get(tyre, "lifeLapsRangeLower")); ok && lower > 0 {
					object(tyre)["lifeLapsEstimate"] = F64(math.Floor(lower))
				}
			}
		}
		if curve := p["combinedStintPaceCurve"]; str(get(curve, "presence")) == "valid" {
			for _, point := range arr(get(curve, "points")) {
				if upper, ok := asF64(get(point, "rangeUpper")); ok {
					raise(point, "deltaSeconds", upper)
				}
			}
		}
	}
	for _, key := range []string{"fuelWeight", "savingCost"} {
		parameter := changed.Extra[key]
		upper, ok := asF64(get(parameter, "confidence", "rangeUpper"))
		if !ok {
			continue
		}
		if key == "fuelWeight" {
			raise(parameter, "secondsPerLiter", upper)
		} else {
			for _, level := range arr(get(parameter, "levels")) {
				raise(level, "timeCostPerLap", upper)
			}
		}
	}
	for _, c := range arr(changed.Extra["compoundPace"]) {
		if upper, ok := asF64(get(c, "confidence", "rangeUpper")); ok {
			raise(c, "paceDeltaSeconds", upper)
		}
	}
	return changed
}

func riskActive(expected, worst *model) bool {
	return expected.res[0].perLap != worst.res[0].perLap || expected.res[1].perLap != worst.res[1].perLap ||
		totalCmp(float64(expected.input.TyreLifeLaps.Value), float64(worst.input.TyreLifeLaps.Value)) != 0
}

func candidateDetail(replayed *ReplayResult, cost, full *model) (CandidateDetail, error) {
	decision := replayed.Decision
	var out CandidateDetail
	worstCost, err := replayModel(cost, &decision, nil, true)
	if err != nil {
		return out, err
	}
	worst := replayed.Evaluation
	if worstCost.Feasible {
		worst = worstCost.Evaluation
	}
	fullFeasible := false
	if r, err := replayModel(full, &decision, nil, true); err == nil {
		fullFeasible = r.Feasible
	} else if !strings.Contains(err.Error(), "pit service exceeds capacity") {
		return out, err
	}
	risks, err := hardRisks(full, &decision)
	if err != nil {
		return out, err
	}
	feasible := fullFeasible && len(risks) == 0
	if !feasible && len(risks) == 0 {
		risks = append(risks, SolverRisk{"worst_case_constraint_violation", "el caso malo viola una restriccion dura"})
	}
	return CandidateDetail{Decision: decision, Evaluation: replayed.Evaluation, WorstCase: worst,
		Feasible: true, WorstCaseFeasible: feasible, Risks: risks}, nil
}

func hardRisks(m *model, decision *DecisionVector) ([]SolverRisk, error) {
	load := m.initialLoad()
	tank, err := unitsOf(F64(load[0]), F64(load[1]))
	if err != nil {
		return nil, err
	}
	l, err := m.ledger(decision)
	if err != nil {
		return nil, err
	}
	var risks []SolverRisk
	report := func(violated bool, code, message string) {
		if violated && !slices.ContainsFunc(risks, func(r SolverRisk) bool { return r.Code == code }) {
			risks = append(risks, SolverRisk{code, message})
		}
	}
	var age uint32
	var usage map[string]uint32
	for i, s := range decision.Stints {
		set := choice{fitment: s.TyreFitment}
		tank = tank.minus(l.used[i])
		report(tank[0] < 0, "worst_case_fuel_shortfall", "el consumo del caso malo agota el Fuel antes de terminar un stint")
		report(tank[1] < 0, "worst_case_virtual_energy_shortfall", "el consumo del caso malo agota la Virtual Energy antes de terminar un stint")
		report(m.wornOut(set.age(usage, age)+s.Laps), "worst_case_tyre_life_exceeded", "la vida de neumatico del caso malo no cubre un stint")
		usage = set.use(usage, s.Laps)
		if s.TyreFitment == nil {
			age += s.Laps
		}
		if i < len(decision.PitStops) {
			tank = tank.plus(l.service[i])
			if pit := &decision.PitStops[i]; pit.ChangeTyres && pit.TyreFitment == nil {
				age = 0
			}
		}
	}
	return risks, nil
}

func (m *model) initial() [2]*Scalar {
	return [2]*Scalar{m.dims.InitialFuelLiters, m.dims.InitialVEPercent}
}

func (m *model) capacity() pair { return pair{m.res[0].capacity, m.res[1].capacity} }

// initialLoad es la carga inicial configurada, o el depósito lleno.
func (m *model) initialLoad() load {
	var out load
	for i, s := range m.initial() {
		out[i] = amount(m.res[i].capacity)
		if s != nil {
			out[i] = float64(s.Value)
		}
	}
	return out
}

func solverVariants(candidates []CandidateDetail) []SolverVariant {
	var out []SolverVariant
	for _, kind := range []struct {
		name  string
		allow bool
		ratio float64 // 0: sin límite
	}{{"fast", true, 0}, {"balanced", false, 0.05}, {"conservative", false, 0.02}} {
		for _, c := range candidates {
			expected, worst := float64(c.Evaluation.TotalSeconds), float64(c.WorstCase.TotalSeconds)
			if !(kind.allow || c.WorstCaseFeasible) || !(kind.ratio == 0 || expected <= 0 || (worst-expected)/expected <= kind.ratio) {
				continue
			}
			tolerance := WorstCaseTolerance{AllowHardRisk: kind.allow}
			if kind.ratio != 0 {
				ratio := F64(kind.ratio)
				tolerance.MaxExpectedSlowdownRatio = &ratio
			}
			out = append(out, SolverVariant{Kind: kind.name, Tolerance: tolerance, Decision: c.Decision,
				Expected: c.Evaluation, WorstCase: c.WorstCase, WorstCaseFeasible: c.WorstCaseFeasible, Risks: c.Risks})
			break
		}
	}
	return out
}
