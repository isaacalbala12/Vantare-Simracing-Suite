package strategy

import (
	"slices"
	"strings"
)

// Validación que hace Go de StrategyInputProjectionV2.Validate, sin adquisición.

var presences = []string{"valid", "missing", "invalid", "stale", "unsupported", "unknown"}

func presence(v any) error {
	return check(slices.Contains(presences, str(v)), "projection.presence")
}

func canonicalTimestamp(v any) error {
	t, err := timestamp(v)
	if err != nil {
		return err
	}
	return check(strings.HasSuffix(str(v), "Z") && t.Nanosecond()%1_000_000 == 0, "projection UTC millisecond timestamp")
}

func projectionProvenance(v any) error {
	if err := documentProvenance(v); err != nil {
		return err
	}
	if err := check(str(get(v, "kind")) != "legacy_synthetic_default", "projection provenance.kind"); err != nil {
		return err
	}
	if at := get(v, "observedAt"); at != nil {
		return canonicalTimestamp(at)
	}
	return nil
}

func axes(v any) error {
	if err := presence(get(v, "presence")); err != nil {
		return err
	}
	if err := projectionProvenance(get(v, "provenance")); err != nil {
		return err
	}
	return projectionConfidence(get(v, "confidence"))
}

func positiveSample(v any) bool {
	n, ok := asI64(get(v, "confidence", "sampleSize"))
	return ok && n > 0
}

func representativePace(v any) error {
	if err := axes(v); err != nil {
		return err
	}
	if str(get(v, "presence")) != "valid" {
		return check(str(get(v, "reason")) != "", "projection pace reason")
	}
	n, ok := asF64(get(v, "medianLapSeconds"))
	if err := check(ok && finite(n) && n > 0, "projection.medianLapSeconds"); err != nil {
		return err
	}
	return check(positiveSample(v), "projection pace sampleSize")
}

func classPace(v any) error {
	if err := axes(v); err != nil {
		return err
	}
	if err := check(str(get(v, "provenance", "kind")) == "reference", "projection class pace reference"); err != nil {
		return err
	}
	byClass := get(v, "byClassName")
	values := object(byClass)
	if err := check(byClass == nil || values != nil, "projection byClassName shape"); err != nil {
		return err
	}
	if str(get(v, "presence")) != "valid" {
		return check(str(get(v, "reason")) == "no_class_pace_source" && len(values) == 0, "projection missing class pace")
	}
	if err := check(str(get(v, "reason")) == "" && len(values) > 0, "projection valid class pace"); err != nil {
		return err
	}
	if err := check(positiveSample(v), "projection class pace sampleSize"); err != nil {
		return err
	}
	for _, class := range sortedKeys(values) {
		n, ok := asF64(values[class])
		if err := check(strings.TrimSpace(class) != "" && ok && finite(n) && n > 0, "projection class pace value"); err != nil {
			return err
		}
	}
	return nil
}

func projectionPit(v any) error {
	if err := presence(get(v, "presence")); err != nil {
		return err
	}
	intervals := get(v, "observedIntervals")
	if err := check(intervals == nil || arr(intervals) != nil, "projection pit intervals shape"); err != nil {
		return err
	}
	for _, interval := range arr(intervals) {
		n, ok := asF64(get(interval, "durationSeconds"))
		if err := check(ok && n > 0, "projection pit duration"); err != nil {
			return err
		}
		for _, key := range []string{"hasFuelRise", "hasVERise", "ambiguous"} {
			value := get(interval, key)
			_, isBool := value.(bool)
			if err := check(value == nil || isBool, "projection pit flag"); err != nil {
				return err
			}
		}
		fuel := get(interval, "hasFuelRise") == true
		ve := get(interval, "hasVERise") == true
		ambiguous := get(interval, "ambiguous") == true
		for _, rule := range []struct {
			ok    bool
			field string
		}{
			{fuel || ve || ambiguous, "projection pit ambiguous without rise"},
			{!ambiguous || str(get(interval, "ambiguityReason")) != "", "projection pit ambiguity reason"},
			{fuel || get(interval, "fuelRateLPerS") == nil, "projection pit fuel rise"},
			{ve || get(interval, "veRatePPerS") == nil, "projection pit VE rise"},
		} {
			if err := check(rule.ok, rule.field); err != nil {
				return err
			}
		}
	}
	return nil
}

func validateProjectionContract(v any) error {
	if err := canonicalTimestamp(get(v, "generatedAt")); err != nil {
		return err
	}
	if err := check(str(get(v, "computationVersion")) != "", "projection computationVersion"); err != nil {
		return err
	}
	buckets := get(v, "representativePaceByClimateBucket")
	if err := check(buckets == nil || isObject(buckets), "projection pace buckets shape"); err != nil {
		return err
	}
	for _, bucket := range sortedKeys(object(buckets)) {
		if err := check(validBucket(bucket), "projection climate bucket"); err != nil {
			return err
		}
		if err := representativePace(object(buckets)[bucket]); err != nil {
			return err
		}
	}
	if class := get(v, "classPace"); class != nil {
		if err := classPace(class); err != nil {
			return err
		}
	}
	combined := get(v, "combinedStintPaceCurve")
	if err := axes(combined); err != nil {
		return err
	}
	if err := check(slices.Contains([]string{"combined_only", "separable"}, str(get(combined, "identifiability"))), "projection identifiability"); err != nil {
		return err
	}
	for _, key := range []string{"fuelWeightCurve", "tyreAgeCurve"} {
		curve := get(v, key)
		if curve == nil {
			continue
		}
		if err := check(str(get(combined, "identifiability")) == "separable", "projection separable curve"); err != nil {
			return err
		}
		if err := axes(curve); err != nil {
			return err
		}
		// En Go un float64 ausente vale cero.
		if slope := get(curve, "slopeSecondsPerUnit"); slope != nil {
			n, ok := asF64(slope)
			if err := check(ok && finite(n) && (key != "fuelWeightCurve" || n >= 0), "projection slopeSecondsPerUnit"); err != nil {
				return err
			}
		}
	}
	return projectionPit(get(v, "pit"))
}
