package strategy

import (
	"math"
	"slices"
)

// Plan de respaldo escalar (#2627): los tramos más largos que caben, cargando
// lo justo y parando a tiempo para cada ventana. Sin búsqueda ni reloj. Con
// cantidades fijadas (#2690): hacia delante los tramos con el nivel mínimo y
// máximo posible, hacia atrás lo que hay que llevar, y hacia delante la carga.

type GreedyReason string

const (
	GreedyNotScalar         GreedyReason = "not_scalar"
	GreedyResourceTooSmall  GreedyReason = "resource_too_small"
	GreedyMaxStops          GreedyReason = "max_pit_stops"
	GreedyMinStops          GreedyReason = "min_pit_stops"
	GreedyWindowUnreachable GreedyReason = "window_unreachable"
	GreedyServiceGrid       GreedyReason = "service_grid"
	// GreedyFixedAmountUnreachable lleva en Stop la primera parada fijada con la
	// que deja de haber plan.
	GreedyFixedAmountUnreachable GreedyReason = "fixed_amount_unreachable"
)

// GreedyRefusal es por qué no hay plan de respaldo.
type GreedyRefusal struct {
	Reason GreedyReason
	Stop   int
}

func (r GreedyRefusal) Code() string   { return string(r.Reason) }
func (r *GreedyRefusal) Error() string { return string(r.Reason) }

func refuse(reason GreedyReason) *GreedyRefusal { return &GreedyRefusal{Reason: reason} }

// SolveGreedyFallback da un plan viable sin prueba (`not_proven`).
func SolveGreedyFallback(input *Input) (SolverOutcome, *GreedyRefusal) {
	return SolveGreedyFallbackFixed(input, nil)
}

// SolveGreedyFallbackFixed: las paradas automáticas compensan a las fijadas.
func SolveGreedyFallbackFixed(input *Input, fixedList []FixedStop) (SolverOutcome, *GreedyRefusal) {
	var none SolverOutcome
	if RunsExtendedSearch(input) {
		return none, refuse(GreedyNotScalar)
	}
	fuel, ve, err := scalarResources(input)
	if err != nil {
		return none, refuse(GreedyServiceGrid)
	}
	fixed, invalid := newFixedPlan(fixedList, fuel, ve)
	if invalid != nil {
		return none, refuse(GreedyServiceGrid)
	}
	outcome, refusal := greedyBuild(input, fuel, ve, fixed)
	if refusal == nil || len(fixed) == 0 {
		return outcome, refusal
	}
	// ¿Es culpa de lo fijado? Sin fijar nada manda la causa de siempre.
	if _, without := greedyBuild(input, fuel, ve, nil); without != nil {
		return none, without
	}
	for _, stop := range fixed.stops() {
		if _, r := greedyBuild(input, fuel, ve, fixed.upTo(stop)); r != nil {
			return none, &GreedyRefusal{GreedyFixedAmountUnreachable, stop}
		}
	}
	return none, refusal
}

func greedyBuild(input *Input, fuel, ve resource, fixed fixedPlan) (SolverOutcome, *GreedyRefusal) {
	var none SolverOutcome
	minimum := len(fixed)
	if n := input.EventRules.MinPitStops; n != nil {
		minimum = max(minimum, *n)
	}
	if minimum >= int(input.RaceLaps) {
		return none, refuse(GreedyMinStops)
	}
	// Tramos más cortos añaden paradas: se baja el tope hasta el mínimo.
	ceiling := uint32(math.MaxUint32)
	var candidate ResultV2
	for {
		plan, refusal := greedyPlan(input, fuel, ve, ceiling, fixed)
		if refusal != nil {
			return none, refusal
		}
		if len(plan.PitStops) >= minimum {
			candidate = plan
			break
		}
		longest := uint32(1)
		if len(plan.Stints) > 0 {
			longest = slices.Max(plan.Stints)
		}
		if longest <= 1 {
			return none, refuse(GreedyMinStops)
		}
		parts := uint32(min(minimum+1, math.MaxUint32))
		even := (input.RaceLaps + parts - 1) / parts
		ceiling = min(even, longest-1)
	}
	candidate.Feasible = true
	if err := candidate.balance(fuel, ve); err != nil {
		return none, refuse(GreedyServiceGrid)
	}
	outcome := solverOutcome(candidate, NotProven, 0, "greedy_fallback_plan")
	outcome.Certificate.FixedStops = len(fixed.stops())
	return outcome, nil
}

