package strategy

import (
	"context"
	"errors"
	"maps"
	"math"
	"slices"
	"strings"
	"time"

	"vantare/core/internal/jsonx"
)

// Búsqueda extendida: proyecciones, compuestos, pilotos, clima y carreras por
// duración.

func needsExtended(input *Input) bool {
	if len(input.EventRules.RequiredWindows) > 16 {
		return true
	}
	for _, extra := range []map[string]any{input.Extra, input.EventRules.Extra} {
		for _, v := range extra {
			if populated(v) {
				return true
			}
		}
	}
	return false
}

func cancelled(done <-chan struct{}) bool {
	select {
	case <-done:
		return true
	default:
		return false
	}
}

var errCancelled = errors.New("cancelled")

// limit es un plazo sobre el reloj; con millis negativo no hay.
type limit struct {
	started time.Time
	millis  int64
}

func (l limit) exceeded() bool {
	return l.millis >= 0 && time.Since(l.started).Milliseconds() > l.millis
}

// link es un tramo de un plan parcial y la parada que lo precede. Los planes
// comparten su historia: ramificar no la copia.
type link struct {
	prev  *link
	pit   PitDecision // solo si prev != nil
	stint StintDecision
}

type state struct {
	run
	chain         *link
	pit           PitDecision // parada pendiente de tramo
	pending       bool
	worstFeasible bool
	stints        int
	covered       uint64 // ventanas obligatorias cumplidas
	mounted       uint8  // compuestos obligatorios montados
	worst         pair   // lo que queda en el caso adverso
}

func (s *state) pits() int {
	if s.pending {
		return s.stints
	}
	return max(s.stints-1, 0)
}

func (s *state) items() int { return s.stints + s.pits() }

func (s *state) decision() DecisionVector {
	n := s.pits()
	d := DecisionVector{PitStops: make([]PitDecision, n), Stints: make([]StintDecision, s.stints)}
	if s.pending {
		d.PitStops[n-1] = s.pit
	}
	for i, l := s.stints-1, s.chain; l != nil; i, l = i-1, l.prev {
		d.Stints[i] = l.stint
		if l.prev != nil {
			d.PitStops[i-1] = l.pit
		}
	}
	return d
}

func pitCmp(a, b *PitDecision) int {
	if a.Lap != b.Lap {
		if a.Lap < b.Lap {
			return -1
		}
		return 1
	}
	if c := totalCmp(float64(a.FuelLiters), float64(b.FuelLiters)); c != 0 {
		return c
	}
	return totalCmp(float64(a.VEPercent), float64(b.VEPercent))
}

// decisionKey es el JSON de la decisión sin los desgloses de coste, que se
// derivan de campos anteriores y por eso no deciden ningún orden.
func decisionKey(d *DecisionVector) string {
	bare := DecisionVector{slices.Clone(d.PitStops), d.Stints}
	for i := range bare.PitStops {
		bare.PitStops[i].PitCostInput, bare.PitStops[i].PitBreakdown = nil, nil
	}
	data, err := jsonx.Marshal(bare)
	if err != nil {
		return ""
	}
	return string(data)
}

func decisionCmp(l, r *DecisionVector) int {
	if len(l.PitStops) != len(r.PitStops) {
		if len(l.PitStops) < len(r.PitStops) {
			return -1
		}
		return 1
	}
	for i := range l.PitStops {
		if c := pitCmp(&l.PitStops[i], &r.PitStops[i]); c != 0 {
			return c
		}
	}
	return strings.Compare(decisionKey(l), decisionKey(r))
}

func compareState(l, r *state) int {
	if c := timeCmp(float64(l.evaluation.TotalSeconds), float64(r.evaluation.TotalSeconds)); c != 0 {
		return c
	}
	if a, b := l.pits(), r.pits(); a != b {
		if a < b {
			return -1
		}
		return 1
	}
	// Las paradas se comparan sobre la historia compartida; solo si también
	// empatan hace falta escribir las dos decisiones.
	if l.pending == r.pending {
		if c := chainPitCmp(l.chain, r.chain); c != 0 {
			return c
		}
		if l.pending {
			if c := pitCmp(&l.pit, &r.pit); c != 0 {
				return c
			}
		}
	}
	a, b := l.decision(), r.decision()
	return decisionCmp(&a, &b)
}

