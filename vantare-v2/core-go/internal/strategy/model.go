package strategy

import (
	"errors"
	"slices"
	"strconv"
)

type dimensions struct {
	Weather              *WeatherPlan    `json:"weather"`
	DriverProfiles       []DriverProfile `json:"driverProfiles" serde:"default"`
	DriverSequence       []string        `json:"driverSequence" serde:"default"`
	TyreInventory        *TyreInventory  `json:"tyreInventory"`
	CompoundPace         []CompoundPace  `json:"compoundPace" serde:"default"`
	InitialFuelLiters    *Scalar         `json:"initialFuelLiters"`
	InitialVEPercent     *Scalar         `json:"initialVEPercent"`
	FuelWeight           *fuelWeight     `json:"fuelWeight"`
	SavingCost           *savingCost     `json:"savingCost"`
	Projection           any             `json:"projection"`
	Observed             any             `json:"observed"`
	BaseLapClimateBucket *string         `json:"baseLapClimateBucket"`
	RaceDurationSeconds  *F64            `json:"raceDurationSeconds"`
}

type fuelWeight struct {
	Presence        string `json:"presence"`
	SecondsPerLiter F64    `json:"secondsPerLiter"`
	Provenance      any    `json:"provenance"`
	Confidence      any    `json:"confidence"`
}

type savingCost struct {
	Presence   string        `json:"presence"`
	Provenance any           `json:"provenance"`
	Confidence any           `json:"confidence"`
	Role       string        `json:"role"`
	Levels     []savingLevel `json:"levels"`
}

type savingLevel struct {
	Level           string `json:"level"`
	FuelSavedPerLap F64    `json:"fuelSavedPerLap"`
	VESavedPerLap   F64    `json:"veSavedPerLap"`
	TimeCostPerLap  F64    `json:"timeCostPerLap"`
}

type extraRules struct {
	AllowedCompoundsByClimate map[string][]string    `json:"allowedCompoundsByClimate" serde:"default"`
	DriverLimits              map[string]DriverLimit `json:"driverLimits" serde:"default"`
	MandatoryCompounds        []string               `json:"mandatoryCompounds" serde:"default"`
}

// mounted son las ruedas de un tramo: su compuesto (vacío si la carrera no los
// distingue) y las vueltas que ya llevan al empezarlo.
type mounted struct {
	compound string
	age      uint32
}

// model es el mismo para la búsqueda, el replay y los recursos del editor.
type model struct {
	input      Input
	dims       dimensions
	fuel, ve   resource
	levels     []savingLevel
	fuelWeight float64
	tyres      tyreModel
	drivers    []driver
	weather    weatherModel
	pacePoints []CurvePoint
	paceTail   float64
	rules      extraRules
}

func require(ok bool, field string) error {
	if ok {
		return nil
	}
	return errors.New("invalid_input: " + field)
}

func nonnegative(value F64, field string) error {
	return require(finite(float64(value)) && value >= 0, field)
}

func source(provenance, confidence any) error {
	kind := str(get(provenance, "kind"))
	if err := require(kind == "manual" || kind == "reference", "source.kind"); err != nil {
		return err
	}
	if err := projectionProvenance(provenance); err != nil {
		return err
	}
	return projectionConfidence(confidence)
}

