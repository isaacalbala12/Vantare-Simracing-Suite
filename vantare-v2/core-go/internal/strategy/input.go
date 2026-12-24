package strategy

import (
	"errors"
	"math"
)

const scale = 1_000_000.0

type Scalar struct {
	Value      F64    `json:"value"`
	Provenance any    `json:"provenance"`
	Confidence any    `json:"confidence"`
	Role       string `json:"role"`
}

// ManualScalar es Scalar::manual.
func ManualScalar(value float64) Scalar {
	return Scalar{
		Value:      F64(value),
		Provenance: map[string]any{"kind": "manual", "sourceId": "native:strategy-editor"},
		Confidence: map[string]any{"sampleSize": int64(1), "computationVersion": "solver-input.v2"},
		Role:       "user_override",
	}
}

func (s Scalar) validate(zero bool) error {
	v := float64(s.Value)
	if !finite(v) || v < 0 || (!zero && v == 0) {
		return errors.New("invalid_input: valor escalar fuera de rango")
	}
	kind := str(get(s.Provenance, "kind"))
	allowed := s.Role == "fallback" && (kind == "manual" || kind == "reference") ||
		s.Role == "user_override" && (kind == "manual" || kind == "corrected")
	if !allowed {
		return errors.New("invalid_input: rol/procedencia escalar")
	}
	if err := projectionProvenance(s.Provenance); err != nil {
		return err
	}
	return projectionConfidence(s.Confidence)
}

type PitCost struct {
	TransitSeconds  Scalar `json:"transitSeconds"`
	RefuelRateLPerS Scalar `json:"refuelRateLPerS"`
	VERatePPerS     Scalar `json:"veRatePPerS"`
	TyreSeconds     Scalar `json:"tyreSeconds"`
	ServiceMode     string `json:"serviceMode"`
}

type Formation struct {
	Seconds  Scalar `json:"seconds"`
	Presence string `json:"presence"`
}

type Budget struct {
	P95Millis     uint64 `json:"p95Millis"`
	MaxCandidates int    `json:"maxCandidates"`
	MaxIterations int    `json:"maxIterations" serde:"default"`
}

type Discretization struct {
	FuelLiters F64 `json:"fuelLiters"`
	VEPercent  F64 `json:"vePercent"`
}

type Rules struct {
	MinPitStops     *int           `json:"minPitStops"`
	MaxPitStops     *int           `json:"maxPitStops"`
	RequiredWindows List[Window]   `json:"requiredWindows" serde:"default"`
	Extra           map[string]any `json:"-" serde:"flatten"`
}

func (r Rules) MarshalJSON() ([]byte, error) {
	type plain Rules
	return marshalFlat(plain(r), r.Extra)
}

func (r *Rules) UnmarshalJSON(data []byte) error { return unmarshalStrict(data, r) }

type Window struct {
	FromLap uint32 `json:"fromLap"`
	ToLap   uint32 `json:"toLap"`
}

type Input struct {
	ContractVersion          string         `json:"contractVersion"`
	RaceLaps                 uint32         `json:"raceLaps"`
	BaseLapSeconds           Scalar         `json:"baseLapSeconds"`
	PitCost                  PitCost        `json:"pitCost"`
	Formation                Formation      `json:"formation"`
	EventRules               Rules          `json:"eventRules"`
	Budget                   Budget         `json:"budget"`
	FuelCapacityLiters       Scalar         `json:"fuelCapacityLiters"`
	VECapacityPercent        Scalar         `json:"veCapacityPercent"`
	TyreLifeLaps             Scalar         `json:"tyreLifeLaps"`
	FuelPerLapLiters         Scalar         `json:"fuelPerLapLiters"`
	VEPerLapPercent          Scalar         `json:"vePerLapPercent"`
	DegradationPerLapSeconds Scalar         `json:"degradationPerLapSeconds"`
	Discretization           Discretization `json:"serviceDiscretization"`
	FuelReserve              any            `json:"fuelReserve" serde:"default"`
	VirtualEnergyReserve     any            `json:"virtualEnergyReserve" serde:"default"`
	Extra                    map[string]any `json:"-" serde:"flatten"`
}

func (i Input) MarshalJSON() ([]byte, error) {
	type plain Input
	return marshalFlat(plain(i), i.Extra)
}

func (i *Input) UnmarshalJSON(data []byte) error { return unmarshalStrict(data, i) }