// chainPitCmp compara parada a parada dos historias con las mismas paradas.
func chainPitCmp(a, b *link) int {
	if a == b || a == nil || b == nil || a.prev == nil || b.prev == nil {
		return 0
	}
	if c := chainPitCmp(a.prev, b.prev); c != 0 {
		return c
	}
	return pitCmp(&a.pit, &b.pit)
}

// dominance es cuándo un plan parcial descarta a otro en la misma vuelta: lo que
// depende del modelo y no de los planes.
type dominance struct {
	percent                             [2]bool // reserva en % de lo gastado
	risk, sameTime, sameStops, sameFuel bool
	fixedStops                          int // las que hacen falta para respetar lo fijado
}

func newDominance(m *model, risk bool, fixedStops int) dominance {
	rules := &m.input.EventRules
	d := dominance{risk: risk, fixedStops: fixedStops, sameTime: m.dims.RaceDurationSeconds != nil, sameFuel: m.fuelWeight > 0,
		sameStops: fixedStops > 0 || rules.MinPitStops != nil || rules.MaxPitStops != nil || len(m.dims.DriverSequence) > 0}
	for i, reserve := range m.input.reserves() {
		d.percent[i] = str(get(reserve, "kind")) == "percent"
	}
	for _, limit := range m.rules.DriverLimits {
		d.sameTime = d.sameTime || len(limit.UnavailableTime) > 0
	}
	return d
}

// over dice si l descarta a r. Lo barato y lo que más separa va primero.
func (d *dominance) over(l, r *state) bool {
	if !r.tank.fits(l.tank) || l.age != r.age || l.covered != r.covered || l.mounted != r.mounted {
		return false
	}
	order := timeCmp(float64(l.evaluation.TotalSeconds), float64(r.evaluation.TotalSeconds))
	if order > 0 || (d.sameTime && order != 0) {
		return false
	}
	lp, rp := l.pits(), r.pits()
	// Con algo fijado solo se comparan estados con las mismas paradas hechas y,
	// mientras queden fijadas por delante, con los mismos niveles.
	if lp > rp || (d.sameStops && lp != rp) || (lp < d.fixedStops && l.tank != r.tank) || (d.sameFuel && l.tank[0] != r.tank[0]) {
		return false
	}
	if d.risk && ((!l.worstFeasible && r.worstFeasible) || (l.worstFeasible && !r.worst.fits(l.worst))) {
		return false
	}
	if (d.percent[0] && l.used[0] != r.used[0]) || (d.percent[1] && l.used[1] != r.used[1]) {
		return false
	}
	return l.drivers.equal(&r.drivers) && l.tyre.equal(r.tyre) && maps.Equal(l.tyreUsage, r.tyreUsage) &&
		(order < 0 || compareState(l, r) <= 0)
}

// Historias retenidas como mucho: al llegar al tope el resultado es
// `not_proven`, nunca `no_solution`.
const (
	maxFrontierStates        = 4_096
	maxFrontierDecisionItems = 16_384
)

type bound struct {
	laps    uint32
	seconds float64
}

func cannotImprove(end uint32, seconds float64, m *model, minimumLap *float64, incumbent *bound) bool {
	if minimumLap == nil || incumbent == nil || m.dims.RaceDurationSeconds == nil {
		return false
	}
	duration, pace := float64(*m.dims.RaceDurationSeconds), *minimumLap
	// Sin contar boxes, desgaste, recursos ni pilotos futuros: una cota
	// optimista de vueltas, incluida la que cruza la duración.
	upper := end
	for finish := end + 1; finish <= m.input.RaceLaps; finish++ {
		if timeCmp(seconds+float64(float64(finish-end-1)*pace), duration) >= 0 {
			break
		}
		upper = finish
	}
	rest := uint32(0)
	if incumbent.laps > end {
		rest = incumbent.laps - end
	}
	return upper < incumbent.laps || (upper == incumbent.laps && timeCmp(seconds+float64(float64(rest)*pace), incumbent.seconds) > 0)
}