func (r resource) top(level int64) int64 { return level + (r.capacity-level)/r.step*r.step }

func (r resource) wholeSteps(n int64) int64 { return (n + r.step - 1) / r.step * r.step }

// lapsWith son las vueltas que cubre un nivel dejando `keep`.
func (r resource) lapsWith(level, keep int64) uint32 {
	if r.perLap == 0 {
		return math.MaxUint32
	}
	return uint32(min(max((level-keep)/r.perLap, 0), math.MaxUint32))
}

// span son los niveles de la escalera de la rejilla alcanzables en un punto.
type span struct{ lo, hi int64 }

// serviced: false si lo fijado no cabe ni llegando con lo mínimo.
func (s span) serviced(r resource, fixed *int64) (span, bool) {
	if fixed == nil {
		return span{s.lo, r.top(s.lo)}, true
	}
	n := *fixed
	if s.lo+n > r.capacity {
		return s, false
	}
	excess := max(s.hi+n-r.capacity, 0)
	return span{s.lo + n, s.hi - r.wholeSteps(excess) + n}, true
}

// driven: quien llegaría bajo cero tuvo que cargar antes.
func (s span) driven(r resource, laps int64) span {
	used := laps * r.perLap
	lo := s.lo - used
	if lo < 0 {
		lo += r.wholeSteps(-lo)
	}
	return span{lo, s.hi - used}
}

func greedyCalendar(input *Input, fuel, ve resource, ceiling uint32, fixed fixedPlan) ([]uint32, *GreedyRefusal) {
	rules := &input.EventRules
	tyres := uint32(math.MaxUint32)
	if input.TyreLifeLaps.Value > 0 {
		life, err := tyreLifeLaps(input)
		if err != nil {
			return nil, refuse(GreedyServiceGrid)
		}
		tyres = life
	}
	var stints []uint32
	var age, done uint32
	met := make([]bool, len(rules.RequiredWindows))
	fuelSpan, veSpan := span{fuel.capacity, fuel.capacity}, span{ve.capacity, ve.capacity}
	for {
		remaining := input.RaceLaps - done
		// La vida tiene que durar también los tramos que siguen sin cambio.
		keptAhead := uint32(0)
		for stop := len(stints); stop < len(fixed) && fixed.keepsTyres(stop); stop++ {
			keptAhead++
		}
		left := tyres - min(tyres, age)
		longest := min(left-min(left, keptAhead), ceiling)
		fuelAfter, veAfter := fuelSpan, veSpan
		if done > 0 {
			stop := len(stints) - 1
			fixedFuel, fixedVE := fixed.at(stop)
			var okFuel, okVE bool
			fuelAfter, okFuel = fuelSpan.serviced(fuel, fixedFuel)
			veAfter, okVE = veSpan.serviced(ve, fixedVE)
			if !okFuel || !okVE {
				return nil, &GreedyRefusal{GreedyFixedAmountUnreachable, stop}
			}
		}
		reach := min(longest, fuel.lapsWith(fuelAfter.hi, 0), ve.lapsWith(veAfter.hi, 0))
		reachFinal := min(longest, fuel.lapsWith(fuelAfter.hi, fuel.reserve), ve.lapsWith(veAfter.hi, ve.reserve))
		deadline, pending := uint32(math.MaxUint32), false
		for i, w := range rules.RequiredWindows {
			if !met[i] {
				deadline, pending = min(deadline, w.ToLap), true
			}
		}
		length, last := remaining, true
		if pending || remaining > reachFinal {
			if reach == 0 {
				return nil, refuse(GreedyResourceTooSmall)
			}
			stop := input.RaceLaps - 1
			if reach < stop-min(stop, done) {
				stop = done + reach
			}
			if pending {
				if deadline <= done {
					return nil, refuse(GreedyWindowUnreachable)
				}
				stop = min(stop, deadline)
			}
			if stop <= done {
				return nil, refuse(GreedyResourceTooSmall)
			}
			length, last = stop-done, false
		}
		if fixed.keepsTyres(len(stints)) {
			age += length
		} else {
			age = 0
		}
		stints = append(stints, length)
		done += length
		if last {
			return stints, nil
		}
		if n := rules.MaxPitStops; n != nil && len(stints) > *n {
			return nil, refuse(GreedyMaxStops)
		}
		for i, w := range rules.RequiredWindows {
			if done >= w.FromLap && done <= w.ToLap {
				met[i] = true
			}
		}
		fuelSpan = fuelAfter.driven(fuel, int64(length))
		veSpan = veAfter.driven(ve, int64(length))
	}
}