// reserves son las reservas pedidas, en el orden de pair.
func (i *Input) reserves() [2]any { return [2]any{i.FuelReserve, i.VirtualEnergyReserve} }

// InputFromValue es serde_json::from_value::<Input>.
func InputFromValue(v any) (Input, error) {
	var input Input
	err := decodeStrict(normalize(v), &input)
	return input, err
}

// Value es serde_json::to_value.
func (i Input) Value() any { return tree(i) }

func populated(v any) bool {
	switch t := v.(type) {
	case nil:
		return false
	case []any:
		return len(t) > 0
	case map[string]any:
		return len(t) > 0
	}
	return true
}

// InputField es el escalar culpable de una entrada no válida.
type InputField string

const (
	InputRaceLaps     InputField = "RaceLaps"
	InputBasePace     InputField = "BasePace"
	InputPitTransit   InputField = "PitTransit"
	InputRefuelRate   InputField = "RefuelRate"
	InputVERate       InputField = "VeRate"
	InputTyreService  InputField = "TyreService"
	InputFormation    InputField = "Formation"
	InputFuelCapacity InputField = "FuelCapacity"
	InputVECapacity   InputField = "VeCapacity"
	InputTyreLife     InputField = "TyreLife"
	InputFuelPerLap   InputField = "FuelPerLap"
	InputVEPerLap     InputField = "VePerLap"
	InputDegradation  InputField = "Degradation"
	InputFuelStep     InputField = "FuelStep"
	InputVEStep       InputField = "VeStep"
	InputServiceMode  InputField = "ServiceMode"
)

// InvalidInput es el rechazo de Validate con su escalar; Field está vacío
// cuando no es culpa de uno solo.
type InvalidInput struct {
	Field   InputField
	Message string
}

func (e *InvalidInput) Error() string { return e.Message }

func invalidAt(field InputField, message string) *InvalidInput {
	return &InvalidInput{Field: field, Message: message}
}

func (i *Input) Validate() error {
	if invalid := i.ValidateField(); invalid != nil {
		return errors.New(invalid.Message)
	}
	return nil
}

// ValidateField es Validate diciendo qué escalar falla. Con dimensiones más
// allá de las escalares corren las comprobaciones del modelo.
func (i *Input) ValidateField() *InvalidInput {
	if needsExtended(i) {
		effective, _ := effectiveInput(i)
		if _, err := newModel(&effective); err != nil {
			return invalidAt("", err.Error())
		}
		return nil
	}
	return i.validateScalars()
}

func (i *Input) validateScalars() *InvalidInput {
	const laps = "invalid_input: versión o raceLaps"
	if i.RaceLaps == 0 || i.RaceLaps > 100_000 {
		return invalidAt(InputRaceLaps, laps)
	}
	if i.ContractVersion != "strategy.solver.v2" {
		return invalidAt("", laps)
	}
	for _, field := range sortedKeys(i.Extra) {
		if populated(i.Extra[field]) {
			return invalidAt("", "unsupported_native_dimension: "+field)
		}
	}
	for _, field := range sortedKeys(i.EventRules.Extra) {
		if populated(i.EventRules.Extra[field]) {
			return invalidAt("", "unsupported_native_dimension: eventRules."+field)
		}
	}
	for _, c := range []struct {
		scalar Scalar
		field  InputField
		zero   bool
	}{
		{i.BaseLapSeconds, InputBasePace, false},
		{i.PitCost.RefuelRateLPerS, InputRefuelRate, false},
		{i.PitCost.VERatePPerS, InputVERate, false},
		{i.PitCost.TransitSeconds, InputPitTransit, true},
		{i.PitCost.TyreSeconds, InputTyreService, true},
		{i.Formation.Seconds, InputFormation, true},
		{i.FuelCapacityLiters, InputFuelCapacity, true},
		{i.VECapacityPercent, InputVECapacity, true},
		{i.TyreLifeLaps, InputTyreLife, true},
		{i.FuelPerLapLiters, InputFuelPerLap, true},
		{i.VEPerLapPercent, InputVEPerLap, true},
		{i.DegradationPerLapSeconds, InputDegradation, true},
	} {
		if err := c.scalar.validate(c.zero); err != nil {
			return invalidAt(c.field, err.Error())
		}
	}
	const capacityOrLife = "invalid_input: capacidad VE o vida neumático"
	if i.VECapacityPercent.Value > 100 {
		return invalidAt(InputVECapacity, capacityOrLife)
	}
	if life := float64(i.TyreLifeLaps.Value); life > 100_000 || life != math.Trunc(life) {
		return invalidAt(InputTyreLife, capacityOrLife)
	}
	if i.PitCost.ServiceMode != "parallel" && i.PitCost.ServiceMode != "sequential" {
		return invalidAt(InputServiceMode, "invalid_input: serviceMode")
	}
	// Un paso cero deja que la rejilla lo elija; negativo o ilegible no es paso.
	for _, c := range []struct {
		step  F64
		field InputField
	}{{i.Discretization.FuelLiters, InputFuelStep}, {i.Discretization.VEPercent, InputVEStep}} {
		if !finite(float64(c.step)) || c.step < 0 {
			return invalidAt(c.field, "invalid_input: paso de servicio fuera de rango")
		}
	}
	if i.Budget.P95Millis == 0 {
		return invalidAt("", "invalid_input: budget.p95Millis")
	}
	if len(i.EventRules.RequiredWindows) > 64 {
		return invalidAt("", "invalid_input: demasiadas ventanas")
	}
	for _, w := range i.EventRules.RequiredWindows {
		if w.FromLap == 0 || w.FromLap > w.ToLap || w.ToLap >= i.RaceLaps {
			return invalidAt("", "invalid_input: ventana boxes")
		}
	}
	if min, max := i.EventRules.MinPitStops, i.EventRules.MaxPitStops; min != nil && max != nil && *min > *max {
		return invalidAt("", "invalid_input: rango de paradas")
	}
	return nil
}