func solveExtended(ctx context.Context, original *Input, fixedList []FixedStop, partial bool, deadlineMillis int64) (SolverOutcome, error) {
	var none SolverOutcome
	done := ctx.Done()
	if cancelled(done) {
		return none, errCancelled
	}
	deadline := limit{time.Now(), deadlineMillis}
	effective, requested := effectiveInput(original)
	input := &effective
	m, err := newModel(input)
	if err != nil {
		return none, err
	}
	fixed, invalid := newFixedPlan(fixedList, &m.res)
	if invalid != nil {
		return none, invalid
	}
	fixedStops := len(fixed)
	worstInput, costInput := envelope(input, true), envelope(input, false)
	worst, err := newModel(&worstInput)
	if err != nil {
		return none, err
	}
	cost, err := newModel(&costInput)
	if err != nil {
		return none, err
	}
	risk := riskActive(m, worst)
	// El atajo de una parada y la semilla no saben de cantidades fijadas.
	var certified []ReplayResult
	if len(fixed) == 0 {
		if certified, err = onePit(done, m, worst, cost, risk, deadline); err != nil {
			return none, err
		}
	}
	boundCertified := certified != nil
	maxWork, maxIterations := input.Budget.MaxCandidates, input.Budget.MaxIterations
	if maxWork == 0 {
		maxWork = 10_000_000
	}
	if maxIterations == 0 {
		maxIterations = 100_000_000
	}
	pruned, work, iterations := 0, 0, 0
	reason := ""
	var seed *ReplayResult
	if !boundCertified && len(fixed) == 0 {
		if seed, err = greedySeed(done, m, deadline); err != nil {
			return none, err
		}
	}
	var incumbent *bound
	if seed != nil {
		b := bound{seconds: float64(seed.Evaluation.TotalSeconds)}
		for _, s := range seed.Decision.Stints {
			b.laps += s.Laps
		}
		incumbent = &b
	}
	// Sin correcciones de ritmo negativas ninguna vuelta baja del ritmo base.
	var minimumLap *float64
	if !risk && m.dims.Weather == nil && !m.tyres.enabled() && len(m.dims.CompoundPace) == 0 && len(m.pacePoints) == 0 &&
		m.fuelWeight == 0 && m.input.DegradationPerLapSeconds.Value >= 0 &&
		!slices.ContainsFunc(m.levels, func(l savingLevel) bool { return !(l.TimeCostPerLap >= 0) }) {
		fastest := m.fastestLap()
		minimumLap = &fastest
	}
	var start state
	full, worstFull := m.initialLoad(), worst.initialLoad()
	if start.tank, err = unitsOf(F64(full[0]), F64(full[1])); err != nil {
		return none, err
	}
	if start.worst, err = unitsOf(F64(worstFull[0]), F64(worstFull[1])); err != nil {
		return none, err
	}
	start.worstFeasible = true
	start.evaluation = Evaluation{FormationSeconds: input.Formation.Seconds.Value, TotalSeconds: input.Formation.Seconds.Value}
	frontier := map[uint32][]state{}
	for _, c := range m.tyres.initial() {
		s := start
		s.tyre = c
		frontier[0] = append(frontier[0], s)
	}
	var completed, safeCompleted []state
	retainedStates, retainedItems := len(frontier[0]), 0
	if boundCertified {
		clear(frontier)
	}
	rule := newDominance(m, risk, fixedStops)
	// compared cuenta una comparación; false si se acaba el presupuesto. El reloj
	// y la cancelación se miran cada 64.
	compared := func() bool {
		if iterations++; iterations > maxIterations {
			reason = "iteration_budget_exhausted"
		} else if iterations%64 == 0 && deadline.exceeded() {
			reason = "deadline_exceeded"
		}
		return reason == "" && !(iterations%64 == 0 && cancelled(done))
	}
	timedRace := m.dims.RaceDurationSeconds != nil
	byLapsThenTime := func(l, r state) int {
		if timedRace && l.laps != r.laps {
			if l.laps > r.laps {
				return -1
			}
			return 1
		}
		return compareState(&l, &r)
	}
search:
	for lap := uint32(0); lap <= input.RaceLaps && len(frontier) > 0; lap++ {
		nodes, ok := frontier[lap]
		if !ok {
			continue
		}
		delete(frontier, lap)
		for n := range nodes {
			node := &nodes[n]
			retainedStates--
			retainedItems -= node.items()
			for driverIndex := range m.drivers {
				driver := &m.drivers[driverIndex]
				if !m.sequenceAllows(node.stints, driver.id) {
					continue
				}
				for levelIndex := range m.levels {
					level := &m.levels[levelIndex]
					for laps := uint32(1); laps <= input.RaceLaps-lap; laps++ {
						if cancelled(done) {
							return none, errCancelled
						}
						if deadline.exceeded() {
							reason = "deadline_exceeded"
							break search
						}
						after := *node
						_, code, err := m.drive(&after.run, laps, driverIndex, level)
						if err != nil {
							return none, err
						}
						if code == resourceExhausted {
							break
						}
						if code != "" {
							continue
						}
						worstLevel, err := worst.level(level.Level)
						if err != nil {
							return none, err
						}
						spent, err := worst.usage(lap+1, laps, driver.id, worstLevel)
						if err != nil {
							return none, err
						}
						after.worst = after.worst.minus(spent)
						if after.worst[0] < 0 || after.worst[1] < 0 || worst.wornOut(node.tyre.age(node.tyreUsage, node.age)+laps) {
							after.worstFeasible = false
						}
						l := &link{prev: node.chain, stint: m.stintDecision(node.stints, laps, driver.id, node.tyre, level)}
						if node.pending {
							l.pit = node.pit
							l.pit.SavingLevel, l.pit.Driver = level.Level, driver.id
						}
						after.chain, after.pending, after.pit = l, false, PitDecision{}
						after.stints++
						for i, c := range m.rules.MandatoryCompounds {
							if c == node.tyre.compound {
								after.mounted |= 1 << i
							}
						}
						end := after.laps
						timedComplete := timedRace && timeCmp(float64(after.evaluation.TotalSeconds), float64(*m.dims.RaceDurationSeconds)) >= 0
						if (!timedRace && end == input.RaceLaps) || timedComplete {
							if after.pits() < fixedStops {
								continue
							}
							decision := after.decision()
							if completedReason(m, &decision) != "" {
								continue
							}
							replayed, err := replayModel(m, &decision, nil, true, false)
							if err != nil {
								return none, err
							}
							if !replayed.Feasible {
								continue
							}
							seconds := float64(replayed.Evaluation.TotalSeconds)
							if incumbent == nil || end > incumbent.laps || (end == incumbent.laps && timeCmp(seconds, incumbent.seconds) < 0) {
								incumbent = &bound{end, seconds}
							}
							if after.worstFeasible {
								safeCompleted = append(safeCompleted, after)
								slices.SortStableFunc(safeCompleted, func(l, r state) int { return compareState(&l, &r) })
								safeCompleted = safeCompleted[:min(len(safeCompleted), 8)]
							}
							completed = append(completed, after)
							slices.SortStableFunc(completed, byLapsThenTime)
							completed = completed[:min(len(completed), 8)]
							continue
						}
						if end == input.RaceLaps {
							continue
						}
						stop := after.pits()
						if max := input.EventRules.MaxPitStops; max != nil && stop >= *max {
							continue
						}
						amounts := fixed.at(stop)
						// Con las ruedas fijadas solo se prueba eso.
						options := m.tyres.next(after.tyre)
						if change := fixed.tyres(stop); change != nil {
							if !*change {
								options = []tyreOption{{choice: after.tyre}}
							} else {
								options = slices.DeleteFunc(options, func(o tyreOption) bool { return !o.change })
							}
						}
						for _, option := range options {
							firstF, lastF := m.res[0].amounts(after.tank[0], amounts[0])
							for nf := firstF; nf <= lastF; nf++ {
								f := nf * m.res[0].step
								firstV, lastV := m.res[1].amounts(after.tank[1], amounts[1])
								for nv := firstV; nv <= lastV; nv++ {
									v := nv * m.res[1].step
									work++
									if work > maxWork {
										reason = "candidate_budget_exhausted"
										break search
									}
									next := after
									_, _, _, _, seconds := m.input.PitCost.times(amount(f), amount(v), option.change)
									next.worst = next.worst.plus(pair{f, v})
									next.service(pair{f, v}, option, seconds)
									if cannotImprove(end, float64(next.evaluation.TotalSeconds), m, minimumLap, incumbent) {
										pruned++
										continue
									}
									next.pending = true
									next.pit = PitDecision{Lap: end, FuelLiters: F64(amount(f)), VEPercent: F64(amount(v)),
										Compound: option.choice.compound, TyreFitment: option.choice.fitment, ChangeTyres: option.change,
										SavingLevel: "none", ServiceMode: m.input.PitCost.ServiceMode}
									for i, w := range input.EventRules.RequiredWindows {
										if end >= w.FromLap && end <= w.ToLap {
											next.covered |= 1 << i
										}
									}
									target := frontier[end]
									dominated := false
									for i := range target {
										if !compared() {
											break search
										}
										if rule.over(&target[i], &next) {
											dominated = true
											break
										}
									}
									if dominated {
										pruned++
										continue
									}
									retained := target[:0]
									for i := range target {
										if !compared() {
											break search
										}
										if rule.over(&next, &target[i]) {
											pruned++
											retainedStates--
											retainedItems -= target[i].items()
										} else {
											retained = append(retained, target[i])
										}
									}
									clear(target[len(retained):])
									frontier[end] = retained
									items := next.items()
									// Las API públicas siempre traen plazo.
									if (deadline.millis >= 0 || timedRace) &&
										(retainedStates >= maxFrontierStates || retainedItems+items > maxFrontierDecisionItems) {
										reason = "frontier_memory_budget_exhausted"
										break search
									}
									frontier[end] = append(retained, next)
									retainedStates++
									retainedItems += items
								}
							}
						}
					}
				}
			}
		}
	}
	if cancelled(done) {
		return none, errCancelled
	}
	if !partial {
		if err := require(reason == "", "native_budget_exhausted: no se ha demostrado el óptimo"); err != nil {
			return none, err
		}
	}
	var candidates []ReplayResult
	keys := map[string]bool{}
	// La enumeración completa mantiene su política; la semilla aporta un plan
	// cuando se interrumpe.
	if reason != "" && seed != nil {
		keys[decisionKey(&seed.Decision)] = true
		candidates = append(candidates, *seed)
	}
	for _, s := range slices.Concat(completed, safeCompleted) {
		decision := s.decision()
		key := decisionKey(&decision)
		if keys[key] {
			continue
		}
		keys[key] = true
		replayed, err := replayModel(m, &decision, nil, true, true)
		if err != nil {
			return none, err
		}
		if replayed.Feasible {
			candidates = append(candidates, replayed)
		}
	}
	adverse := risk && boundCertified
	if certified != nil {
		candidates = certified
	}
	lapsOf := func(d *DecisionVector) uint32 {
		var total uint32
		for _, s := range d.Stints {
			total += s.Laps
		}
		return total
	}
	slices.SortStableFunc(candidates, func(l, r ReplayResult) int {
		if timedRace {
			if a, b := lapsOf(&l.Decision), lapsOf(&r.Decision); a != b {
				if a > b {
					return -1
				}
				return 1
			}
		}
		if c := timeCmp(float64(l.Evaluation.TotalSeconds), float64(r.Evaluation.TotalSeconds)); c != 0 {
			return c
		}
		return decisionCmp(&l.Decision, &r.Decision)
	})
	var result ResultV2
	if len(candidates) > 0 {
		best := &candidates[0]
		req, err := requirements(m, &best.Decision)
		if err != nil {
			return none, err
		}
		decision, reserve := best.Decision, best.Reserve
		result = ResultV2{Feasible: true, Expected: best.Evaluation,
			FuelStartLiters: req.Initial.FuelLiters, VEStartPercent: req.Initial.VEPercent,
			FuelRemainingLiters: reserve.Fuel.RemainingAmount, VERemainingPercent: reserve.VirtualEnergy.RemainingAmount,
			Best: &decision, Reserve: &reserve}
		for _, s := range decision.Stints {
			result.Stints = append(result.Stints, s.Laps)
		}
		for _, p := range decision.PitStops {
			result.PitStops = append(result.PitStops, PitStop{p.Lap, p.FuelLiters, p.VEPercent, p.ChangeTyres, p.ServiceMode})
		}
		resolved := map[string]any{"baseLapSeconds": m.input.BaseLapSeconds, "fuelCapacityLiters": m.input.FuelCapacityLiters,
			"veCapacityPercent": m.input.VECapacityPercent, "tyreLifeLaps": m.input.TyreLifeLaps,
			"fuelPerLapLiters": m.input.FuelPerLapLiters, "vePerLapPercent": m.input.VEPerLapPercent,
			"degradationPerLapSeconds": m.input.DegradationPerLapSeconds, "formationSeconds": m.input.Formation.Seconds,
			"pitCost": m.input.PitCost}
		if s := m.dims.InitialFuelLiters; s != nil {
			resolved["initialFuelLiters"] = *s
		}
		if s := m.dims.InitialVEPercent; s != nil {
			resolved["initialVEPercent"] = *s
		}
		result.ResolvedInputs = tree(resolved)
		for i := range candidates {
			result.Candidates = append(result.Candidates, candidates[i].Decision)
		}
	}
	for i := range candidates {
		detail, err := candidateDetail(&candidates[i], cost, worst)
		if err != nil {
			return none, err
		}
		result.CandidateDetails = append(result.CandidateDetails, detail)
	}
	result.Variants = solverVariants(result.CandidateDetails)
	if len(result.CandidateDetails) > 0 {
		worstCase := result.CandidateDetails[0].WorstCase
		result.WorstCase = &worstCase
	}
	if cancelled(done) {
		return none, errCancelled
	}
	completedSearch := reason == ""
	// Con coste por peso, enumerar desde el depósito lleno y reproducir con la
	// carga mínima no demuestra el óptimo de la carga automática.
	if completedSearch && m.fuelWeight > 0 && m.dims.InitialFuelLiters == nil {
		reason = "automatic_initial_load_optimality_not_proven"
	}
	status := NoSolution
	switch {
	case reason != "":
		status = NotProven
	case result.Feasible:
		status = Proven
	}
	outcome := solverOutcome(result, status, work, reason)
	outcome.Certificate.FixedStops = len(fixed.stops())
	outcome.Certificate.Scope = "validated_discrete_input"
	if adverse {
		outcome.Certificate.Scope = "validated_adverse_feasible_input"
	}
	proof := &SearchProof{
		Algorithm: "dominance_pruned_enumeration", Objective: "minimum_expected_time", SearchCompleted: completedSearch,
		Iterations: iterations, PrunedStates: pruned, DurationMillis: uint64(time.Since(deadline.started).Milliseconds()),
		RelativeTimeTolerance: 1e-12,
		DiscretizationDegraded: totalCmp(float64(requested.FuelLiters), float64(effective.Discretization.FuelLiters)) != 0 ||
			totalCmp(float64(requested.VEPercent), float64(effective.Discretization.VEPercent)) != 0,
		RequestedDiscretization: requested, EffectiveDiscretization: m.input.Discretization, Budget: input.Budget,
		IncumbentSeconds: outcome.CostSeconds,
	}
	if boundCertified {
		proof.Algorithm = "combined_curve_partition_bound"
	}
	if timedRace {
		proof.Objective = "maximum_completed_laps_then_minimum_expected_time"
	} else if adverse {
		proof.Objective = "minimum_expected_time_among_adverse_feasible_plans"
	}
	if status == Proven {
		gap := F64(0)
		proof.LowerBoundSeconds, proof.AbsoluteGapSeconds = outcome.CostSeconds, &gap
	}
	outcome.Certificate.Proof = proof
	return outcome, nil
}

func (m *model) fastestLap() float64 {
	fastest := math.Inf(1)
	for _, d := range m.drivers {
		fastest = min(fastest, d.base)
	}
	return fastest
}
