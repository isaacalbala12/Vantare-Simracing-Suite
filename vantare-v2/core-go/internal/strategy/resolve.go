package strategy

import (
	"errors"
	"math"
	"slices"
	"strconv"
	"strings"
)

// Lee los contratos de Analysis ya existentes; nunca deriva telemetría.

func derive(s *Scalar, family any, key string, positive bool) error {
	if s.Role == "user_override" || str(get(family, "presence")) != "valid" {
		return nil
	}
	v, ok := asF64(get(family, key))
	if !ok || !finite(v) || v < 0 || (positive && v == 0) {
		return nil
	}
	if err := projectionProvenance(get(family, "provenance")); err != nil {
		return err
	}
	if err := projectionConfidence(get(family, "confidence")); err != nil {
		return err
	}
	*s = Scalar{Value: F64(v), Provenance: get(family, "provenance"), Confidence: get(family, "confidence"), Role: "derived"}
	return nil
}

func resolveProjection(input *Input, dims *dimensions) ([]CurvePoint, float64, error) {
	p := dims.Projection
	if p == nil {
		return nil, 0, nil
	}
	if err := require(str(get(p, "contractVersion")) == "strategyinputprojection.v2", "projection.contractVersion"); err != nil {
		return nil, 0, err
	}
	if err := validateOpenIntervals(p); err != nil {
		return nil, 0, err
	}
	if err := validateRevisions(p); err != nil {
		return nil, 0, err
	}
	bucket := "dry"
	if dims.BaseLapClimateBucket != nil {
		bucket = *dims.BaseLapClimateBucket
	}
	type field struct {
		scalar   *Scalar
		family   any
		key      string
		positive bool
	}
	fields := []field{
		{&input.BaseLapSeconds, get(p, "representativePaceByClimateBucket", bucket), "medianLapSeconds", true},
		{&input.FuelPerLapLiters, get(p, "fuelConsumption"), "meanPerLap", true},
		{&input.VEPerLapPercent, get(p, "virtualEnergyConsumption"), "meanPerLap", true},
		{&input.TyreLifeLaps, get(p, "tyreDegradation"), "lifeLapsEstimate", true},
	}
	if pit := get(p, "pit"); str(get(pit, "presence")) == "valid" {
		fields = append(fields,
			field{&input.PitCost.TransitSeconds, pit, "transitSecondsManual", false},
			field{&input.PitCost.TyreSeconds, pit, "serviceSecondsManual", false},
			field{&input.PitCost.RefuelRateLPerS, get(pit, "fuelRate"), "mean", true},
			field{&input.PitCost.VERatePPerS, get(pit, "veRate"), "mean", true})
	}
	for _, f := range fields {
		if err := derive(f.scalar, f.family, f.key, f.positive); err != nil {
			return nil, 0, err
		}
	}
	if str(get(p, "fuelWeightCurve", "presence")) == "valid" {
		if err := require(dims.FuelWeight == nil, "derived and declared fuel weight cannot coexist"); err != nil {
			return nil, 0, err
		}
	}
	curve := get(p, "combinedStintPaceCurve")
	valid := str(get(curve, "presence")) == "valid"
	if len(dims.CompoundPace) > 0 {
		if err := require(!valid, "combined curve and compound pace cannot coexist"); err != nil {
			return nil, 0, err
		}
	}
	raw := arr(get(curve, "points"))
	if input.DegradationPerLapSeconds.Role == "user_override" || !valid ||
		str(get(curve, "identifiability")) != "combined_only" || len(raw) == 0 {
		return nil, 0, nil
	}
	confidence := get(curve, "confidence")
	var bounds [3]float64
	for i, f := range []struct{ key, message string }{
		{"sampleSize", "curve sample size"}, {"rangeLower", "curve range lower"}, {"rangeUpper", "curve range upper"},
	} {
		v, ok := asF64(get(confidence, f.key))
		if !ok {
			return nil, 0, errors.New("invalid_input: " + f.message)
		}
		bounds[i] = v
	}
	sample, lower, upper := bounds[0], bounds[1], bounds[2]
	if err := require(sample > 0 && finite(lower) && finite(upper) && lower <= upper, "combined curve confidence"); err != nil {
		return nil, 0, err
	}
	tail := (upper - lower) / math.Sqrt(sample)
	ages := map[uint32]bool{}
	var points []CurvePoint
	for _, point := range raw {
		n, ok := asU64(get(point, "lapInStint"))
		if !ok {
			return nil, 0, errors.New("invalid_input: curve lap")
		}
		if n > math.MaxUint32 {
			return nil, 0, errors.New("invalid_input: out of range integral type conversion attempted")
		}
		lap := uint32(n)
		delta, ok := asF64(get(point, "deltaSeconds"))
		if !ok {
			return nil, 0, errors.New("invalid_input: curve delta")
		}
		size, ok := asU64(get(point, "sampleSize"))
		if err := require(lap > 0 && !ages[lap] && finite(delta) && ok && size > 0, "combined curve point"); err != nil {
			return nil, 0, err
		}
		ages[lap] = true
		lo, hi := get(point, "rangeLower"), get(point, "rangeUpper")
		if err := require((lo == nil) == (hi == nil), "curve incomplete point range"); err != nil {
			return nil, 0, err
		}
		l, haveL := asF64(lo)
		h, haveH := asF64(hi)
		if haveL && haveH {
			if err := require(finite(l) && finite(h) && l <= h, "curve point range"); err != nil {
				return nil, 0, err
			}
		}
		points = append(points, CurvePoint{lap, F64(delta)})
	}
	slices.SortStableFunc(points, byLap)
	return points, tail, nil
}