func newModel(input *Input) (*model, error) {
	var dims dimensions
	if err := decodeStrict(normalize(objectOrEmpty(input.Extra)), &dims); err != nil {
		return nil, errors.New("unsupported_native_dimension: " + err.Error())
	}
	if dims.BaseLapClimateBucket != nil && *dims.BaseLapClimateBucket == "" {
		dims.BaseLapClimateBucket = nil
	}
	scalar := *input
	scalar.Extra, scalar.EventRules.Extra = nil, nil
	if invalid := scalar.validateScalars(); invalid != nil {
		return nil, errors.New(invalid.Message)
	}
	for _, c := range []struct {
		initial  *Scalar
		capacity F64
	}{{dims.InitialFuelLiters, scalar.FuelCapacityLiters.Value}, {dims.InitialVEPercent, scalar.VECapacityPercent.Value}} {
		if c.initial != nil {
			if err := c.initial.validate(true); err != nil {
				return nil, err
			}
			if err := require(c.initial.Value <= c.capacity, "initial resource exceeds capacity"); err != nil {
				return nil, err
			}
		}
	}
	// `observed` es metadato en SolveV2, no otra autoridad para decidir.
	pacePoints, paceTail, err := resolveProjection(&scalar, &dims)
	if err != nil {
		return nil, err
	}
	if bucket := dims.BaseLapClimateBucket; bucket != nil {
		if err := require(validBucket(*bucket), "baseLapClimateBucket"); err != nil {
			return nil, err
		}
	}
	if d := dims.RaceDurationSeconds; d != nil {
		if err := require(finite(float64(*d)) && *d > scalar.Formation.Seconds.Value, "raceDurationSeconds"); err != nil {
			return nil, err
		}
	}
	m := &model{input: scalar, dims: dims, pacePoints: pacePoints, paceTail: paceTail}
	grid := func(capacity, perLap, step F64) (resource, error) {
		consumption := float64(perLap)
		if len(dims.DriverProfiles) > 0 && perLap == 0 && capacity > 0 {
			consumption = 1
		}
		return newResource(float64(capacity), consumption, float64(step), nil, scalar.RaceLaps)
	}
	if m.fuel, err = grid(scalar.FuelCapacityLiters.Value, scalar.FuelPerLapLiters.Value, scalar.Discretization.FuelLiters); err != nil {
		return nil, err
	}
	if m.ve, err = grid(scalar.VECapacityPercent.Value, scalar.VEPerLapPercent.Value, scalar.Discretization.VEPercent); err != nil {
		return nil, err
	}
	if m.fuel.perLap, err = units(float64(scalar.FuelPerLapLiters.Value)); err != nil {
		return nil, err
	}
	if m.ve.perLap, err = units(float64(scalar.VEPerLapPercent.Value)); err != nil {
		return nil, err
	}
	// Las reservas se validan aunque no haya ningún candidato completo.
	if _, err := reserveAmount(input.FuelReserve, float64(scalar.FuelPerLapLiters.Value), scalar.RaceLaps); err != nil {
		return nil, err
	}
	if _, err := reserveAmount(input.VirtualEnergyReserve, float64(scalar.VEPerLapPercent.Value), scalar.RaceLaps); err != nil {
		return nil, err
	}
	if w := dims.FuelWeight; w != nil {
		if err := require(w.Presence == "valid", "fuelWeight.presence"); err != nil {
			return nil, err
		}
		if err := source(w.Provenance, w.Confidence); err != nil {
			return nil, err
		}
		if err := nonnegative(w.SecondsPerLiter, "fuelWeight.secondsPerLiter"); err != nil {
			return nil, err
		}
		m.fuelWeight = float64(w.SecondsPerLiter)
	}
	if err := m.buildLevels(); err != nil {
		return nil, err
	}
	if curve := get(dims.Projection, "fuelWeightCurve"); str(get(curve, "presence")) == "valid" {
		m.fuelWeight = f64Or(get(curve, "slopeSecondsPerUnit"))
	}
	if m.tyres, err = newTyreModel(&m.input, dims.TyreInventory, dims.CompoundPace); err != nil {
		return nil, err
	}
	if err := decodeStrict(normalize(objectOrEmpty(input.EventRules.Extra)), &m.rules); err != nil {
		return nil, errors.New("invalid_input: eventRules: " + err.Error())
	}
	mandatory := map[string]bool{}
	for _, compound := range m.rules.MandatoryCompounds {
		_, known := m.tyres.compounds[compound]
		if err := require(known && !mandatory[compound], "mandatory compound absent or duplicate"); err != nil {
			return nil, err
		}
		mandatory[compound] = true
	}
	if m.drivers, err = buildDrivers(&m.input, dims.DriverProfiles, dims.DriverSequence, m.rules.DriverLimits, m.levels); err != nil {
		return nil, err
	}
	m.weather, err = newWeatherModel(&m.input, dims.Weather, m.drivers, &m.tyres, m.rules.AllowedCompoundsByClimate, dims.Projection)
	if err != nil {
		return nil, err
	}
	return m, nil
}

func objectOrEmpty(m map[string]any) map[string]any {
	if m == nil {
		return map[string]any{}
	}
	return m
}

