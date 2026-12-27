package strategy

import (
	"errors"
	"slices"
	"strings"

	"vantare/core/internal/jsonx"
)

type DriverProfile struct {
	DriverID string               `json:"driverId"`
	Profile  any                  `json:"profile"`
	Manual   *ManualDriverProfile `json:"manual"`
}

type ManualDriverProfile struct {
	BaseLapSeconds   F64 `json:"baseLapSeconds"`
	FuelPerLapLiters F64 `json:"fuelPerLapLiters"`
	VEPerLapPercent  F64 `json:"vePerLapPercent"`
	Provenance       any `json:"provenance"`
	Confidence       any `json:"confidence"`
}

type DriverLimit struct {
	MinLaps                  *uint32      `json:"minLaps"`
	MaxLaps                  *uint32      `json:"maxLaps"`
	MaxContinuousTimeSeconds *F64         `json:"maxContinuousTimeSeconds"`
	MaxTotalTimeSeconds      *F64         `json:"maxTotalTimeSeconds"`
	Unavailable              []Window     `json:"unavailable" serde:"default"`
	UnavailableTime          []TimeWindow `json:"unavailableTime" serde:"default"`
}

type TimeWindow struct {
	FromSeconds F64 `json:"fromSeconds"`
	ToSeconds   F64 `json:"toSeconds"`
}

type driver struct {
	id   string
	base float64
	use  pair
}

func (c *validator) driver(p *DriverProfile) driver {
	c.check(strings.TrimSpace(p.DriverID) != "", "driverId")
	c.check((p.Profile != nil) != (p.Manual != nil), "driver exactly one profile/manual")
	var base, fuel, ve float64
	if m := p.Manual; m != nil {
		c.declared(m.Provenance, m.Confidence)
		base, fuel, ve = float64(m.BaseLapSeconds), float64(m.FuelPerLapLiters), float64(m.VEPerLapPercent)
	} else {
		v := p.Profile
		c.check(str(get(v, "contractVersion")) == "pilotprofile.v1", "pilotprofile version")
		for _, key := range []string{"profileId", "combinationId", "displayName"} {
			c.check(nonempty(get(v, key)), "pilotprofile identity")
		}
		c.check(len(str(get(v, "profileId"))) <= 128, "profileId length")
		c.check(slices.Contains([]string{"dry", "wet", "mixed"}, str(get(v, "condition"))), "profile condition")
		at := str(get(v, "exportedAt"))
		_, err := jsonx.ParseRFC3339(at)
		c.check(err == nil && !strings.HasPrefix(at, "0001-"), "profile exportedAt")
		c.do(projectionProvenance(get(v, "provenance")))
		number := func(family, key, field string) float64 {
			n, ok := asF64(get(v, family, key))
			c.check(ok, field)
			return n
		}
		base = number("pace", "baseSeconds", "driver pace")
		fuel = number("fuel", "meanPerLap", "driver fuel")
		ve = number("ve", "meanPerLap", "driver VE")
	}
	c.check(finite(base) && base > 0, "driver pace")
	return driver{id: p.DriverID, base: base, use: pair{c.units(fuel), c.units(ve)}}
}

func buildDrivers(input *Input, profiles []DriverProfile, sequence []string, limits map[string]DriverLimit, levels []savingLevel) ([]driver, error) {
	c := inputChecks()
	var out []driver
	if len(profiles) == 0 {
		c.check(len(sequence) == 0 && len(limits) == 0, "driver rules require driverProfiles")
		out = append(out, driver{base: float64(input.BaseLapSeconds.Value),
			use: pair{c.units(float64(input.FuelPerLapLiters.Value)), c.units(float64(input.VEPerLapPercent.Value))}})
	}
	seen := map[string]bool{}
	for i := range profiles {
		d := c.driver(&profiles[i])
		c.check(!seen[d.id], "duplicate driver")
		seen[d.id] = true
		out = append(out, d)
	}
	for _, d := range out {
		for _, level := range levels {
			const exceeds = "saving exceeds driver consumption"
			c.check(c.units(float64(level.FuelSavedPerLap)) <= d.use[0], exceeds)
			c.check(c.units(float64(level.VESavedPerLap)) <= d.use[1], exceeds)
		}
	}
	for _, id := range sequence {
		c.check(seen[id], "sequence driver absent")
	}
	for _, id := range sortedKeys(limits) {
		l := limits[id]
		c.check(seen[id], "limit driver absent")
		c.check((l.MinLaps == nil || *l.MinLaps <= input.RaceLaps) && (l.MaxLaps == nil || *l.MaxLaps <= input.RaceLaps), "driver lap limit")
		c.check(l.MinLaps == nil || l.MaxLaps == nil || *l.MinLaps <= *l.MaxLaps, "driver lap range")
		for _, v := range []*F64{l.MaxContinuousTimeSeconds, l.MaxTotalTimeSeconds} {
			if v != nil {
				c.check(finite(float64(*v)) && *v > 0, "driver time limit")
			}
		}
		for _, w := range l.Unavailable {
			c.check(w.FromLap > 0 && w.ToLap >= w.FromLap && w.ToLap <= input.RaceLaps, "driver unavailable lap range")
		}
		for _, w := range l.UnavailableTime {
			from, to := float64(w.FromSeconds), float64(w.ToSeconds)
			c.check(finite(from) && finite(to) && from >= 0 && to > from, "driver unavailable time range")
		}
	}
	return out, c.err
}

