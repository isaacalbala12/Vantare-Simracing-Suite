package strategy

import (
	"errors"
	"math"
	"slices"
)

type RainThresholds struct {
	HumidPercent F64 `json:"humidPercent"`
	WetPercent   F64 `json:"wetPercent"`
}

func (t RainThresholds) normalized() (RainThresholds, error) {
	if t.HumidPercent == 0 && t.WetPercent == 0 {
		t = RainThresholds{20, 60}
	}
	humid, wet := float64(t.HumidPercent), float64(t.WetPercent)
	return t, require(finite(humid) && finite(wet) && humid > 0 && humid < wet && wet <= 100, "weather thresholds")
}

type WeatherPlan struct {
	Scenario         any                 `json:"scenario"`
	Thresholds       RainThresholds      `json:"thresholds" serde:"default"`
	BucketParameters List[WeatherBucket] `json:"bucketParameters" serde:"default"`
}

type WeatherBucket struct {
	Bucket           string              `json:"bucket"`
	PaceDeltaSeconds F64                 `json:"paceDeltaSeconds"`
	FuelPerLapLiters *F64                `json:"fuelPerLapLiters"`
	VEPerLapPercent  *F64                `json:"vePerLapPercent"`
	DriverProfiles   List[WeatherDriver] `json:"driverProfiles" serde:"default"`
	CompoundPace     List[CompoundPace]  `json:"compoundPace" serde:"default"`
	Provenance       any                 `json:"provenance"`
	Confidence       any                 `json:"confidence"`
}

type WeatherDriver struct {
	DriverID         string `json:"driverId"`
	PaceDeltaSeconds F64    `json:"paceDeltaSeconds"`
	FuelPerLapLiters *F64   `json:"fuelPerLapLiters"`
}

type WeatherCondition struct {
	Lap        uint32 `json:"lap"`
	RainChance F64    `json:"rainChance"`
	Bucket     string `json:"bucket"`
}

type weatherModel struct {
	timeline   []WeatherCondition
	parameters map[string]*WeatherBucket
	allowedBy  map[string][]string
	projection any
}

func newWeatherModel(input *Input, plan *WeatherPlan, drivers []driver, tyres *tyreModel, allowed map[string][]string, projection any) (weatherModel, error) {
	var m weatherModel
	if plan == nil {
		return m, require(len(allowed) == 0, "allowed compounds requires weather")
	}
	if err := ValidateWeather(plan.Scenario); err != nil {
		return m, err
	}
	thresholds, err := plan.Thresholds.normalized()
	if err != nil {
		return m, err
	}
	m.timeline = timeline(plan.Scenario, input.RaceLaps, thresholds)
	m.projection = projection
	m.parameters = map[string]*WeatherBucket{}
	for _, p := range plan.BucketParameters {
		if err := require(validBucket(p.Bucket) && m.parameters[p.Bucket] == nil, "weather bucket duplicate/invalid"); err != nil {
			return m, err
		}
		if err := source(p.Provenance, p.Confidence); err != nil {
			return m, err
		}
		if err := require(finite(float64(p.PaceDeltaSeconds)), "weather pace delta"); err != nil {
			return m, err
		}
		for _, v := range []*F64{p.FuelPerLapLiters, p.VEPerLapPercent} {
			if v != nil {
				if _, err := units(float64(*v)); err != nil {
					return m, err
				}
			}
		}
		for _, f := range []struct {
			family string
			value  *F64
		}{{"fuelConsumption", p.FuelPerLapLiters}, {"virtualEnergyConsumption", p.VEPerLapPercent}} {
			family := get(projection, f.family)
			if f.value != nil && str(get(family, "presence")) == "valid" && has(get(family, "byClimateBucket"), p.Bucket) {
				return m, errors.New("invalid_input: weather consumption duplicates projection authority")
			}
		}
		seen := map[string]bool{}
		for _, dp := range p.DriverProfiles {
			if err := require(dp.DriverID != "" && !seen[dp.DriverID], "weather driver duplicate/empty"); err != nil {
				return m, err
			}
			seen[dp.DriverID] = true
			i := slices.IndexFunc(drivers, func(d driver) bool { return d.id == dp.DriverID })
			if i < 0 {
				return m, errors.New("invalid_input: weather driver absent")
			}
			pace := float64(dp.PaceDeltaSeconds)
			if err := require(finite(pace) && drivers[i].base+pace > 0, "weather driver pace"); err != nil {
				return m, err
			}
			if dp.FuelPerLapLiters != nil {
				if _, err := units(float64(*dp.FuelPerLapLiters)); err != nil {
					return m, err
				}
			}
		}
		if err := require(len(p.DriverProfiles) == 0 || len(p.DriverProfiles) == len(drivers), "weather profiles must cover every driver"); err != nil {
			return m, err
		}
		seen = map[string]bool{}
		p.CompoundPace = slices.Clone(p.CompoundPace)
		for i := range p.CompoundPace {
			cp := &p.CompoundPace[i]
			_, known := tyres.compounds[cp.Compound]
			if err := require(known && !seen[cp.Compound], "weather compound unknown/duplicate"); err != nil {
				return m, err
			}
			seen[cp.Compound] = true
			if err := cp.validate(input); err != nil {
				return m, err
			}
		}
		m.parameters[p.Bucket] = &p
	}
	for _, c := range m.timeline {
		if err := require(c.Bucket == "dry" || m.parameters[c.Bucket] != nil, "weather parameters missing encountered bucket"); err != nil {
			return m, err
		}
	}
	for _, bucket := range sortedKeys(allowed) {
		list := allowed[bucket]
		if err := require(validBucket(bucket) && len(list) > 0, "allowed climate bucket/compounds"); err != nil {
			return m, err
		}
		seen := map[string]bool{}
		for _, c := range list {
			if err := require(validCompound(c) && !seen[c], "allowed compound invalid/duplicate"); err != nil {
				return m, err
			}
			seen[c] = true
		}
	}
	m.allowedBy = allowed
	return m, nil
}

