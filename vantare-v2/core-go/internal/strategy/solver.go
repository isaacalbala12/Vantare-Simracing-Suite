package strategy

import (
	"cmp"
	"context"
	"errors"
	"math"
	"slices"
	"time"
)

// Política p95 de Go: engorda los pasos de servicio en potencias de dos.
func effectiveInput(input *Input) (Input, Discretization) {
	requested := input.Discretization
	if requested.FuelLiters == 0 {
		requested.FuelLiters = 1
	}
	if requested.VEPercent == 0 {
		requested.VEPercent = 1
	}
	levels := float64(min(max(input.Budget.P95Millis, 4), 200))
	coarsen := func(capacityValue, stepValue F64) F64 {
		capacity, step := float64(capacityValue), float64(stepValue)
		if capacity <= 0 || step <= 0 || !finite(capacity) || !finite(step) {
			return stepValue
		}
		for math.Floor(capacity/step)+1 > levels {
			step *= 2
			if step >= capacity {
				return capacityValue
			}
		}
		return F64(step)
	}
	changed := *input
	changed.Discretization = Discretization{
		FuelLiters: coarsen(input.FuelCapacityLiters.Value, requested.FuelLiters),
		VEPercent:  coarsen(input.VECapacityPercent.Value, requested.VEPercent),
	}
	return changed, requested
}

// ManualServiceGrid son los pasos escalares tras el presupuesto y el redondeo
// a unidades; un recurso inactivo da cero.
func ManualServiceGrid(input *Input) (Discretization, error) {
	effective, _ := effectiveInput(input)
	step := func(capacity, perLap, requested F64) (F64, error) {
		r, err := newResource(float64(capacity), float64(perLap), float64(requested), nil, input.RaceLaps)
		if err != nil || r.capacity == 0 {
			return 0, err
		}
		return F64(amount(r.step)), nil
	}
	var out Discretization
	var err error
	if out.FuelLiters, err = step(effective.FuelCapacityLiters.Value, effective.FuelPerLapLiters.Value, effective.Discretization.FuelLiters); err != nil {
		return out, err
	}
	out.VEPercent, err = step(effective.VECapacityPercent.Value, effective.VEPerLapPercent.Value, effective.Discretization.VEPercent)
	return out, err
}

// RunsExtendedSearch dice si SolveV2 ya usa la búsqueda extendida.
func RunsExtendedSearch(input *Input) bool {
	effective, requested := effectiveInput(input)
	return needsExtended(input) ||
		totalCmp(float64(effective.Discretization.FuelLiters), float64(requested.FuelLiters)) != 0 ||
		totalCmp(float64(effective.Discretization.VEPercent), float64(requested.VEPercent)) != 0
}

// SolveV2Fixed respeta lo fijado a mano por parada: solo se prueba lo fijado y
// un plan solo vale con todas las paradas fijadas.
func SolveV2Fixed(ctx context.Context, input *Input, fixed []FixedStop) (SolverOutcome, error) {
	return solveInternal(ctx, input, fixed, true, int64(min(input.Budget.P95Millis, math.MaxInt64)))
}

// La cancelación manda al entrar y al publicar, también en los atajos.
func solveInternal(ctx context.Context, input *Input, fixed []FixedStop, partial bool, deadlineMillis int64) (SolverOutcome, error) {
	if cancelled(ctx.Done()) {
		return SolverOutcome{}, errCancelled
	}
	var outcome SolverOutcome
	var err error
	if RunsExtendedSearch(input) {
		outcome, err = solveExtended(ctx, input, fixed, partial, deadlineMillis)
	} else {
		outcome, err = solveScalar(ctx.Done(), input, fixed, partial, deadlineMillis)
	}
	if err != nil {
		return SolverOutcome{}, err
	}
	if cancelled(ctx.Done()) {
		return SolverOutcome{}, errCancelled
	}
	return outcome, nil
}

// scalarStep es una parada y el tramo que la precede. prev es su posición en la
// lista de pasos; la 0 es la salida.
type scalarStep struct {
	load        pair
	count, lap  uint32
	prev        int32
	changeTyres bool
}