func (m *model) buildLevels() error {
	selected, derived, err := selectedLevels(&m.dims)
	if err != nil {
		return err
	}
	m.levels = []savingLevel{{Level: "none"}}
	used := func(l savingLevel) bool {
		return l.FuelSavedPerLap != 0 || l.VESavedPerLap != 0 || l.TimeCostPerLap != 0
	}
	saving := m.dims.SavingCost
	if saving == nil {
		if !derived {
			return nil
		}
		if err := require(len(selected) <= 16, "derived saving levels"); err != nil {
			return err
		}
		seen := map[string]bool{}
		for _, level := range selected {
			if err := require(!seen[level.Level], "duplicate derived saving level"); err != nil {
				return err
			}
			seen[level.Level] = true
			if used(level) {
				m.levels = append(m.levels, level)
			}
		}
		return nil
	}
	if err := require(saving.Presence == "valid", "savingCost.presence"); err != nil {
		return err
	}
	if err := source(saving.Provenance, saving.Confidence); err != nil {
		return err
	}
	if err := require(saving.Role == "fallback" || saving.Role == "user_override", "savingCost.role"); err != nil {
		return err
	}
	if err := require(saving.Role != "user_override" || str(get(saving.Provenance, "kind")) == "manual", "savingCost.override"); err != nil {
		return err
	}
	if err := require(len(saving.Levels) > 0 && len(saving.Levels) <= 16, "savingCost.levels"); err != nil {
		return err
	}
	declared := map[string]bool{}
	for _, level := range saving.Levels {
		if err := require(level.Level != "" && level.Level != "none" && !declared[level.Level], "declared saving identifier"); err != nil {
			return err
		}
		declared[level.Level] = true
		for _, c := range []struct {
			value F64
			field string
		}{{level.FuelSavedPerLap, "declared saving fuel"}, {level.VESavedPerLap, "declared saving VE"}, {level.TimeCostPerLap, "declared saving time"}} {
			if err := nonnegative(c.value, c.field); err != nil {
				return err
			}
		}
	}
	if !derived {
		selected = saving.Levels
	}
	seen := map[string]bool{}
	for _, level := range selected {
		if err := require(level.Level != "" && level.Level != "none" && !seen[level.Level], "savingCost.level identifier"); err != nil {
			return err
		}
		seen[level.Level] = true
		for _, c := range []struct {
			value F64
			field string
		}{{level.FuelSavedPerLap, "saving fuel"}, {level.VESavedPerLap, "saving VE"}, {level.TimeCostPerLap, "saving time"}} {
			if err := nonnegative(c.value, c.field); err != nil {
				return err
			}
		}
		if len(m.dims.DriverProfiles) == 0 {
			fuel, err := units(float64(level.FuelSavedPerLap))
			if err != nil {
				return err
			}
			within := fuel <= m.fuel.perLap
			if within {
				ve, err := units(float64(level.VESavedPerLap))
				if err != nil {
					return err
				}
				within = ve <= m.ve.perLap
			}
			if err := require(within, "saving exceeds consumption"); err != nil {
				return err
			}
		}
		if used(level) {
			m.levels = append(m.levels, level)
		}
	}
	return nil
}

func (m *model) level(id string) (*savingLevel, error) {
	if id == "" {
		id = "none"
	}
	i := slices.IndexFunc(m.levels, func(l savingLevel) bool { return l.Level == id })
	if i < 0 {
		return nil, errors.New("invalid_input: savingLevel not configured")
	}
	return &m.levels[i], nil
}

// usage es el consumo de `laps` vueltas desde `start`.
func (m *model) usage(start, laps uint32, driverID string, level *savingLevel) (fuel, ve int64, err error) {
	d, err := m.driver(driverID)
	if err != nil {
		return 0, 0, err
	}
	savedFuel, err := units(float64(level.FuelSavedPerLap))
	if err != nil {
		return 0, 0, err
	}
	savedVE, err := units(float64(level.VESavedPerLap))
	if err != nil {
		return 0, 0, err
	}
	const exceeds = "saving exceeds weather consumption"
	if len(m.weather.timeline) == 0 {
		// Sin clima todas las vueltas consumen igual.
		f, v := d.fuel-savedFuel, d.ve-savedVE
		if laps > 0 {
			if err := require(f >= 0 && v >= 0, exceeds); err != nil {
				return 0, 0, err
			}
		}
		return f * int64(laps), v * int64(laps), nil
	}
	for lap := start; lap < start+laps; lap++ {
		f, err := m.weather.consumption(true, lap, d.id, d.fuel)
		if err != nil {
			return 0, 0, err
		}
		v, err := m.weather.consumption(false, lap, d.id, d.ve)
		if err != nil {
			return 0, 0, err
		}
		f, v = f-savedFuel, v-savedVE
		if err := require(f >= 0 && v >= 0, exceeds); err != nil {
			return 0, 0, err
		}
		fuel, ve = fuel+f, ve+v
	}
	return fuel, ve, nil
}

