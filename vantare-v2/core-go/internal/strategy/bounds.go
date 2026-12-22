package strategy

import "math"

// Límites de lo que se puede fijar en cada parada (#2692, #2709): con el
// calendario fijo, combustible y energía son independientes. Las ruedas van
// aparte (#2743): solo cuentan las vueltas desde el último cambio.

type AmountRange struct{ Min, Max float64 }

type FixedProblemKind string

const (
	BelowMin FixedProblemKind = "BelowMin"
	AboveMax FixedProblemKind = "AboveMax"
	NoRange  FixedProblemKind = "NoRange"
)

// FixedProblem. FailLap (solo BelowMin) es la primera vuelta que no se completa
// en el mejor caso; nil si se llega a meta sin la reserva.
type FixedProblem struct {
	Kind    FixedProblemKind
	FailLap *uint32
}

// ResourceBounds: nil cuando no se llega o ninguna cantidad vale.
type ResourceBounds struct {
	Arrival *AmountRange
	Service *AmountRange
	Problem *FixedProblem
}

type StopBounds struct{ Fuel, VE ResourceBounds }

// TyreBounds: LifeLaps nil es sin límite.
type TyreBounds struct {
	LifeLaps    *uint32
	ArrivalLaps uint32
	KeptLaps    uint32
	BeyondLife  bool
}

func saturatingAdd(a, b uint32) uint32 {
	if a > math.MaxUint32-b {
		return math.MaxUint32
	}
	return a + b
}

func stopTyres(input *Input, stints []uint32, fixed []FixedStop) ([]TyreBounds, error) {
	var life *uint32
	if input.TyreLifeLaps.Value > 0 {
		n, err := tyreLifeLaps(input)
		if err != nil {
			return nil, err
		}
		life = &n
	}
	var age uint32
	out := []TyreBounds{}
	for stop := 0; stop+1 < len(stints); stop++ {
		keeps := stop < len(fixed) && fixed[stop].ChangeTyres != nil && !*fixed[stop].ChangeTyres
		arrival := saturatingAdd(age, stints[stop])
		kept := saturatingAdd(arrival, stints[stop+1])
		age = 0
		if keeps {
			age = arrival
		}
		out = append(out, TyreBounds{life, arrival, kept, keeps && life != nil && kept > *life})
	}
	return out, nil
}

func stopBounds(input *Input, stints []uint32, fixed []FixedStop) ([]StopBounds, error) {
	fuel, ve, err := scalarResources(input)
	if err != nil {
		return nil, err
	}
	plan, invalid := newFixedPlan(fixed, fuel, ve)
	if invalid != nil {
		return nil, invalid
	}
	fuelBounds := resourceBounds(fuel, stints, func(i int) *int64 { n, _ := plan.at(i); return n })
	veBounds := resourceBounds(ve, stints, func(i int) *int64 { _, n := plan.at(i); return n })
	out := make([]StopBounds, len(fuelBounds))
	for i := range out {
		out[i] = StopBounds{fuelBounds[i], veBounds[i]}
	}
	return out, nil
}

func remEuclid(a, b int64) int64 {
	r := a % b
	if r < 0 {
		r += b
	}
	return r
}

func (r resource) atMost(level, most int64) int64   { return most - remEuclid(most-level, r.step) }
func (r resource) atLeast(level, least int64) int64 { return least + remEuclid(level-least, r.step) }

func amounts(s *span) *AmountRange {
	if s == nil {
		return nil
	}
	return &AmountRange{amount(s.lo), amount(s.hi)}
}

func resourceBounds(r resource, stints []uint32, fixed func(int) *int64) []ResourceBounds {
	stops := max(len(stints)-1, 0)
	used := func(stint int) int64 { return int64(stints[stint]) * r.perLap }

	// Hacia delante: niveles de llegada a cada parada.
	arrivals := make([]*span, stops)
	level, reachable := span{r.capacity, r.capacity}, true
	for stop := 0; stop < stops && reachable; stop++ {
		arrival := level.driven(r, int64(stints[stop]))
		if arrival.hi < 0 {
			break
		}
		arrivals[stop] = &arrival
		level, reachable = arrival.serviced(r, fixed(stop))
	}

	// Hacia atrás: niveles con los que hay que salir de cada parada.
	wanted := make([]*span, stops)
	var done int64
	for _, laps := range stints {
		done += int64(laps)
	}
	var next *span
	for stop := stops - 1; stop >= 0; stop-- {
		stint := stop + 1
		done -= int64(stints[stint])
		ladder := r.capacity - done*r.perLap
		var needed *span
		if stint == stops {
			needed = &span{used(stint) + r.reserve, r.capacity}
		} else if next != nil {
			lo, hi := int64(0), next.hi
			if n := fixed(stint); n != nil {
				lo, hi = max(next.lo-*n, 0), next.hi-*n
			}
			if lo <= hi {
				needed = &span{lo + used(stint), min(hi+used(stint), r.capacity)}
			}
		}
		next = nil
		if needed != nil {
			s := span{r.atLeast(ladder, needed.lo), r.atMost(ladder, needed.hi)}
			if s.lo <= s.hi {
				next = &s
			}
		}
		wanted[stop] = next
	}

	out := make([]ResourceBounds, stops)
	for stop := range out {
		var valid *span
		if a, w := arrivals[stop], wanted[stop]; a != nil && w != nil && a.lo <= w.hi {
			valid = &span{max(w.lo-a.hi, 0), w.hi - a.lo}
		}
		var problem *FixedProblem
		if n := fixed(stop); n != nil {
			switch {
			case valid == nil:
				problem = &FixedProblem{Kind: NoRange}
			case *n > valid.hi:
				problem = &FixedProblem{Kind: AboveMax}
			case *n < valid.lo:
				problem = &FixedProblem{Kind: BelowMin}
				if a := arrivals[stop]; a != nil {
					problem.FailLap = failLap(r, stints, fixed, stop, *a)
				}
			}
		}
		out[stop] = ResourceBounds{amounts(arrivals[stop]), amounts(valid), problem}
	}
	return out
}

// failLap: primera vuelta que no se completa llevando siempre el nivel más alto.
func failLap(r resource, stints []uint32, fixed func(int) *int64, stop int, arrival span) *uint32 {
	var done uint32
	for _, laps := range stints[:stop+1] {
		done += laps
	}
	level, ok := arrival.serviced(r, fixed(stop))
	after := done + 1
	if !ok {
		return &after
	}
	for stint := stop + 1; stint < len(stints); stint++ {
		laps := stints[stint]
		rest := level.driven(r, int64(laps))
		if rest.hi < 0 {
			// Con consumo cero el nivel no baja: aquí perLap no es cero.
			completed := uint32(0)
			if r.perLap != 0 {
				completed = uint32(min(uint64(max(level.hi/r.perLap, 0)), uint64(laps-1)))
			}
			lap := done + completed + 1
			return &lap
		}
		done += laps
		if stint+1 == len(stints) {
			return nil
		}
		if level, ok = rest.serviced(r, fixed(stint)); !ok {
			lap := done + 1
			return &lap
		}
	}
	lap := done + 1
	return &lap
}
