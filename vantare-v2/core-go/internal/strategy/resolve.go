package strategy

import (
	"math"
	"slices"
	"strconv"
	"strings"
)

// Lee los contratos de Analysis ya existentes; nunca deriva telemetría.

func (c *validator) derive(s *Scalar, family any, key string, positive bool) {
	if s.Role == "user_override" || str(get(family, "presence")) != "valid" {
		return
	}
	v, ok := asF64(get(family, key))
	if !ok || !finite(v) || v < 0 || (positive && v == 0) {
		return
	}
	c.do(projectionProvenance(get(family, "provenance")))
	c.do(projectionConfidence(get(family, "confidence")))
	*s = Scalar{Value: F64(v), Provenance: get(family, "provenance"), Confidence: get(family, "confidence"), Role: "derived"}
}

func resolveProjection(input *Input, dims *dimensions) ([]CurvePoint, float64, error) {
	p := dims.Projection
	if p == nil {
		return nil, 0, nil
	}
	c := inputChecks()
	c.check(str(get(p, "contractVersion")) == "strategyinputprojection.v2", "projection.contractVersion")
	c.openIntervals(p)
	c.revisions(p)
	bucket := "dry"
	if dims.BaseLapClimateBucket != nil {
		bucket = *dims.BaseLapClimateBucket
	}
	c.derive(&input.BaseLapSeconds, get(p, "representativePaceByClimateBucket", bucket), "medianLapSeconds", true)
	c.derive(&input.FuelPerLapLiters, get(p, "fuelConsumption"), "meanPerLap", true)
	c.derive(&input.VEPerLapPercent, get(p, "virtualEnergyConsumption"), "meanPerLap", true)
	c.derive(&input.TyreLifeLaps, get(p, "tyreDegradation"), "lifeLapsEstimate", true)
	if pit := get(p, "pit"); str(get(pit, "presence")) == "valid" {
		c.derive(&input.PitCost.TransitSeconds, pit, "transitSecondsManual", false)
		c.derive(&input.PitCost.TyreSeconds, pit, "serviceSecondsManual", false)
		c.derive(&input.PitCost.RefuelRateLPerS, get(pit, "fuelRate"), "mean", true)
		c.derive(&input.PitCost.VERatePPerS, get(pit, "veRate"), "mean", true)
	}
	c.check(str(get(p, "fuelWeightCurve", "presence")) != "valid" || dims.FuelWeight == nil, "derived and declared fuel weight cannot coexist")
	curve := get(p, "combinedStintPaceCurve")
	valid := str(get(curve, "presence")) == "valid"
	c.check(len(dims.CompoundPace) == 0 || !valid, "combined curve and compound pace cannot coexist")
	raw := arr(get(curve, "points"))
	if c.err != nil || input.DegradationPerLapSeconds.Role == "user_override" || !valid ||
		str(get(curve, "identifiability")) != "combined_only" || len(raw) == 0 {
		return nil, 0, c.err
	}
	number := func(key, field string) float64 {
		v, ok := asF64(get(curve, "confidence", key))
		c.check(ok, field)
		return v
	}
	sample := number("sampleSize", "curve sample size")
	lower := number("rangeLower", "curve range lower")
	upper := number("rangeUpper", "curve range upper")
	c.check(sample > 0 && finite(lower) && finite(upper) && lower <= upper, "combined curve confidence")
	tail := (upper - lower) / math.Sqrt(sample)
	ages := map[uint32]bool{}
	var points []CurvePoint
	for _, point := range raw {
		n, ok := asU64(get(point, "lapInStint"))
		c.check(ok, "curve lap")
		c.check(n <= math.MaxUint32, "out of range integral type conversion attempted")
		lap := uint32(n)
		delta, ok := asF64(get(point, "deltaSeconds"))
		c.check(ok, "curve delta")
		size, ok := asU64(get(point, "sampleSize"))
		c.check(lap > 0 && !ages[lap] && finite(delta) && ok && size > 0, "combined curve point")
		ages[lap] = true
		lo, hi := get(point, "rangeLower"), get(point, "rangeUpper")
		c.check((lo == nil) == (hi == nil), "curve incomplete point range")
		l, haveL := asF64(lo)
		h, haveH := asF64(hi)
		c.check(!haveL || !haveH || (finite(l) && finite(h) && l <= h), "curve point range")
		points = append(points, CurvePoint{lap, F64(delta)})
	}
	if c.err != nil {
		return nil, 0, c.err
	}
	slices.SortStableFunc(points, byLap)
	return points, tail, nil
}