// stint evalúa un tramo. El desgaste de cada vuelta depende de la edad de las
// ruedas en ella (#2691): la vuelta k del tramo cuenta con edad tyres.age + k.
func (m *model) stint(start, laps uint32, fuel int64, driverID string, level *savingLevel, tyres mounted) (Evaluation, error) {
	var e Evaluation
	used, _, err := m.usage(start, 1, driverID, level)
	if err != nil {
		return e, err
	}
	d, err := m.driver(driverID)
	if err != nil {
		return e, err
	}
	count := float64(laps)
	degradation := float64(m.input.DegradationPerLapSeconds.Value)
	e.GreenSeconds = F64(count * d.base)
	e.DegradationSeconds = F64(count * (count - 1) / 2 * degradation)
	e.FuelWeightSeconds = F64((float64(count*amount(fuel)) - float64(count*(count-1)/2*amount(used))) * m.fuelWeight)
	e.SavingSeconds = F64(count * float64(level.TimeCostPerLap))
	if tyres.age > 0 {
		e.DegradationSeconds += F64(float64(count*float64(tyres.age)) * degradation)
	}
	if len(m.pacePoints) > 0 {
		sum := 0.0
		for lap := uint32(1); lap <= laps; lap++ {
			sum += sortedCurveDelta(m.pacePoints, degradation, tyres.age+lap, m.paceTail)
		}
		e.DegradationSeconds = F64(sum)
	}
	if cost, ok := m.tyres.compounds[tyres.compound]; ok {
		e.CompoundSeconds = F64(count * float64(cost.PaceDeltaSeconds))
		sum := 0.0
		for lap := uint32(1); lap <= laps; lap++ {
			sum += cost.delta(tyres.age + lap)
		}
		e.DegradationSeconds = F64(sum)
	}
	weather, extra := m.weather.adjustment(tyres.compound, d.id, start, laps, tyres.age, &m.tyres)
	e.WeatherSeconds = F64(weather)
	e.DegradationSeconds += F64(extra)
	if len(m.weather.timeline) > 0 {
		sum, levelFuel := 0.0, fuel
		for lap := start; lap < start+laps; lap++ {
			sum += float64(amount(levelFuel) * m.fuelWeight)
			used, _, err := m.usage(lap, 1, driverID, level)
			if err != nil {
				return e, err
			}
			levelFuel -= used
		}
		e.FuelWeightSeconds = F64(sum)
	}
	e.total()
	return e, require(finite(float64(e.TotalSeconds)), "cost overflow")
}

// pitTimes son los segundos de repostar, energía, ruedas, servicio y total.
func (m *model) pitTimes(fuelLiters, vePercent float64, changeTyres bool) (fuel, ve, tyre, service, total float64) {
	p := &m.input.PitCost
	fuel = fuelLiters / float64(p.RefuelRateLPerS.Value)
	ve = vePercent / float64(p.VERatePPerS.Value)
	if changeTyres {
		tyre = float64(p.TyreSeconds.Value)
	}
	if p.ServiceMode == "parallel" {
		service = max(fuel, ve, tyre)
	} else {
		service = fuel + ve + tyre
	}
	return fuel, ve, tyre, service, float64(p.TransitSeconds.Value) + service
}

// pit completa una parada con su coste y su desglose.
func (m *model) pit(requested PitDecision) (PitDecision, float64) {
	p := &m.input.PitCost
	fuel, ve, tyre, service, total := m.pitTimes(float64(requested.FuelLiters), float64(requested.VEPercent), requested.ChangeTyres)
	provenance := map[string]any{"kind": "derived", "sourceId": "strategy.solver.v2"}
	confidence := map[string]any{"level": "high", "basis": "deterministic candidate service cost"}
	evidence := map[string]any{"provenance": provenance, "confidence": confidence}
	sourced := func(v float64) map[string]any { return map[string]any{"value": F64(v), "evidence": evidence} }
	transit := float64(p.TransitSeconds.Value)
	assumption := func(field, unit, value string) any {
		return map[string]any{"field": field, "unit": unit, "value": value, "provenance": provenance, "confidence": confidence}
	}
	number := func(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }
	pit := requested
	pit.ServiceMode = p.ServiceMode
	pit.PitCostInput = map[string]any{"entry": sourced(0), "transit": sourced(transit), "exit": sourced(0), "refuel": sourced(fuel),
		"virtualEnergy": sourced(ve), "tyres": sourced(tyre), "serviceMode": p.ServiceMode, "modeSelection": evidence}
	pit.PitBreakdown = map[string]any{"travelSeconds": F64(transit), "coreServiceSeconds": F64(service), "repairSeconds": F64(0),
		"penaltySeconds": F64(0), "fixedSeconds": F64(transit), "variableSeconds": F64(service),
		"overlapSavedSeconds": F64(fuel + ve + tyre - service), "totalSeconds": F64(total), "assumptions": []any{
			assumption("pit.entry", "duration_seconds", "0"),
			assumption("pit.transit", "duration_seconds", number(transit)),
			assumption("pit.exit", "duration_seconds", "0"),
			assumption("pit.refuel", "duration_seconds", number(fuel)),
			assumption("pit.tyres", "duration_seconds", number(tyre)),
			assumption("pit.virtualEnergy", "duration_seconds", number(ve)),
			assumption("pit.serviceMode", "pit_service_mode", p.ServiceMode),
		}}
	return pit, total
}
