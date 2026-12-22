package strategy

import (
	"fmt"
	"slices"
)

// Lo fijado a mano por parada: cantidades (#2690) y ruedas (#2691). La posición
// en la lista es el número de parada; vacía o todo nil es el cálculo de siempre.

// FixedStop: nil lo decide el cálculo.
type FixedStop struct {
	FuelLiters  *F64  `json:"fuelLiters,omitempty"`
	VEPercent   *F64  `json:"vePercent,omitempty"`
	ChangeTyres *bool `json:"changeTyres,omitempty"`
}

func (f *FixedStop) UnmarshalJSON(data []byte) error { return unmarshalStrict(data, f) }

// IsAutomatic dice si no fija nada.
func (f FixedStop) IsAutomatic() bool {
	return f.FuelLiters == nil && f.VEPercent == nil && f.ChangeTyres == nil
}

// keptBy compara en millonésimas, como al aceptar.
func (f FixedStop) keptBy(stop PitStop) bool {
	same := func(fixed *F64, planned F64) bool {
		if fixed == nil {
			return true
		}
		a, errA := units(float64(*fixed))
		b, errB := units(float64(planned))
		if errA != nil || errB != nil {
			return errA != nil && errB != nil
		}
		return a == b
	}
	return same(f.FuelLiters, stop.FuelLiters) && same(f.VEPercent, stop.VEPercent) &&
		(f.ChangeTyres == nil || *f.ChangeTyres == stop.ChangeTyres)
}

type FixedResource string

const (
	FixedFuel          FixedResource = "Fuel"
	FixedVirtualEnergy FixedResource = "VirtualEnergy"
)

type FixedStopProblem string

const (
	// OutOfRange: no es un número, es negativa o supera la capacidad.
	OutOfRange FixedStopProblem = "OutOfRange"
	// OffGrid: no es múltiplo del paso efectivo.
	OffGrid FixedStopProblem = "OffGrid"
)

// InvalidFixedStop es una cantidad fijada que el cálculo no acepta.
type InvalidFixedStop struct {
	Stop     int
	Resource FixedResource
	Problem  FixedStopProblem
}

func (e *InvalidFixedStop) Error() string {
	field, problem := "fuelLiters", "fuera de rango"
	if e.Resource == FixedVirtualEnergy {
		field = "vePercent"
	}
	if e.Problem == OffGrid {
		problem = "no es múltiplo del paso"
	}
	return fmt.Sprintf("invalid_input: fixedStops[%d].%s %s", e.Stop, field, problem)
}

type fixedStop struct {
	fuel, ve    *int64 // millonésimas
	changeTyres *bool
}

func (f fixedStop) automatic() bool { return f.fuel == nil && f.ve == nil && f.changeTyres == nil }

// fixedPlan es lo fijado ya validado, sin las paradas automáticas del final.
type fixedPlan []fixedStop

func fixedAmount(value *F64, r resource) (*int64, FixedStopProblem) {
	if value == nil {
		return nil, ""
	}
	n, err := units(float64(*value))
	if err != nil || n > r.capacity {
		return nil, OutOfRange
	}
	if n%r.step != 0 {
		return nil, OffGrid
	}
	return &n, ""
}

func newFixedPlan(stops []FixedStop, fuel, ve resource) (fixedPlan, *InvalidFixedStop) {
	out := make(fixedPlan, 0, len(stops))
	for i, s := range stops {
		f, problem := fixedAmount(s.FuelLiters, fuel)
		if problem != "" {
			return nil, &InvalidFixedStop{i, FixedFuel, problem}
		}
		v, problem := fixedAmount(s.VEPercent, ve)
		if problem != "" {
			return nil, &InvalidFixedStop{i, FixedVirtualEnergy, problem}
		}
		out = append(out, fixedStop{f, v, s.ChangeTyres})
	}
	for len(out) > 0 && out[len(out)-1].automatic() {
		out = out[:len(out)-1]
	}
	return out, nil
}

func (p fixedPlan) at(stop int) (fuel, ve *int64) {
	if stop >= len(p) {
		return nil, nil
	}
	return p[stop].fuel, p[stop].ve
}

func (p fixedPlan) tyres(stop int) *bool {
	if stop >= len(p) {
		return nil
	}
	return p[stop].changeTyres
}

func (p fixedPlan) keepsTyres(stop int) bool {
	change := p.tyres(stop)
	return change != nil && !*change
}

// stops son las paradas con algo fijado.
func (p fixedPlan) stops() []int {
	var out []int
	for i, s := range p {
		if !s.automatic() {
			out = append(out, i)
		}
	}
	return out
}

func (p fixedPlan) upTo(stop int) fixedPlan { return slices.Clone(p[:min(stop+1, len(p))]) }

// CheckFixedStops dice si el cálculo acepta lo fijado, con la misma regla que la
// búsqueda y el respaldo. El error es el de la entrada en sí.
func CheckFixedStops(input *Input, fixed []FixedStop) (*InvalidFixedStop, error) {
	effective, _ := effectiveInput(input)
	fuel, ve, err := scalarResources(&effective)
	if err != nil {
		return nil, err
	}
	_, invalid := newFixedPlan(fixed, fuel, ve)
	return invalid, nil
}