// El validador común es anterior a los intervalos de boxes abiertos: se
// normaliza solo en la copia que se valida.
func validateOpenIntervals(p any) error {
	validation := deepCopy(p)
	for _, interval := range arr(get(validation, "pit", "observedIntervals")) {
		if get(interval, "endTimestamp") != nil || f64Or(get(interval, "durationSeconds")) != 0 ||
			get(interval, "ambiguous") != true || str(get(interval, "ambiguityReason")) != "open_pit_lane_interval" ||
			get(interval, "startTimestamp") == nil {
			continue
		}
		empty := get(interval, "hasFuelRise") != true && get(interval, "hasVERise") != true
		for _, key := range []string{"fuelAddedLiters", "veAddedPercent", "fuelRateLPerS", "veRatePPerS"} {
			empty = empty && get(interval, key) == nil
		}
		if err := require(empty, "open pit interval cannot publish resources"); err != nil {
			return err
		}
		object(interval)["durationSeconds"] = F64(1)
	}
	return fields(func(c *validator) { c.projectionContract(validation) })
}

func validateRevisions(p any) error {
	revisions := get(p, "sourceRevisions")
	if revisions == nil {
		return nil
	}
	sessions := arr(get(p, "sourceSessions"))
	refs, ok := revisions.([]any)
	if !ok {
		return errors.New("invalid_input: sourceRevisions")
	}
	if err := require(len(refs) > 0 && len(refs) == len(sessions), "sourceRevisions must cover sessions"); err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, s := range sessions {
		id, ok := s.(string)
		if err := require(ok && strings.TrimSpace(id) != "" && len(id) <= 256 && !seen[id], "sourceSessions empty/duplicate"); err != nil {
			return err
		}
		seen[id] = true
	}
	ids := map[string]bool{}
	for _, r := range refs {
		id, ok := get(r, "sessionId").(string)
		if err := require(ok && seen[id] && !ids[id], "sourceRevision session"); err != nil {
			return err
		}
		ids[id] = true
		for _, key := range []string{"baseDigest", "revisionId", "snapshotId"} {
			digest, ok := get(r, key).(string)
			if err := require(ok && isDigest(digest), "sourceRevision digest"); err != nil {
				return err
			}
		}
	}
	return nil
}

func isDigest(s string) bool {
	if len(s) != 64 {
		return false
	}
	for _, c := range []byte(s) {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

// selectedLevels son los niveles de ahorro de la proyección; derived dice si la
// proyección los trae (aunque sean cero).
func selectedLevels(dims *dimensions) (levels []savingLevel, derived bool, err error) {
	family := get(dims.Projection, "savingCost")
	if str(get(family, "presence")) != "valid" || (dims.SavingCost != nil && dims.SavingCost.Role == "user_override") {
		return nil, false, nil
	}
	if err := projectionProvenance(get(family, "provenance")); err != nil {
		return nil, false, err
	}
	if err := projectionConfidence(get(family, "confidence")); err != nil {
		return nil, false, err
	}
	raw := arr(get(family, "levels"))
	if len(raw) == 0 {
		return nil, true, nil
	}
	kind := str(get(family, "provenance", "kind"))
	if kind == "derived" {
		if err := require(str(get(family, "manualNote")) == "derived_from_controlled_ab_protocol", "saving derived A/B protocol"); err != nil {
			return nil, false, err
		}
	}
	if err := require(kind == "manual" || kind == "reference" || kind == "derived", "saving projection kind"); err != nil {
		return nil, false, err
	}
	for _, level := range raw {
		id, _ := asI64(get(level, "mixtureCode"))
		fuel := f64Or(get(level, "fuelSavedPerLap"))
		ve := f64Or(get(level, "veSavedPerLap"))
		cost := f64Or(get(level, "timeCostPerLap"))
		if _, err := units(fuel); err != nil {
			return nil, false, err
		}
		if _, err := units(ve); err != nil {
			return nil, false, err
		}
		if err := require(finite(cost) && cost >= 0, "derived saving time"); err != nil {
			return nil, false, err
		}
		levels = append(levels, savingLevel{"mixture_" + strconv.FormatInt(id, 10), F64(fuel), F64(ve), F64(cost)})
	}
	return levels, true, nil
}