// scalarNode guarda solo los sumandos que la escalar mueve. Sin punteros: el
// recolector no recorre la frontera.
type scalarNode struct {
	green, degradation, pit, total F64
	tank                           pair
	stops                          int
	windows, age                   uint32
	path                           int32
}

// La clave lleva todo lo que decide el futuro de un plan, también la edad de
// las ruedas. Las ventanas no hacen falta: a una vuelta solo llegan planes con
// las que ya se cerraron o la contienen, que son las mismas para todos.
type scalarKey struct {
	tank       pair
	stops, age uint32
}

func (n *scalarNode) key() scalarKey { return scalarKey{n.tank, uint32(n.stops), n.age} }

// lapNodes son los planes que llegan a una vuelta. Se reciclan al pasarla.
type lapNodes struct {
	index map[scalarKey]int
	nodes []scalarNode
}

func compareKeys(a, b scalarKey) int {
	return cmp.Or(cmp.Compare(a.tank[0], b.tank[0]), cmp.Compare(a.tank[1], b.tank[1]), cmp.Compare(a.stops, b.stops),
		cmp.Compare(a.age, b.age))
}

// roomy hace sitio para uno más doblando: append crece de cuarto en cuarto y en
// una lista larga reserva el doble en total.
func roomy[T any](list []T) []T {
	if len(list) < cap(list) {
		return list
	}
	return slices.Grow(list, max(len(list), 16))
}

type scalarSteps []scalarStep

// compare compara parada a parada dos planes con las mismas paradas.
func (s scalarSteps) compare(a, b int32) int {
	if a == b {
		return 0
	}
	l, r := &s[a], &s[b]
	return cmp.Or(s.compare(l.prev, r.prev), cmp.Compare(l.lap, r.lap), cmp.Compare(l.load[0], r.load[0]), cmp.Compare(l.load[1], r.load[1]))
}

// compareNodes: tiempo con tolerancia, menos paradas y paradas más tempranas.
func (s scalarSteps) compareNodes(l, r *scalarNode) int {
	a, b := float64(l.total), float64(r.total)
	tolerance := float64(max(math.Abs(a), math.Abs(b), 1) * 1e-12)
	if delta := a - b; math.Abs(delta) > tolerance {
		return totalCmp(delta, 0)
	}
	if l.stops != r.stops {
		return cmp.Compare(l.stops, r.stops)
	}
	return s.compare(l.path, r.path)
}

func scalarResources(input *Input) (res resources, err error) {
	res[0], err = newResource(float64(input.FuelCapacityLiters.Value), float64(input.FuelPerLapLiters.Value),
		float64(input.Discretization.FuelLiters), input.FuelReserve, input.RaceLaps)
	if err != nil {
		return
	}
	res[1], err = newResource(float64(input.VECapacityPercent.Value), float64(input.VEPerLapPercent.Value),
		float64(input.Discretization.VEPercent), input.VirtualEnergyReserve, input.RaceLaps)
	return
}

func tyreLifeLaps(input *Input) (uint32, error) {
	life, err := units(float64(input.TyreLifeLaps.Value))
	return uint32(min(life/1_000_000, math.MaxUint32)), err
}

const exhausted = "native_budget_exhausted: no se ha demostrado el óptimo"
const overdue = "native_deadline_exceeded: no se ha demostrado el óptimo"

