package strategy

import (
	"errors"
	"math"
	"slices"
)

// ExhaustedResource es lo que se agota en un plan reproducido que no llega.
type ExhaustedResource string

const (
	ExhaustedFuel          ExhaustedResource = "Fuel"
	ExhaustedVirtualEnergy ExhaustedResource = "VirtualEnergy"
	ExhaustedTyres         ExhaustedResource = "Tyres"
)

// ReplayFailure: Lap es la primera vuelta que no se completa y Stint su tramo.
type ReplayFailure struct {
	Stint    int
	Lap      uint32
	Resource ExhaustedResource
}

type ReplayStint struct {
	Index      int        `json:"index"`
	Laps       uint32     `json:"laps"`
	Evaluation Evaluation `json:"evaluation"`
}

type SolverReason struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type ReplayResult struct {
	ContractVersion      string             `json:"contractVersion"`
	FinalLapStartSeconds F64                `json:"finalLapStartSeconds"`
	Decision             DecisionVector     `json:"decision"`
	Evaluation           Evaluation         `json:"evaluation"`
	Stints               List[ReplayStint]  `json:"stints"`
	Reserve              ReserveStatus      `json:"reserve"`
	Feasible             bool               `json:"feasible"`
	Reasons              List[SolverReason] `json:"reasons"`
	// Solo con `resource_exhausted`; no forma parte del JSON del replay.
	Failure *ReplayFailure `json:"-"`
}