// El validador común es anterior a los intervalos de boxes abiertos: se
// normaliza solo en la copia que se valida.
func (c *validator) openIntervals(p any) {
	validation := normalize(p)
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
		c.check(empty, "open pit interval cannot publish resources")
		object(interval)["durationSeconds"] = F64(1)
	}
	c.do(fields(func(contract *validator) { contract.projectionContract(validation) }))
}

func (c *validator) revisions(p any) {
	revisions := get(p, "sourceRevisions")
	if revisions == nil {
		return
	}
	sessions := arr(get(p, "sourceSessions"))
	refs, ok := revisions.([]any)
	c.check(ok, "sourceRevisions")
	c.check(len(refs) > 0 && len(refs) == len(sessions), "sourceRevisions must cover sessions")
	seen := map[string]bool{}
	for _, s := range sessions {
		id, ok := s.(string)
		c.check(ok && strings.TrimSpace(id) != "" && len(id) <= 256 && !seen[id], "sourceSessions empty/duplicate")
		seen[id] = true
	}
	ids := map[string]bool{}
	for _, r := range refs {
		id, ok := get(r, "sessionId").(string)
		c.check(ok && seen[id] && !ids[id], "sourceRevision session")
		ids[id] = true
		for _, key := range []string{"baseDigest", "revisionId", "snapshotId"} {
			digest, ok := get(r, key).(string)
			c.check(ok && isDigest(digest), "sourceRevision digest")
		}
	}
}

func isDigest(s string) bool {
	if len(s) != 64 {
		return false
	}
	return strings.Trim(s, "0123456789abcdef") == ""
}

// selectedLevels son los niveles de ahorro de la proyección; derived dice si la
// proyección los trae (aunque sean cero).
func selectedLevels(dims *dimensions) (levels []savingLevel, derived bool, err error) {
	family := get(dims.Projection, "savingCost")
	if str(get(family, "presence")) != "valid" || (dims.SavingCost != nil && dims.SavingCost.Role == "user_override") {
		return nil, false, nil
	}
	c := inputChecks()
	c.do(projectionProvenance(get(family, "provenance")))
	c.do(projectionConfidence(get(family, "confidence")))
	raw := arr(get(family, "levels"))
	if c.err != nil || len(raw) == 0 {
		return nil, c.err == nil, c.err
	}
	kind := str(get(family, "provenance", "kind"))
	c.check(kind != "derived" || str(get(family, "manualNote")) == "derived_from_controlled_ab_protocol", "saving derived A/B protocol")
	c.check(kind == "manual" || kind == "reference" || kind == "derived", "saving projection kind")
	for _, level := range raw {
		id, _ := asI64(get(level, "mixtureCode"))
		fuel := f64Or(get(level, "fuelSavedPerLap"))
		ve := f64Or(get(level, "veSavedPerLap"))
		cost := f64Or(get(level, "timeCostPerLap"))
		c.units(fuel)
		c.units(ve)
		c.check(finite(cost) && cost >= 0, "derived saving time")
		levels = append(levels, savingLevel{"mixture_" + strconv.FormatInt(id, 10), F64(fuel), F64(ve), F64(cost)})
	}
	if c.err != nil {
		return nil, false, c.err
	}
	return levels, true, nil
}