func solveScalar(done <-chan struct{}, input *Input, fixedList []FixedStop, partial bool, deadlineMillis int64) (SolverOutcome, error) {
	var none SolverOutcome
	if err := input.Validate(); err != nil {
		return none, err
	}
	res, err := scalarResources(input)
	if err != nil {
		return none, err
	}
	fixed, invalid := newFixedPlan(fixedList, &res)
	if invalid != nil {
		return none, invalid
	}
	// El atajo de una sola decisión no sabe de cantidades fijadas.
	if len(fixed) == 0 {
		result, ok, err := singleFuelDecision(done, input, &res, deadlineMillis)
		if err != nil {
			if partial && err.Error() == overdue {
				return solverOutcome(ResultV2{}, NotProven, 0, "deadline_exceeded"), nil
			}
			return none, err
		}
		if ok {
			status := NoSolution
			if result.Feasible {
				status = Proven
			}
			return solverOutcome(result, status, 0, ""), nil
		}
	}
	maxWork, maxIterations := 250_000, 1_000_000
	if n := input.Budget.MaxCandidates; n != 0 {
		maxWork = min(n, 1_000_000)
	}
	if n := input.Budget.MaxIterations; n != 0 {
		maxIterations = min(n, 1_000_000)
	}
	deadline := limit{time.Now(), deadlineMillis}
	work, iterations := 0, 0
	frontier := make([]*lapNodes, input.RaceLaps+1)
	frontier[0] = &lapNodes{nodes: []scalarNode{{tank: res.capacity()}}}
	var spare []*lapNodes
	var best *scalarNode
	var bestLast uint32
	reason := ""
	rules := &input.EventRules
	perLap, reserve := res.perLap(), res.reserve()
	base, degradation := float64(input.BaseLapSeconds.Value), float64(input.DegradationPerLapSeconds.Value)
	allWindows := uint32(1)<<len(rules.RequiredWindows) - 1
	steps := make(scalarSteps, 1, 1024)
	// stop detiene la búsqueda con el motivo: parcial, o error.
	stop := func(why, message string) error {
		if partial {
			reason = why
			return nil
		}
		return errors.New(message)
	}
search:
	for lap := uint32(0); lap < input.RaceLaps; lap++ {
		current := frontier[lap]
		if current == nil {
			continue
		}
		frontier[lap] = nil
		// Ya no llega nadie a esta vuelta: se recorre en el orden de la clave.
		slices.SortFunc(current.nodes, func(a, b scalarNode) int { return compareKeys(a.key(), b.key()) })
		for i := range current.nodes {
			node := &current.nodes[i]
			remaining := input.RaceLaps - lap
			most := min(res[0].maxLaps(node.tank[0], remaining), res[1].maxLaps(node.tank[1], remaining))
			if input.TyreLifeLaps.Value > 0 {
				// A las ruedas les queda su vida menos lo ya rodado.
				life, err := tyreLifeLaps(input)
				if err != nil {
					return none, err
				}
				most = min(most, life-min(life, node.age))
			}
			for count := uint32(1); count <= most; count++ {
				work++
				if work > maxWork || iterations > maxIterations {
					if err := stop("candidate_budget_exhausted", exhausted); err != nil {
						return none, err
					}
					break search
				}
				if cancelled(done) {
					return none, errCancelled
				}
				if deadline.exceeded() {
					if err := stop("deadline_exceeded", overdue); err != nil {
						return none, err
					}
					break search
				}
				end := lap + count
				after := *node
				after.tank = after.tank.minus(perLap.times(int64(count)))
				after.green += F64(float64(count) * base)
				after.degradation = tyreWear(after.degradation, degradation, count, node.age)
				after.total = after.green + after.degradation + after.pit + input.Formation.Seconds.Value
				if !finite(float64(after.total)) {
					return none, errors.New("overflow: tiempo total")
				}
				if end == input.RaceLaps {
					stops := after.stops
					if !reserve.fits(after.tank) || stops < len(fixed) || after.windows != allWindows ||
						(rules.MinPitStops != nil && stops < *rules.MinPitStops) || (rules.MaxPitStops != nil && stops > *rules.MaxPitStops) {
						continue
					}
					if best == nil || steps.compareNodes(&after, best) < 0 {
						kept := after
						best, bestLast = &kept, count
					}
					continue
				}
				if rules.MaxPitStops != nil && after.stops >= *rules.MaxPitStops {
					continue
				}
				missed := false
				for i, w := range rules.RequiredWindows {
					if end >= w.FromLap && end <= w.ToLap {
						after.windows |= 1 << i
					}
					missed = missed || (end > w.ToLap && after.windows&(1<<i) == 0)
				}
				if missed {
					continue
				}
				// Lo fijado depende del número de parada, que ya está en la clave.
				index := after.stops
				amounts := fixed.at(index)
				// El cálculo escalar monta ruedas nuevas salvo que esté fijado.
				change := !fixed.keepsTyres(index)
				firstF, lastF := res[0].amounts(after.tank[0], amounts[0])
				for nf := firstF; nf <= lastF; nf++ {
					f := nf * res[0].step
					firstV, lastV := res[1].amounts(after.tank[1], amounts[1])
					for nv := firstV; nv <= lastV; nv++ {
						v := nv * res[1].step
						work++
						if work > maxWork {
							if err := stop("candidate_budget_exhausted", exhausted); err != nil {
								return none, err
							}
							break search
						}
						if work%256 == 0 {
							if cancelled(done) {
								return none, errCancelled
							}
							if deadline.exceeded() {
								if err := stop("deadline_exceeded", overdue); err != nil {
									return none, err
								}
								break search
							}
						}
						next := after
						load := pair{f, v}
						next.tank = next.tank.plus(load)
						next.age = 0
						if !change {
							next.age = node.age + count
						}
						next.stops++
						_, _, _, _, stopped := input.PitCost.times(amount(f), amount(v), change)
						seconds := F64(stopped)
						next.pit += seconds
						next.total += seconds
						// Parada de prueba: solo se queda si el plan entra en la frontera.
						tried := len(steps)
						steps = append(roomy(steps), scalarStep{load, count, end, node.path, change})
						next.path = int32(tried)
						target := frontier[end]
						if target == nil {
							if n := len(spare); n > 0 {
								target, spare = spare[n-1], spare[:n-1]
							} else {
								target = &lapNodes{index: map[scalarKey]int{}}
							}
							frontier[end] = target
						}
						iterations++
						k := next.key()
						at, ok := target.index[k]
						if ok {
							// El plan que sale era el único con su última parada.
							if old := &target.nodes[at]; steps.compareNodes(&next, old) < 0 {
								steps[old.path], next.path = steps[tried], old.path
								*old = next
							}
							steps = steps[:tried]
							continue
						}
						target.index[k] = len(target.nodes)
						target.nodes = append(roomy(target.nodes), next)
					}
				}
			}
		}
		if current.index != nil {
			clear(current.index)
			current.nodes = current.nodes[:0]
			spare = append(spare, current)
		}
	}
	var result ResultV2
	if best != nil {
		result = best.result(input, steps, bestLast)
		if err := result.balance(&res); err != nil {
			return none, err
		}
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
	return outcome, nil
}

func (n *scalarNode) result(input *Input, steps scalarSteps, last uint32) ResultV2 {
	expected := Evaluation{TotalSeconds: n.total, GreenSeconds: n.green, DegradationSeconds: n.degradation,
		PitSeconds: n.pit, FormationSeconds: input.Formation.Seconds.Value}
	out := ResultV2{Feasible: true, Expected: expected,
		Stints: make([]uint32, n.stops+1), PitStops: make([]PitStop, n.stops)}
	out.Stints[n.stops] = last
	for i, at := n.stops-1, n.path; at != 0; i-- {
		s := &steps[at]
		out.Stints[i] = s.count
		out.PitStops[i] = PitStop{s.lap, F64(amount(s.load[0])), F64(amount(s.load[1])), s.changeTyres, input.PitCost.ServiceMode}
		at = s.prev
	}
	return out
}

// balance calcula la salida mínima y lo que queda al final.
func (r *ResultV2) balance(res *resources) error {
	used, service := make([]pair, len(r.Stints)), make([]pair, len(r.PitStops))
	for i, laps := range r.Stints {
		used[i] = res.perLap().times(int64(laps))
	}
	var err error
	for i, p := range r.PitStops {
		if service[i], err = unitsOf(p.FuelLiters, p.VEPercent); err != nil {
			return err
		}
	}
	start, left := minimumLoad(used, service, res.reserve())
	r.FuelStartLiters, r.VEStartPercent = F64(amount(start[0])), F64(amount(start[1]))
	r.FuelRemainingLiters, r.VERemainingPercent = F64(amount(left[0])), F64(amount(left[1]))
	return nil
}

// singleFuelDecision es el atajo exacto de Go: abrir otro tramo cuesta más
// tránsito que el máximo servicio que podría evitar.
func singleFuelDecision(done <-chan struct{}, input *Input, res *resources, deadlineMillis int64) (ResultV2, bool, error) {
	var none ResultV2
	rules, fuel := &input.EventRules, &res[0]
	if fuel.capacity == 0 || res[1].capacity != 0 || input.DegradationPerLapSeconds.Value != 0 || input.PitCost.TyreSeconds.Value != 0 ||
		rules.MinPitStops != nil || rules.MaxPitStops != nil || len(rules.RequiredWindows) > 0 ||
		float64(input.PitCost.TransitSeconds.Value) <= float64(input.FuelCapacityLiters.Value)/float64(input.PitCost.RefuelRateLPerS.Value) {
		return none, false, nil
	}
	maximum := fuel.capacity / fuel.perLap
	if input.TyreLifeLaps.Value > 0 {
		life, err := units(float64(input.TyreLifeLaps.Value))
		if err != nil {
			return none, false, err
		}
		maximum = min(maximum, life/1_000_000)
	}
	finalMaximum := min(maximum, (fuel.capacity-fuel.reserve)/fuel.perLap)
	if maximum < 1 || finalMaximum < 1 || fuel.reserve > fuel.capacity {
		return none, true, nil
	}
	race := int64(input.RaceLaps)
	stints := int64(1)
	if race > finalMaximum {
		stints = 1 + (race-finalMaximum+maximum-1)/maximum
	}
	if stints > race {
		return none, true, nil
	}
	remaining := race
	level := min(race*fuel.perLap+fuel.reserve, fuel.capacity)
	result := ResultV2{Feasible: true}
	var lap uint32
	deadline := limit{time.Now(), deadlineMillis}
	for index := int64(0); index < stints; index++ {
		if cancelled(done) {
			return none, false, errCancelled
		}
		if deadline.exceeded() {
			return none, false, errors.New(overdue)
		}
		after := stints - index - 1
		maximumAfter := int64(0)
		if after > 0 {
			maximumAfter = finalMaximum + (after-1)*maximum
		}
		count := max(remaining-maximumAfter, 1)
		allowed := maximum
		if after == 0 {
			allowed = finalMaximum
		}
		if count > allowed {
			return none, false, nil
		}
		result.Stints = append(result.Stints, uint32(count))
		level -= count * fuel.perLap
		remaining -= count
		lap += uint32(count)
		if after == 0 {
			continue
		}
		followingAfter := after - 1
		followingMaximum := int64(0)
		if followingAfter > 0 {
			followingMaximum = finalMaximum + (followingAfter-1)*maximum
		}
		required := max(remaining-followingMaximum, 1) * fuel.perLap
		if after == 1 {
			required += fuel.reserve
		}
		quantity := (max(required-level, 0) + fuel.step - 1) / fuel.step * fuel.step
		if quantity > fuel.capacity-level {
			return none, false, nil
		}
		level += quantity
		result.PitStops = append(result.PitStops, PitStop{Lap: lap, FuelLiters: F64(amount(quantity)), ChangeTyres: true, ServiceMode: input.PitCost.ServiceMode})
		_, _, _, _, seconds := input.PitCost.times(amount(quantity), 0, true)
		result.Expected.PitSeconds += F64(seconds)
	}
	e := &result.Expected
	e.GreenSeconds = F64(float64(input.RaceLaps) * float64(input.BaseLapSeconds.Value))
	e.FormationSeconds = input.Formation.Seconds.Value
	e.TotalSeconds = e.GreenSeconds + e.PitSeconds + e.FormationSeconds
	if !finite(float64(e.TotalSeconds)) {
		return none, false, errors.New("overflow: tiempo total")
	}
	err := result.balance(res)
	return result, true, err
}