func validateShape(input *Input, d *DecisionVector) error {
	if err := require(len(d.Stints) > 0 && len(d.PitStops)+1 == len(d.Stints), "stints must equal pits + 1"); err != nil {
		return err
	}
	lap := uint32(0)
	for i, stint := range d.Stints {
		if err := require(stint.Laps > 0, "stint.laps"); err != nil {
			return err
		}
		if stint.Laps > math.MaxUint32-lap {
			return errors.New("invalid_input: laps overflow")
		}
		lap += stint.Laps
		if i < len(d.PitStops) {
			pit := d.PitStops[i]
			if err := require(pit.Lap == lap, "pit lap must equal preceding stint boundary"); err != nil {
				return err
			}
			if _, err := units(float64(pit.FuelLiters)); err != nil {
				return err
			}
			if _, err := units(float64(pit.VEPercent)); err != nil {
				return err
			}
		}
	}
	timed := populated(input.Extra["raceDurationSeconds"])
	ok := lap == input.RaceLaps || (timed && lap < input.RaceLaps)
	return require(ok, "stint laps do not match horizon")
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

func requirements(m *model, decision *DecisionVector) (DecisionResourceRequirements, error) {
	var out DecisionResourceRequirements
	var usedF, usedV, serviceF, serviceV, minF, minV int64
	var lap uint32
	for i, stint := range decision.Stints {
		level, err := m.level(stint.SavingLevel)
		if err != nil {
			return out, err
		}
		f, v, err := m.usage(lap+1, stint.Laps, stint.Driver, level)
		if err != nil {
			return out, err
		}
		out.Stints = append(out.Stints, ResourceRequirement{F64(amount(f)), F64(amount(v))})
		usedF += f
		usedV += v
		minF = max(minF, usedF-serviceF)
		minV = max(minV, usedV-serviceV)
		lap += stint.Laps
		if i < len(decision.PitStops) {
			pf, err := units(float64(decision.PitStops[i].FuelLiters))
			if err != nil {
				return out, err
			}
			pv, err := units(float64(decision.PitStops[i].VEPercent))
			if err != nil {
				return out, err
			}
			serviceF += pf
			serviceV += pv
		}
	}
	if len(decision.Stints) == 0 {
		return out, errors.New("invalid_input: missing stint")
	}
	last := decision.Stints[len(decision.Stints)-1]
	level, err := m.level(last.SavingLevel)
	if err != nil {
		return out, err
	}
	terminalF, terminalV, err := m.usage(lap, 1, last.Driver, level)
	if err != nil {
		return out, err
	}
	f, err := requiredReserve(m.input.FuelReserve, terminalF, usedF, lap)
	if err != nil {
		return out, err
	}
	v, err := requiredReserve(m.input.VirtualEnergyReserve, terminalV, usedV, lap)
	if err != nil {
		return out, err
	}
	out.Finish = ResourceRequirement{F64(amount(f)), F64(amount(v))}
	minF = min(max(minF, usedF+f-serviceF), m.fuel.capacity)
	minV = min(max(minV, usedV+v-serviceV), m.ve.capacity)
	out.Initial = ResourceRequirement{F64(amount(minF)), F64(amount(minV))}
	if s := m.dims.InitialFuelLiters; s != nil {
		out.Initial.FuelLiters = s.Value
	}
	if s := m.dims.InitialVEPercent; s != nil {
		out.Initial.VEPercent = s.Value
	}
	return out, nil
}

func requiredReserve(v any, terminal, used int64, laps uint32) (int64, error) {
	consumption := amount(terminal)
	if str(get(v, "kind")) == "percent" {
		consumption = amount(used) / float64(laps)
	}
	value, err := reserveAmount(v, consumption, laps)
	if err != nil {
		return 0, err
	}
	return units(value)
}

func resourceStatus(v any, name string, capacity, remaining, terminal, used int64, laps uint32) (ResourceReserveStatus, error) {
	kind := str(get(v, "kind"))
	active := capacity > 0 && kind != "" && kind != "none"
	var required int64
	if active {
		var err error
		if required, err = requiredReserve(v, terminal, used, laps); err != nil {
			return ResourceReserveStatus{}, err
		}
	}
	evidence := get(v, "selection")
	var requested float64
	if kind == "laps" {
		evidence = get(v, "laps", "evidence")
		requested = f64Or(get(v, "laps", "value"))
	}
	if evidence == nil {
		evidence = map[string]any{"provenance": map[string]any{"kind": "", "sourceId": ""}, "confidence": map[string]any{"level": "", "basis": ""}}
	}
	out := ResourceReserveStatus{
		Resource: name, Configured: kind != "", Active: active, Kind: kind, RequestedLaps: F64(requested),
		RequiredAmount: F64(amount(required)), RemainingAmount: F64(amount(remaining)),
		EffectiveLapsAvailable: active && terminal > 0, Satisfied: !active || remaining >= required, Evidence: evidence,
	}
	if out.EffectiveLapsAvailable {
		out.EffectiveLaps = F64(amount(remaining) / amount(terminal))
	}
	return out, nil
}

func reserveStatus(m *model, d *DecisionVector, f, v int64) (ReserveStatus, error) {
	var out ReserveStatus
	var laps uint32
	for _, s := range d.Stints {
		laps += s.Laps
	}
	if len(d.Stints) == 0 {
		return out, errors.New("invalid_input: missing stint")
	}
	last := d.Stints[len(d.Stints)-1]
	level, err := m.level(last.SavingLevel)
	if err != nil {
		return out, err
	}
	terminalF, terminalV, err := m.usage(laps, 1, last.Driver, level)
	if err != nil {
		return out, err
	}
	req, err := requirements(m, d)
	if err != nil {
		return out, err
	}
	var sumF, sumV float64
	for _, s := range req.Stints {
		sumF += float64(s.FuelLiters)
		sumV += float64(s.VEPercent)
	}
	usedF, err := units(sumF)
	if err != nil {
		return out, err
	}
	usedV, err := units(sumV)
	if err != nil {
		return out, err
	}
	if out.Fuel, err = resourceStatus(m.input.FuelReserve, "fuel", m.fuel.capacity, f, terminalF, usedF, laps); err != nil {
		return out, err
	}
	if out.VirtualEnergy, err = resourceStatus(m.input.VirtualEnergyReserve, "virtual_energy", m.ve.capacity, v, terminalV, usedV, laps); err != nil {
		return out, err
	}
	out.Satisfied = out.Fuel.Satisfied && out.VirtualEnergy.Satisfied
	for _, r := range []ResourceReserveStatus{out.Fuel, out.VirtualEnergy} {
		if r.Active && r.EffectiveLapsAvailable && (out.LimitingResource == "" || r.EffectiveLaps < out.EffectiveLaps) {
			out.EffectiveLaps, out.LimitingResource = r.EffectiveLaps, r.Resource
		}
	}
	return out, nil
}

type load struct{ fuel, ve float64 }

// ReplayDecisionV2 reevalúa exactamente lo editado; nunca optimiza.
func ReplayDecisionV2(input *Input, decision *DecisionVector) (ReplayResult, error) {
	return replay(input, decision, nil, true)
}

// ReplayDecisionV2WithResources usa la carga inicial del editor tal cual.
func ReplayDecisionV2WithResources(input *Input, decision *DecisionVector, fuel, ve float64) (ReplayResult, error) {
	return replay(input, decision, &load{fuel, ve}, true)
}

func replay(input *Input, decision *DecisionVector, initial *load, complete bool) (ReplayResult, error) {
	m, err := newModel(input)
	if err != nil {
		return ReplayResult{}, err
	}
	if err := validateShape(input, decision); err != nil {
		return ReplayResult{}, err
	}
	return replayModel(m, decision, initial, complete)
}

func failed(result ReplayResult, decision *DecisionVector, code string) (ReplayResult, error) {
	result.Decision = DecisionVector{slices.Clone(decision.PitStops), slices.Clone(decision.Stints)}
	result.Stints = nil
	result.Reasons = append(result.Reasons, SolverReason{code, code})
	return result, nil
}

func replayModel(m *model, decision *DecisionVector, initial *load, complete bool) (ReplayResult, error) {
	var none ReplayResult
	req, err := requirements(m, decision)
	if err != nil {
		return none, err
	}
	start := load{float64(req.Initial.FuelLiters), float64(req.Initial.VEPercent)}
	if initial != nil {
		start = *initial
	}
	if s := m.dims.InitialFuelLiters; s != nil {
		if err := require(float64(s.Value) == start.fuel, "explicit fuel differs from configured load"); err != nil {
			return none, err
		}
	}
	if s := m.dims.InitialVEPercent; s != nil {
		if err := require(float64(s.Value) == start.ve, "explicit VE differs from configured load"); err != nil {
			return none, err
		}
	}
	f, err := units(start.fuel)
	if err != nil {
		return none, err
	}
	v, err := units(start.ve)
	if err != nil {
		return none, err
	}
	if err := require(f <= m.fuel.capacity && v <= m.ve.capacity, "initial load exceeds capacity"); err != nil {
		return none, err
	}
	result := ReplayResult{ContractVersion: "strategy.solver.replay.v1",
		Evaluation: Evaluation{FormationSeconds: m.input.Formation.Seconds.Value}}
	result.Evaluation.total()
	var lap, tyreAge uint32
	first := decision.Stints[0]
	tyre, ok := m.tyres.resolve(first.Compound, first.TyreFitment, nil, true)
	if !ok {
		return failed(result, decision, "tyre_inventory_insufficient")
	}
	var drivers driverState
	usage := map[string]uint32{}
	result.Decision.Stints = make([]StintDecision, 0, len(decision.Stints))
	result.Decision.PitStops = make([]PitDecision, 0, len(decision.PitStops))
	result.Stints = make([]ReplayStint, 0, len(decision.Stints))
	for index := range decision.Stints {
		requested := &decision.Stints[index]
		driverIndex, err := m.driverIndex(requested.Driver)
		if err != nil {
			return none, err
		}
		id := m.drivers[driverIndex].id
		if !m.sequenceAllows(index, id) {
			return failed(result, decision, "driver_sequence")
		}
		level, err := m.level(requested.SavingLevel)
		if err != nil {
			return none, err
		}
		if !m.weather.allowed(tyre.compound, lap+1, requested.Laps) {
			return failed(result, decision, "compound_not_allowed_for_climate")
		}
		usedF, usedV, err := m.usage(lap+1, requested.Laps, requested.Driver, level)
		if err != nil {
			return none, err
		}
		life := float64(m.input.TyreLifeLaps.Value)
		if usedF > f || usedV > v || (life > 0 && float64(tyre.age(usage, tyreAge)+requested.Laps) > life) {
			if result.Failure, err = exhaustion(m, index, lap, requested, level, f, v, tyre.age(usage, tyreAge)); err != nil {
				return none, err
			}
			return failed(result, decision, "resource_exhausted")
		}
		// El desgaste sigue desde la misma edad que cuenta para la vida (#2691).
		set := tyre.mounted(usage, tyreAge)
		eval, err := m.stint(lap+1, requested.Laps, f, requested.Driver, level, set)
		if err != nil {
			return none, err
		}
		if index+1 == len(decision.Stints) {
			result.FinalLapStartSeconds = result.Evaluation.TotalSeconds
			if requested.Laps > 1 {
				partial, err := m.stint(lap+1, requested.Laps-1, f, requested.Driver, level, set)
				if err != nil {
					return none, err
				}
				result.FinalLapStartSeconds += partial.TotalSeconds
			}
		}
		before := result.Evaluation
		result.Evaluation.add(&eval)
		if code := m.applyDriver(&drivers, driverIndex, lap+1, requested.Laps, &before, &result.Evaluation); code != "" {
			return failed(result, decision, code)
		}
		if index == 0 {
			eval.FormationSeconds = m.input.Formation.Seconds.Value
			eval.total()
		}
		result.Stints = append(result.Stints, ReplayStint{index, requested.Laps, eval})
		result.Decision.Stints = append(result.Decision.Stints, StintDecision{
			Index: index, Laps: requested.Laps, Driver: id, Compound: tyre.compound, TyreFitment: tyre.fitment,
			SavingLevel: level.Level, FuelSavedPerLap: level.FuelSavedPerLap, VESavedPerLap: level.VESavedPerLap,
			TimeCostPerLap: level.TimeCostPerLap, SavingCostSeconds: level.TimeCostPerLap * F64(requested.Laps),
		})
		if n := len(result.Decision.PitStops); n > 0 {
			result.Decision.PitStops[n-1].Driver = id
			result.Decision.PitStops[n-1].SavingLevel = level.Level
		}
		f -= usedF
		v -= usedV
		lap += requested.Laps
		tyreAge += requested.Laps
		tyre.use(usage, requested.Laps)
		if index >= len(decision.PitStops) {
			continue
		}
		pit := decision.PitStops[index]
		pf, err := units(float64(pit.FuelLiters))
		if err != nil {
			return none, err
		}
		pv, err := units(float64(pit.VEPercent))
		if err != nil {
			return none, err
		}
		if err := require(pf <= m.fuel.capacity-f && pv <= m.ve.capacity-v, "pit service exceeds capacity"); err != nil {
			return none, err
		}
		following := &decision.Stints[index+1]
		next, ok := m.tyres.resolve(following.Compound, following.TyreFitment, &tyre, pit.ChangeTyres)
		if !ok {
			return failed(result, decision, "tyre_choice_invalid")
		}
		pit.Compound, pit.TyreFitment = next.compound, next.fitment
		full, seconds := m.pit(pit)
		tyre = next
		result.Decision.PitStops = append(result.Decision.PitStops, full)
		result.Evaluation.PitSeconds += F64(seconds)
		result.Evaluation.total()
		stint := &result.Stints[index].Evaluation
		stint.PitSeconds += F64(seconds)
		stint.total()
		f += pf
		v += pv
		if pit.ChangeTyres {
			tyreAge = 0
		}
	}
	if result.Reserve, err = reserveStatus(m, &result.Decision, f, v); err != nil {
		return none, err
	}
	if complete {
		if !result.Reserve.Satisfied {
			return failed(result, decision, "reserve_not_met")
		}
		if reason := completedReason(m, &result.Decision); reason != "" {
			return failed(result, decision, reason)
		}
		if d := m.dims.RaceDurationSeconds; d != nil &&
			(timeCmp(float64(result.FinalLapStartSeconds), float64(*d)) >= 0 || timeCmp(float64(result.Evaluation.TotalSeconds), float64(*d)) < 0) {
			return failed(result, decision, "timed_horizon")
		}
	}
	result.Feasible = true
	return result, nil
}

// exhaustion busca la primera vuelta que no se completa. Si coinciden varios
// recursos: combustible, energía y ruedas, por ese orden.
func exhaustion(m *model, stint int, done uint32, requested *StintDecision, level *savingLevel, availableF, availableV int64, tyreAge uint32) (*ReplayFailure, error) {
	life := float64(m.input.TyreLifeLaps.Value)
	var fuel, ve int64
	for lap := done + 1; lap <= done+requested.Laps; lap++ {
		f, v, err := m.usage(lap, 1, requested.Driver, level)
		if err != nil {
			return nil, err
		}
		fuel += f
		ve += v
		var resource ExhaustedResource
		switch {
		case fuel > availableF:
			resource = ExhaustedFuel
		case ve > availableV:
			resource = ExhaustedVirtualEnergy
		case life > 0 && float64(tyreAge+lap-done) > life:
			resource = ExhaustedTyres
		default:
			continue
		}
		return &ReplayFailure{stint, lap, resource}, nil
	}
	return nil, errors.New("invalid_input: resource_exhausted sin vuelta de fallo")
}

func completedReason(m *model, d *DecisionVector) string {
	rules := &m.input.EventRules
	if s := m.dims.DriverSequence; len(s) > 0 {
		if len(d.Stints) < len(s) {
			return "driver_sequence"
		}
		for i := range d.Stints {
			if !m.sequenceAllows(i, d.Stints[i].Driver) {
				return "driver_sequence"
			}
		}
	}
	for _, id := range sortedKeys(m.rules.DriverLimits) {
		limit := m.rules.DriverLimits[id]
		var laps uint32
		for _, s := range d.Stints {
			if s.Driver == id {
				laps += s.Laps
			}
		}
		if limit.MinLaps != nil && laps < *limit.MinLaps {
			return "driver_minimum_laps"
		}
	}
	if rules.MinPitStops != nil && len(d.PitStops) < *rules.MinPitStops {
		return "minimum_pit_stops"
	}
	if rules.MaxPitStops != nil && len(d.PitStops) > *rules.MaxPitStops {
		return "maximum_pit_stops"
	}
	for _, w := range rules.RequiredWindows {
		if !slices.ContainsFunc(d.PitStops, func(p PitDecision) bool { return p.Lap >= w.FromLap && p.Lap <= w.ToLap }) {
			return "required_pit_window"
		}
	}
	for _, c := range m.rules.MandatoryCompounds {
		if !slices.ContainsFunc(d.Stints, func(s StintDecision) bool { return s.Compound == c }) {
			return "mandatory_compound"
		}
	}
	return ""
}

func timeCmp(l, r float64) int {
	if math.Abs(l-r) <= float64(max(math.Abs(l), math.Abs(r), 1)*1e-12) {
		return 0
	}
	return totalCmp(l, r)
}
