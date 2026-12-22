package strategy

import (
	"errors"
	"slices"
	"strings"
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
	id       string
	base     float64
	fuel, ve int64
}

func (p *DriverProfile) driver() (driver, error) {
	var d driver
	if err := require(strings.TrimSpace(p.DriverID) != "", "driverId"); err != nil {
		return d, err
	}
	if err := require((p.Profile != nil) != (p.Manual != nil), "driver exactly one profile/manual"); err != nil {
		return d, err
	}
	var base, fuel, ve float64
	if m := p.Manual; m != nil {
		if err := source(m.Provenance, m.Confidence); err != nil {
			return d, err
		}
		base, fuel, ve = float64(m.BaseLapSeconds), float64(m.FuelPerLapLiters), float64(m.VEPerLapPercent)
	} else {
		v := p.Profile
		if err := require(str(get(v, "contractVersion")) == "pilotprofile.v1", "pilotprofile version"); err != nil {
			return d, err
		}
		for _, key := range []string{"profileId", "combinationId", "displayName"} {
			if err := require(nonempty(get(v, key)), "pilotprofile identity"); err != nil {
				return d, err
			}
		}
		if err := require(len(str(get(v, "profileId"))) <= 128, "profileId length"); err != nil {
			return d, err
		}
		if err := require(slices.Contains([]string{"dry", "wet", "mixed"}, str(get(v, "condition"))), "profile condition"); err != nil {
			return d, err
		}
		at := str(get(v, "exportedAt"))
		_, err := parseRFC3339(at)
		if err := require(err == nil && !strings.HasPrefix(at, "0001-"), "profile exportedAt"); err != nil {
			return d, err
		}
		if err := projectionProvenance(get(v, "provenance")); err != nil {
			return d, err
		}
		var ok bool
		if base, ok = asF64(get(v, "pace", "baseSeconds")); !ok {
			return d, errors.New("invalid_input: driver pace")
		}
		if fuel, ok = asF64(get(v, "fuel", "meanPerLap")); !ok {
			return d, errors.New("invalid_input: driver fuel")
		}
		if ve, ok = asF64(get(v, "ve", "meanPerLap")); !ok {
			return d, errors.New("invalid_input: driver VE")
		}
	}
	if err := require(finite(base) && base > 0, "driver pace"); err != nil {
		return d, err
	}
	d = driver{id: p.DriverID, base: base}
	var err error
	if d.fuel, err = units(fuel); err != nil {
		return d, err
	}
	d.ve, err = units(ve)
	return d, err
}

func buildDrivers(input *Input, profiles []DriverProfile, sequence []string, limits map[string]DriverLimit, levels []savingLevel) ([]driver, error) {
	var out []driver
	if len(profiles) == 0 {
		if err := require(len(sequence) == 0 && len(limits) == 0, "driver rules require driverProfiles"); err != nil {
			return nil, err
		}
		fuel, err := units(float64(input.FuelPerLapLiters.Value))
		if err != nil {
			return nil, err
		}
		ve, err := units(float64(input.VEPerLapPercent.Value))
		if err != nil {
			return nil, err
		}
		out = append(out, driver{base: float64(input.BaseLapSeconds.Value), fuel: fuel, ve: ve})
	}
	seen := map[string]bool{}
	for i := range profiles {
		d, err := profiles[i].driver()
		if err != nil {
			return nil, err
		}
		if err := require(!seen[d.id], "duplicate driver"); err != nil {
			return nil, err
		}
		seen[d.id] = true
		out = append(out, d)
	}
	for _, d := range out {
		for _, level := range levels {
			const exceeds = "saving exceeds driver consumption"
			fuel, err := units(float64(level.FuelSavedPerLap))
			if err != nil {
				return nil, err
			}
			if err := require(fuel <= d.fuel, exceeds); err != nil {
				return nil, err
			}
			ve, err := units(float64(level.VESavedPerLap))
			if err != nil {
				return nil, err
			}
			if err := require(ve <= d.ve, exceeds); err != nil {
				return nil, err
			}
		}
	}
	for _, id := range sequence {
		if err := require(seen[id], "sequence driver absent"); err != nil {
			return nil, err
		}
	}
	for _, id := range sortedKeys(limits) {
		l := limits[id]
		if err := require(seen[id], "limit driver absent"); err != nil {
			return nil, err
		}
		if err := require((l.MinLaps == nil || *l.MinLaps <= input.RaceLaps) && (l.MaxLaps == nil || *l.MaxLaps <= input.RaceLaps), "driver lap limit"); err != nil {
			return nil, err
		}
		if err := require(l.MinLaps == nil || l.MaxLaps == nil || *l.MinLaps <= *l.MaxLaps, "driver lap range"); err != nil {
			return nil, err
		}
		for _, v := range []*F64{l.MaxContinuousTimeSeconds, l.MaxTotalTimeSeconds} {
			if v == nil {
				continue
			}
			if err := nonnegative(*v, "driver time limit"); err != nil {
				return nil, err
			}
			if err := require(*v > 0, "driver time limit"); err != nil {
				return nil, err
			}
		}
		for _, w := range l.Unavailable {
			if err := require(w.FromLap > 0 && w.ToLap >= w.FromLap && w.ToLap <= input.RaceLaps, "driver unavailable lap range"); err != nil {
				return nil, err
			}
		}
		for _, w := range l.UnavailableTime {
			from, to := float64(w.FromSeconds), float64(w.ToSeconds)
			if err := require(finite(from) && finite(to) && from >= 0 && to > from, "driver unavailable time range"); err != nil {
				return nil, err
			}
		}
	}
	return out, nil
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
