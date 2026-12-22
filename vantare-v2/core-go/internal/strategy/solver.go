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

// SolveV2 lleva el certificado del modelo y el coste visible.
func SolveV2(input *Input) (SolverOutcome, error) {
	return SolveV2Fixed(context.Background(), input, nil)
}

// SolveV2Cancellable devuelve el mejor plan completo cuando vence el
// presupuesto; cancelar o una entrada no válida no publican nada.
func SolveV2Cancellable(ctx context.Context, input *Input) (SolverOutcome, error) {
	return SolveV2Fixed(ctx, input, nil)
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

type scalarStep struct {
	prev        *scalarStep
	fuel, ve    int64
	count, lap  uint32
	changeTyres bool
}

// scalarNode guarda solo los sumandos que la escalar mueve: pesa poco.
type scalarNode struct {
	path                           *scalarStep
	green, degradation, pit, total F64
	fuel, ve                       int64
	stops                          int
	age                            uint32
	windows                        uint16
}

// La clave lleva todo lo que decide el futuro de un plan, también la edad de
// las ruedas.
type scalarKey struct {
	fuel, ve int64
	stops    int
	windows  uint16
	age      uint32
}

func (n *scalarNode) key() scalarKey {
	return scalarKey{n.fuel, n.ve, n.stops, n.windows, n.age}
}

// lapNodes son los planes que llegan a una vuelta. Se reciclan al pasarla.
type lapNodes struct {
	index map[scalarKey]int
	nodes []scalarNode
}

func compareKeys(a, b scalarKey) int {
	return cmp.Or(cmp.Compare(a.fuel, b.fuel), cmp.Compare(a.ve, b.ve), cmp.Compare(a.stops, b.stops),
		cmp.Compare(a.windows, b.windows), cmp.Compare(a.age, b.age))
}

// comparePaths compara parada a parada dos planes con las mismas paradas.
func comparePaths(a, b *scalarStep) int {
	if a == b {
		return 0
	}
	return cmp.Or(comparePaths(a.prev, b.prev), cmp.Compare(a.lap, b.lap), cmp.Compare(a.fuel, b.fuel), cmp.Compare(a.ve, b.ve))
}

// compareScalar: tiempo con tolerancia, menos paradas y paradas más tempranas.
func compareScalar(l, r *scalarNode) int {
	a, b := float64(l.total), float64(r.total)
	tolerance := float64(max(math.Abs(a), math.Abs(b), 1) * 1e-12)
	if delta := a - b; math.Abs(delta) > tolerance {
		return totalCmp(delta, 0)
	}
	return cmp.Or(cmp.Compare(l.stops, r.stops), comparePaths(l.path, r.path))
}

// pitSeconds: sin cambio de ruedas no se paga su servicio.
func pitSeconds(input *Input, fuel, ve int64, changeTyres bool) float64 {
	p := &input.PitCost
	f := amount(fuel) / float64(p.RefuelRateLPerS.Value)
	v := amount(ve) / float64(p.VERatePPerS.Value)
	tyres := 0.0
	if changeTyres {
		tyres = float64(p.TyreSeconds.Value)
	}
	if p.ServiceMode == "parallel" {
		return float64(p.TransitSeconds.Value) + max(f, v, tyres)
	}
	return float64(p.TransitSeconds.Value) + (f + v + tyres)
}

func scalarResources(input *Input) (fuel, ve resource, err error) {
	fuel, err = newResource(float64(input.FuelCapacityLiters.Value), float64(input.FuelPerLapLiters.Value),
		float64(input.Discretization.FuelLiters), input.FuelReserve, input.RaceLaps)
	if err != nil {
		return
	}
	ve, err = newResource(float64(input.VECapacityPercent.Value), float64(input.VEPerLapPercent.Value),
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
	fuel, ve, err := scalarResources(input)
	if err != nil {
		return none, err
	}
	fixed, invalid := newFixedPlan(fixedList, fuel, ve)
	if invalid != nil {
		return none, invalid
	}
	// El atajo de una sola decisión no sabe de cantidades fijadas.
	if len(fixed) == 0 {
		result, ok, err := singleFuelDecision(done, input, fuel, ve, deadlineMillis)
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
	frontier[0] = &lapNodes{nodes: []scalarNode{{fuel: fuel.capacity, ve: ve.capacity}}}
	var spare []*lapNodes
	var best *scalarNode
	var bestLast uint32
	reason := ""
	rules := &input.EventRules
	base, degradation := float64(input.BaseLapSeconds.Value), float64(input.DegradationPerLapSeconds.Value)
	allWindows := uint32(1)<<len(rules.RequiredWindows) - 1
	// Parada de prueba: solo se copia si el plan se queda en la frontera.
	probe := &scalarStep{}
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
			most := min(fuel.maxLaps(node.fuel, remaining), ve.maxLaps(node.ve, remaining))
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
				after.fuel -= int64(count) * fuel.perLap
				after.ve -= int64(count) * ve.perLap
				laps := float64(count)
				after.green += F64(laps * base)
				after.degradation += F64(float64(degradation*laps) * float64(count-1) / 2)
				if node.age > 0 {
					// Ruedas sin cambiar: cada vuelta pierde además por su edad.
					after.degradation += F64(float64(degradation*laps) * float64(node.age))
				}
				after.total = after.green + after.degradation + after.pit + input.Formation.Seconds.Value
				if !finite(float64(after.total)) {
					return none, errors.New("overflow: tiempo total")
				}
				if end == input.RaceLaps {
					stops := after.stops
					if after.fuel < fuel.reserve || after.ve < ve.reserve || stops < len(fixed) || uint32(after.windows) != allWindows ||
						(rules.MinPitStops != nil && stops < *rules.MinPitStops) || (rules.MaxPitStops != nil && stops > *rules.MaxPitStops) {
						continue
					}
					if best == nil || compareScalar(&after, best) < 0 {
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
				fixedFuel, fixedVE := fixed.at(index)
				// El cálculo escalar monta ruedas nuevas salvo que esté fijado.
				change := !fixed.keepsTyres(index)
				firstF, lastF := fuel.amounts(after.fuel, fixedFuel)
				for nf := firstF; nf <= lastF; nf++ {
					f := nf * fuel.step
					firstV, lastV := ve.amounts(after.ve, fixedVE)
					for nv := firstV; nv <= lastV; nv++ {
						v := nv * ve.step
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
						next.fuel += f
						next.ve += v
						next.age = 0
						if !change {
							next.age = node.age + count
						}
						next.stops++
						seconds := F64(pitSeconds(input, f, v, change))
						next.pit += seconds
						next.total += seconds
						*probe = scalarStep{node.path, f, v, count, end, change}
						next.path = probe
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
						if ok && compareScalar(&next, &target.nodes[at]) >= 0 {
							continue
						}
						step := *probe
						next.path = &step
						if ok {
							target.nodes[at] = next
						} else {
							target.index[k] = len(target.nodes)
							target.nodes = append(target.nodes, next)
						}
					}
				}
			}
		}
		if current.index != nil {
			clear(current.index)
			clear(current.nodes)
			current.nodes = current.nodes[:0]
			spare = append(spare, current)
		}
	}
	var result ResultV2
	if best != nil {
		result = best.result(input, bestLast)
		if err := result.balance(fuel, ve); err != nil {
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

func (n *scalarNode) result(input *Input, last uint32) ResultV2 {
	expected := Evaluation{TotalSeconds: n.total, GreenSeconds: n.green, DegradationSeconds: n.degradation,
		PitSeconds: n.pit, FormationSeconds: input.Formation.Seconds.Value}
	out := ResultV2{Feasible: true, Expected: expected,
		Stints: make([]uint32, n.stops+1), PitStops: make([]PitStop, n.stops)}
	out.Stints[n.stops] = last
	for i, s := n.stops-1, n.path; s != nil; i, s = i-1, s.prev {
		out.Stints[i] = s.count
		out.PitStops[i] = PitStop{s.lap, F64(amount(s.fuel)), F64(amount(s.ve)), s.changeTyres, input.PitCost.ServiceMode}
	}
	return out
}

// balance calcula la salida mínima y lo que queda al final.
func (r *ResultV2) balance(fuel, ve resource) error {
	for _, isFuel := range []bool{true, false} {
		res := ve
		if isFuel {
			res = fuel
		}
		var used, serviced, start int64
		for i, count := range r.Stints {
			used += int64(count) * res.perLap
			start = max(start, used-serviced)
			if i < len(r.PitStops) {
				value := r.PitStops[i].VEPercent
				if isFuel {
					value = r.PitStops[i].FuelLiters
				}
				n, err := units(float64(value))
				if err != nil {
					return err
				}
				serviced += n
			}
		}
		start = max(start, used+res.reserve-serviced)
		first, rest := F64(amount(start)), F64(amount(start+serviced-used))
		if isFuel {
			r.FuelStartLiters, r.FuelRemainingLiters = first, rest
		} else {
			r.VEStartPercent, r.VERemainingPercent = first, rest
		}
	}
	return nil
}

// singleFuelDecision es el atajo exacto de Go: abrir otro tramo cuesta más
// tránsito que el máximo servicio que podría evitar.
func singleFuelDecision(done <-chan struct{}, input *Input, fuel, ve resource, deadlineMillis int64) (ResultV2, bool, error) {
	var none ResultV2
	rules := &input.EventRules
	if fuel.capacity == 0 || ve.capacity != 0 || input.DegradationPerLapSeconds.Value != 0 || input.PitCost.TyreSeconds.Value != 0 ||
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
		result.Expected.PitSeconds += F64(pitSeconds(input, quantity, 0, true))
	}
	e := &result.Expected
	e.GreenSeconds = F64(float64(input.RaceLaps) * float64(input.BaseLapSeconds.Value))
	e.FormationSeconds = input.Formation.Seconds.Value
	e.TotalSeconds = e.GreenSeconds + e.PitSeconds + e.FormationSeconds
	if !finite(float64(e.TotalSeconds)) {
		return none, false, errors.New("overflow: tiempo total")
	}
	err := result.balance(fuel, ve)
	return result, true, err
}