// needs: nivel que hay que llevar al empezar cada tramo.
func needs(r resource, stints []uint32, fixed func(int) *int64) []int64 {
	out := make([]int64, len(stints))
	arrival := r.reserve
	for i := len(stints) - 1; i >= 0; i-- {
		out[i] = int64(stints[i])*r.perLap + arrival
		if i > 0 {
			arrival = 0
			if n := fixed(i - 1); n != nil {
				arrival = max(out[i]-*n, 0)
			}
		}
	}
	return out
}

// service es la carga de una parada: lo justo en la rejilla, o lo fijado.
func service(r resource, level, needed int64, fixed *int64) (int64, *GreedyRefusal) {
	if fixed != nil {
		if level+*fixed > r.capacity || level+*fixed < needed {
			return 0, refuse(GreedyServiceGrid)
		}
		return *fixed, nil
	}
	if r.perLap == 0 || needed <= level {
		return 0, nil
	}
	n := r.wholeSteps(needed - level)
	if level+n > r.capacity {
		return 0, refuse(GreedyServiceGrid)
	}
	return n, nil
}

func greedyPlan(input *Input, fuel, ve resource, ceiling uint32, fixed fixedPlan) (ResultV2, *GreedyRefusal) {
	var result ResultV2
	stints, refusal := greedyCalendar(input, fuel, ve, ceiling, fixed)
	if refusal != nil {
		return result, refusal
	}
	fuelNeeds := needs(fuel, stints, func(i int) *int64 { n, _ := fixed.at(i); return n })
	veNeeds := needs(ve, stints, func(i int) *int64 { _, n := fixed.at(i); return n })
	fuelLevel, veLevel := fuel.capacity, ve.capacity
	var done, age uint32
	serviceSeconds := 0.0
	base, degradation := float64(input.BaseLapSeconds.Value), float64(input.DegradationPerLapSeconds.Value)
	e := &result.Expected
	for i, length := range stints {
		count := int64(length)
		if i > 0 {
			fixedFuel, fixedVE := fixed.at(i - 1)
			f, refusal := service(fuel, fuelLevel, fuelNeeds[i], fixedFuel)
			if refusal != nil {
				return result, refusal
			}
			v, refusal := service(ve, veLevel, veNeeds[i], fixedVE)
			if refusal != nil {
				return result, refusal
			}
			change := !fixed.keepsTyres(i - 1)
			if change {
				age = 0
			} else {
				age += stints[i-1]
			}
			result.PitStops = append(result.PitStops, PitStop{done, F64(amount(f)), F64(amount(v)), change, input.PitCost.ServiceMode})
			_, _, _, _, seconds := input.PitCost.times(amount(f), amount(v), change)
			serviceSeconds += seconds
			fuelLevel += f
			veLevel += v
		}
		fuelLevel -= count * fuel.perLap
		veLevel -= count * ve.perLap
		result.Stints = append(result.Stints, length)
		done += length
		laps := float64(length)
		e.GreenSeconds += F64(laps * base)
		e.DegradationSeconds += F64(float64(degradation*laps) * (laps - 1) / 2)
		if age > 0 {
			e.DegradationSeconds += F64(float64(degradation*laps) * float64(age))
		}
	}
	e.PitSeconds = F64(serviceSeconds)
	e.FormationSeconds = input.Formation.Seconds.Value
	e.TotalSeconds = e.GreenSeconds + e.DegradationSeconds + e.PitSeconds + e.FormationSeconds
	return result, nil
}