func (m *model) driverIndex(id string) (int, error) {
	if id == "" && len(m.drivers) == 1 {
		return 0, nil
	}
	i := slices.IndexFunc(m.drivers, func(d driver) bool { return d.id == id })
	if i < 0 {
		return 0, errors.New("invalid_input: driver not configured")
	}
	return i, nil
}

func (m *model) driver(id string) (*driver, error) {
	i, err := m.driverIndex(id)
	if err != nil {
		return nil, err
	}
	return &m.drivers[i], nil
}

func (m *model) sequenceAllows(index int, id string) bool {
	s := m.dims.DriverSequence
	return len(s) == 0 || s[index%len(s)] == id
}

type driverUse struct {
	laps    uint32
	seconds float64
}

// driverState es inmutable: applyDriver devuelve otra copia. Sin perfiles
// queda vacío.
type driverState struct {
	current    string
	continuous float64
	usage      []driverUse // por índice de piloto
}

func (s *driverState) equal(o *driverState) bool {
	return s.current == o.current && s.continuous == o.continuous && slices.Equal(s.usage, o.usage)
}

func drivingSeconds(e *Evaluation) float64 {
	return float64(e.GreenSeconds + e.DegradationSeconds + e.CompoundSeconds + e.FuelWeightSeconds + e.SavingSeconds)
}

// applyDriver apunta el tramo al piloto; devuelve el código del límite roto.
func (m *model) applyDriver(state *driverState, index int, startLap, laps uint32, before, after *Evaluation) string {
	if len(m.dims.DriverProfiles) == 0 {
		return ""
	}
	id := m.drivers[index].id
	endLap := startLap + laps - 1
	seconds := drivingSeconds(after) - drivingSeconds(before)
	var prior driverUse
	if state.usage != nil {
		prior = state.usage[index]
	}
	use := driverUse{prior.laps + laps, prior.seconds + seconds}
	continuous := seconds
	if state.current == id {
		continuous += state.continuous
	}
	if limit, ok := m.rules.DriverLimits[id]; ok {
		if slices.ContainsFunc(limit.Unavailable, func(w Window) bool { return startLap <= w.ToLap && endLap >= w.FromLap }) {
			return "driver_unavailable"
		}
		if slices.ContainsFunc(limit.UnavailableTime, func(w TimeWindow) bool {
			return timeCmp(float64(before.TotalSeconds), float64(w.ToSeconds)) < 0 && timeCmp(float64(after.TotalSeconds), float64(w.FromSeconds)) > 0
		}) {
			return "driver_unavailable_time"
		}
		if limit.MaxLaps != nil && use.laps > *limit.MaxLaps {
			return "driver_maximum_laps"
		}
		if limit.MaxTotalTimeSeconds != nil && use.seconds > float64(*limit.MaxTotalTimeSeconds) {
			return "driver_total_time"
		}
		if limit.MaxContinuousTimeSeconds != nil && continuous > float64(*limit.MaxContinuousTimeSeconds) {
			return "driver_continuous_time"
		}
	}
	usage := make([]driverUse, len(m.drivers))
	copy(usage, state.usage)
	usage[index] = use
	*state = driverState{id, continuous, usage}
	return ""
}
