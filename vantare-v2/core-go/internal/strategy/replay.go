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
	l, err := m.ledger(decision)
	if err != nil {
		return out, err
	}
	for _, used := range l.used {
		out.Stints = append(out.Stints, used.requirement())
	}
	start := m.start(&l)
	out.Initial, out.Finish = ResourceRequirement{F64(start[0]), F64(start[1])}, l.reserve.requirement()
	return out, nil
}

// start es la carga con la que sale un plan: la configurada o la mínima.
func (m *model) start(l *ledger) load {
	least, _ := minimumLoad(l.used, l.service, l.reserve)
	var out load
	for i, s := range m.initial() {
		out[i] = amount(min(least[i], m.res[i].capacity))
		if s != nil {
			out[i] = float64(s.Value)
		}
	}
	return out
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

func resourceStatus(v any, name string, capacity, remaining, required, terminal int64) ResourceReserveStatus {
	kind := str(get(v, "kind"))
	active := capacity > 0 && kind != "" && kind != "none"
	if !active {
		required = 0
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
	return out
}

func (m *model) reserveStatus(l *ledger, left pair) (ReserveStatus, error) {
	var out ReserveStatus
	if _, err := unitsOf(F64(amount(l.total[0])), F64(amount(l.total[1]))); err != nil {
		return out, err
	}
	out.Fuel = resourceStatus(m.input.FuelReserve, "fuel", m.res[0].capacity, left[0], l.reserve[0], l.terminal[0])
	out.VirtualEnergy = resourceStatus(m.input.VirtualEnergyReserve, "virtual_energy", m.res[1].capacity, left[1], l.reserve[1], l.terminal[1])
	out.Satisfied = out.Fuel.Satisfied && out.VirtualEnergy.Satisfied
	for _, r := range []ResourceReserveStatus{out.Fuel, out.VirtualEnergy} {
		if r.Active && r.EffectiveLapsAvailable && (out.LimitingResource == "" || r.EffectiveLaps < out.EffectiveLaps) {
			out.EffectiveLaps, out.LimitingResource = r.EffectiveLaps, r.Resource
		}
	}
	return out, nil
}

// load es una carga en litros y puntos.
type load [2]float64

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
	l, err := m.ledger(decision)
	if err != nil {
		return none, err
	}
	start := m.start(&l)
	if initial != nil {
		start = *initial
	}
	for i, s := range m.initial() {
		if s != nil && float64(s.Value) != start[i] {
			return none, require(false, []string{"explicit fuel", "explicit VE"}[i]+" differs from configured load")
		}
	}
	formation := m.input.Formation.Seconds.Value
	r := run{evaluation: Evaluation{FormationSeconds: formation}}
	r.evaluation.total()
	if r.tank, err = unitsOf(F64(start[0]), F64(start[1])); err != nil {
		return none, err
	}
	if err := require(r.tank.fits(m.capacity()), "initial load exceeds capacity"); err != nil {
		return none, err
	}
	result := ReplayResult{ContractVersion: "strategy.solver.replay.v1", Evaluation: r.evaluation}
	fail := func(code string) (ReplayResult, error) { return failed(result, decision, code) }
	var ok bool
	if r.tyre, ok = m.tyres.resolve(decision.Stints[0].Compound, decision.Stints[0].TyreFitment, nil, true); !ok {
		return fail("tyre_inventory_insufficient")
	}
	result.Decision.Stints = make([]StintDecision, 0, len(decision.Stints))
	result.Decision.PitStops = make([]PitDecision, 0, len(decision.PitStops))
	result.Stints = make([]ReplayStint, 0, len(decision.Stints))
	for index := range decision.Stints {
		asked := &decision.Stints[index]
		driver, err := m.driverIndex(asked.Driver)
		if err != nil {
			return none, err
		}
		id := m.drivers[driver].id
		if !m.sequenceAllows(index, id) {
			return fail("driver_sequence")
		}
		level, err := m.level(asked.SavingLevel)
		if err != nil {
			return none, err
		}
		before := r
		leg, code, err := m.drive(&r, asked.Laps, driver, level)
		if err == nil && code == resourceExhausted {
			result.Failure, err = m.exhaustion(index, &before, asked.Laps, id, level)
		}
		if err != nil {
			return none, err
		}
		result.Evaluation = r.evaluation
		if index+1 == len(decision.Stints) && r.laps > before.laps {
			result.FinalLapStartSeconds = before.evaluation.TotalSeconds
			if asked.Laps > 1 {
				partial, err := m.stint(before.laps+1, asked.Laps-1, before.tank[0], id, level, before.tyre.mounted(before.tyreUsage, before.age))
				if err != nil {
					return none, err
				}
				result.FinalLapStartSeconds += partial.TotalSeconds
			}
		}
		if code != "" {
			return fail(code)
		}
		if index == 0 {
			leg.FormationSeconds = formation
			leg.total()
		}
		result.Stints = append(result.Stints, ReplayStint{index, asked.Laps, leg})
		result.Decision.Stints = append(result.Decision.Stints, m.stintDecision(index, asked.Laps, id, r.tyre, level))
		if n := len(result.Decision.PitStops); n > 0 {
			last := &result.Decision.PitStops[n-1]
			last.Driver, last.SavingLevel = id, level.Level
		}
		if index >= len(decision.PitStops) {
			continue
		}
		pit := decision.PitStops[index]
		if err := require(r.tank.plus(l.service[index]).fits(m.capacity()), "pit service exceeds capacity"); err != nil {
			return none, err
		}
		following := &decision.Stints[index+1]
		next, ok := m.tyres.resolve(following.Compound, following.TyreFitment, &r.tyre, pit.ChangeTyres)
		if !ok {
			return fail("tyre_choice_invalid")
		}
		pit.Compound, pit.TyreFitment = next.compound, next.fitment
		full, seconds := m.pit(pit)
		r.service(l.service[index], tyreOption{next, pit.ChangeTyres}, seconds)
		result.Decision.PitStops, result.Evaluation = append(result.Decision.PitStops, full), r.evaluation
		stint := &result.Stints[index].Evaluation
		stint.PitSeconds += F64(seconds)
		stint.total()
	}
	if result.Reserve, err = m.reserveStatus(&l, r.tank); err != nil {
		return none, err
	}
	if complete {
		if !result.Reserve.Satisfied {
			return fail("reserve_not_met")
		}
		if reason := completedReason(m, &result.Decision); reason != "" {
			return fail(reason)
		}
		if d := m.dims.RaceDurationSeconds; d != nil &&
			(timeCmp(float64(result.FinalLapStartSeconds), float64(*d)) >= 0 || timeCmp(float64(result.Evaluation.TotalSeconds), float64(*d)) < 0) {
			return fail("timed_horizon")
		}
	}
	result.Feasible = true
	return result, nil
}

// exhaustion busca la primera vuelta que no se completa. Si coinciden varios
// recursos: combustible, energía y ruedas, por ese orden.
func (m *model) exhaustion(stint int, r *run, laps uint32, driverID string, level *savingLevel) (*ReplayFailure, error) {
	left := r.tank
	age := r.tyre.age(r.tyreUsage, r.age)
	for lap := uint32(1); lap <= laps; lap++ {
		used, err := m.usage(r.laps+lap, 1, driverID, level)
		if err != nil {
			return nil, err
		}
		left = left.minus(used)
		for _, c := range []struct {
			out      bool
			resource ExhaustedResource
		}{{left[0] < 0, ExhaustedFuel}, {left[1] < 0, ExhaustedVirtualEnergy}, {m.wornOut(age + lap), ExhaustedTyres}} {
			if c.out {
				return &ReplayFailure{stint, r.laps + lap, c.resource}, nil
			}
		}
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