func (m *weatherModel) bucket(lap uint32) string {
	if lap == 0 || uint64(lap) > uint64(len(m.timeline)) {
		return "dry"
	}
	return m.timeline[lap-1].Bucket
}

func (m *weatherModel) parameter(lap uint32) *WeatherBucket { return m.parameters[m.bucket(lap)] }

func (p *WeatherBucket) driver(id string) *WeatherDriver {
	for i := range p.DriverProfiles {
		if p.DriverProfiles[i].DriverID == id {
			return &p.DriverProfiles[i]
		}
	}
	return nil
}

func (m *weatherModel) consumption(fuel bool, lap uint32, driverID string, fallback int64) (int64, error) {
	if len(m.timeline) == 0 {
		return fallback, nil
	}
	p := m.parameter(lap)
	family := "virtualEnergyConsumption"
	if fuel {
		family = "fuelConsumption"
		if p != nil {
			if d := p.driver(driverID); d != nil && d.FuelPerLapLiters != nil {
				return units(float64(*d.FuelPerLapLiters))
			}
		}
	}
	if f := get(m.projection, family); str(get(f, "presence")) == "valid" {
		if value, ok := asF64(get(f, "byClimateBucket", m.bucket(lap))); ok {
			return units(value)
		}
	}
	var value *F64
	if p != nil {
		value = p.VEPerLapPercent
		if fuel {
			value = p.FuelPerLapLiters
		}
	}
	if value == nil {
		return fallback, nil
	}
	return units(float64(*value))
}

func (m *weatherModel) allowed(compound string, start, laps uint32) bool {
	if !validCompound(compound) || len(m.allowedBy) == 0 {
		return true
	}
	for lap := start; lap < start+laps; lap++ {
		if list, ok := m.allowedBy[m.bucket(lap)]; ok && !slices.Contains(list, compound) {
			return false
		}
	}
	return true
}

// adjustment corrige ritmo y desgaste de un tramo por el clima de cada vuelta.
func (m *weatherModel) adjustment(compound, driverID string, start, laps, tyreAge uint32, global *tyreModel) (pace, degradation float64) {
	if len(m.parameters) == 0 {
		return 0, 0
	}
	for offset := uint32(0); offset < laps; offset++ {
		p := m.parameter(start + offset)
		if p == nil {
			continue
		}
		if d := p.driver(driverID); d != nil {
			pace += float64(d.PaceDeltaSeconds)
		} else {
			pace += float64(p.PaceDeltaSeconds)
		}
		i := slices.IndexFunc(p.CompoundPace, func(c CompoundPace) bool { return c.Compound == compound })
		if i < 0 {
			continue
		}
		if base, ok := global.compounds[compound]; ok {
			pace += float64(p.CompoundPace[i].PaceDeltaSeconds - base.PaceDeltaSeconds)
			age := tyreAge + offset + 1
			degradation += p.CompoundPace[i].delta(age) - base.delta(age)
		}
	}
	return pace, degradation
}

func timeline(scenario any, laps uint32, thresholds RainThresholds) []WeatherCondition {
	nodes := arr(get(scenario, "nodes"))
	rain := func(i int) float64 {
		if i >= len(nodes) {
			return 0
		}
		return f64Or(get(nodes[i], "rainChance"))
	}
	denominator := max(laps, 2) - 1
	out := make([]WeatherCondition, 0, laps)
	for lap := uint32(1); lap <= laps; lap++ {
		position := float64(lap-1) / float64(denominator) * 4
		left := int(math.Floor(position))
		var chance float64
		if left >= 4 {
			chance = rain(4)
		} else {
			chance = rain(left) + float64((rain(left+1)-rain(left))*(position-float64(left)))
		}
		bucket := "dry"
		switch {
		case chance >= float64(thresholds.WetPercent):
			bucket = "wet"
		case chance >= float64(thresholds.HumidPercent):
			bucket = "humid"
		}
		out = append(out, WeatherCondition{lap, F64(chance), bucket})
	}
	return out
}