// resource es un recurso en millonésimas de litro o de punto.
type resource struct{ capacity, perLap, step, reserve int64 }

func newResource(capacity, perLap, step float64, reserve any, laps uint32) (resource, error) {
	var r resource
	if step == 0 {
		step = 1
	}
	stepUnits, err := units(step)
	if err != nil {
		return r, err
	}
	amountValue, err := reserveAmount(reserve, perLap, laps)
	if err != nil {
		return r, err
	}
	if capacity == 0 && perLap == 0 {
		return resource{step: 1}, nil
	}
	if r.capacity, err = units(capacity); err != nil {
		return r, err
	}
	if r.perLap, err = units(perLap); err != nil {
		return r, err
	}
	r.step = stepUnits
	if r.reserve, err = units(amountValue); err != nil {
		return r, err
	}
	if r.capacity <= 0 || r.perLap <= 0 || r.step <= 0 || r.capacity/r.step > 200 {
		return r, errors.New("invalid_input: capacidad/consumo/paso, máximo 200 niveles")
	}
	return r, nil
}

func (r resource) maxLaps(level int64, remaining uint32) uint32 {
	if r.perLap == 0 {
		return remaining
	}
	n := level / r.perLap
	if n < 0 || n > math.MaxUint32 {
		return remaining
	}
	return min(uint32(n), remaining)
}

// amounts da la primera y la última carga posibles en una parada. Con una
// cantidad fijada (múltiplo del paso) solo vale esa, y ninguna si no cabe.
func (r resource) amounts(current int64, fixed *int64) (int64, int64) {
	most := (r.capacity - current) / r.step
	if fixed == nil {
		return 0, most
	}
	if steps := *fixed / r.step; steps <= most {
		return steps, steps
	}
	return 1, 0
}

func units(value float64) (int64, error) {
	scaled := value * scale
	if !finite(scaled) || scaled < 0 || scaled > 1_000_000_000_000 {
		return 0, errors.New("invalid_input: precisión de servicio")
	}
	return int64(math.Round(scaled)), nil
}

func amount(value int64) float64 { return float64(value) / scale }

func reserveAmount(v any, consumption float64, laps uint32) (float64, error) {
	kind := str(get(v, "kind"))
	if kind == "" {
		return 0, nil
	}
	if err := evidence(get(v, "selection")); err != nil {
		return 0, err
	}
	switch kind {
	case "none":
		return 0, nil
	case "amount", "laps", "percent":
	default:
		return 0, errors.New("invalid_input: reserve.kind")
	}
	if err := evidence(get(v, kind, "evidence")); err != nil {
		return 0, err
	}
	n, ok := asF64(get(v, kind, "value"))
	if !ok || !finite(n) || n < 0 || (kind == "percent" && n > 100) {
		return 0, errors.New("invalid_input: reserve.value")
	}
	switch kind {
	case "laps":
		return n * consumption, nil
	case "percent":
		return float64(float64(laps)*consumption) * n / 100, nil
	}
	return n, nil
}
