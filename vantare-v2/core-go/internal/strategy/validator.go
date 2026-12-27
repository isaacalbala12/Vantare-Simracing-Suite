package strategy

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"vantare/core/internal/jsonx"
)

// validator guarda el primer rechazo. Las comprobaciones se escriben seguidas,
// en el orden de Rust. Leer valores ausentes o de otro tipo nunca falla.
type validator struct {
	prefix string
	err    error
	// stop corta el recorrido en el primer rechazo, como `?` en Rust: seguir por
	// una lista enorme ya rechazada cuesta segundos.
	stop bool
}

// check rechaza el campo si ok es falso.
func (c *validator) check(ok bool, field string) {
	if c.err == nil && !ok {
		c.do(errors.New(c.prefix + field))
	}
}

// need es check con el mensaje entero.
func (c *validator) need(ok bool, message string) {
	if c.err == nil && !ok {
		c.do(errors.New(message))
	}
}

func (c *validator) do(err error) {
	if c.err == nil && err != nil {
		c.err = err
		if c.stop {
			panic(c)
		}
	}
}

// fields valida un documento: sus rechazos empiezan por «campo inválido: ».
func fields(run func(*validator)) (err error) {
	c := &validator{prefix: "campo inválido: ", stop: true}
	defer func() {
		if r := recover(); r != nil && r != any(c) {
			panic(r)
		}
		err = c.err
	}()
	run(c)
	return nil
}

func nonempty(v any) bool { return strings.TrimSpace(str(v)) != "" }

func sortedKeys[V any](m map[string]V) []string { return slices.Sorted(maps.Keys(m)) }

func (c *validator) timestamp(v any) time.Time {
	t, err := jsonx.ParseRFC3339(str(v))
	if err != nil {
		c.do(fmt.Errorf("timestamp: %w", err))
		return t
	}
	// El cero de time.Time de Go es 0001-01-01T00:00:00Z, con cualquier zona.
	c.check(t.Unix() != -62_135_596_800 || t.Nanosecond() != 0, "timestamp cero")
	return t
}

var provenanceKinds = []string{"unknown", "observed", "corrected", "manual", "derived", "estimated", "range", "reference", "legacy_synthetic_default"}

func (c *validator) provenance(v any) {
	kind := str(get(v, "kind"))
	c.check(slices.Contains(provenanceKinds, kind), "provenance.kind")
	if kind == "unknown" {
		c.check(!nonempty(get(v, "sourceId")) && get(v, "observedAt") == nil, "unknown provenance")
		return
	}
	c.check(nonempty(get(v, "sourceId")), "provenance.sourceId")
	if at := get(v, "observedAt"); at != nil {
		c.timestamp(at)
	}
}

func (c *validator) evidence(v any) {
	c.provenance(get(v, "provenance"))
	level := str(get(v, "confidence", "level"))
	c.check(slices.Contains([]string{"unknown", "low", "medium", "high"}, level), "confidence.level")
	c.check(nonempty(get(v, "confidence", "basis")) == (level != "unknown"), "confidence.basis")
}

func evidence(v any) error { return fields(func(c *validator) { c.evidence(v) }) }

func (c *validator) sourced(v any) {
	c.check(isObject(v) && has(v, "value"), "sourced.value")
	c.evidence(get(v, "evidence"))
}

func (c *validator) number(v any, minimum float64, positive bool) float64 {
	n, ok := asF64(v)
	c.need(ok, "valor numérico requerido")
	c.check(finite(n) && n >= minimum && (!positive || n > 0), "número fuera de rango")
	return n
}

func (c *validator) uniqueIDs(values []any, field string) map[string]bool {
	seen := map[string]bool{}
	for _, v := range values {
		c.check(nonempty(get(v, field)), field)
		id := str(get(v, field))
		c.check(!seen[id], "identificador duplicado")
		seen[id] = true
	}
	return seen
}

// list y dict: el campo puede faltar, pero si está tiene esa forma.
func (c *validator) list(v any) []any {
	a, ok := v.([]any)
	c.check(v == nil || ok, "forma JSON de colección")
	return a
}

func (c *validator) dict(v any) map[string]any {
	m, ok := v.(map[string]any)
	c.check(v == nil || ok, "forma JSON de colección")
	return m
}

func (c *validator) texts(v any, names ...string) {
	for _, name := range names {
		value := get(v, name, "value")
		c.check(value == nil || isString(value), "valor de texto")
	}
}

func (c *validator) boolean(v any, field string) {
	_, ok := v.(bool)
	c.check(v == nil || ok, field)
}

// ---------------------------------------------------------------------------
// Proyección: la validación que hace Go de StrategyInputProjectionV2, sin
// adquisición.

var presences = []string{"valid", "missing", "invalid", "stale", "unsupported", "unknown"}

func (c *validator) presence(v any) {
	c.check(slices.Contains(presences, str(v)), "projection.presence")
}

func (c *validator) utcTimestamp(v any) {
	t := c.timestamp(v)
	c.check(strings.HasSuffix(str(v), "Z") && t.Nanosecond()%1_000_000 == 0, "projection UTC millisecond timestamp")
}

func (c *validator) source(v any) {
	c.provenance(v)
	c.check(str(get(v, "kind")) != "legacy_synthetic_default", "projection provenance.kind")
	if at := get(v, "observedAt"); at != nil {
		c.utcTimestamp(at)
	}
}

func (c *validator) confidence(v any) {
	sample := get(v, "sampleSize")
	n, ok := asI64(sample)
	c.check(sample == nil || (ok && n >= 0), "sampleSize")
	c.check(str(get(v, "computationVersion")) != "", "computationVersion")
	lower, haveLower := asF64(get(v, "rangeLower"))
	upper, haveUpper := asF64(get(v, "rangeUpper"))
	c.check(!haveLower || !haveUpper || lower <= upper, "confidence.range")
}

func projectionProvenance(v any) error { return fields(func(c *validator) { c.source(v) }) }
func projectionConfidence(v any) error { return fields(func(c *validator) { c.confidence(v) }) }

func (c *validator) axes(v any) {
	c.presence(get(v, "presence"))
	c.source(get(v, "provenance"))
	c.confidence(get(v, "confidence"))
}

func (c *validator) sample(v any, field string) {
	n, ok := asI64(get(v, "confidence", "sampleSize"))
	c.check(ok && n > 0, field)
}

func (c *validator) representativePace(v any) {
	c.axes(v)
	if str(get(v, "presence")) != "valid" {
		c.check(str(get(v, "reason")) != "", "projection pace reason")
		return
	}
	n, ok := asF64(get(v, "medianLapSeconds"))
	c.check(ok && finite(n) && n > 0, "projection.medianLapSeconds")
	c.sample(v, "projection pace sampleSize")
}

func (c *validator) classPace(v any) {
	c.axes(v)
	c.check(str(get(v, "provenance", "kind")) == "reference", "projection class pace reference")
	byClass := get(v, "byClassName")
	values := object(byClass)
	c.check(byClass == nil || values != nil, "projection byClassName shape")
	if str(get(v, "presence")) != "valid" {
		c.check(str(get(v, "reason")) == "no_class_pace_source" && len(values) == 0, "projection missing class pace")
		return
	}
	c.check(str(get(v, "reason")) == "" && len(values) > 0, "projection valid class pace")
	c.sample(v, "projection class pace sampleSize")
	for _, class := range sortedKeys(values) {
		n, ok := asF64(values[class])
		c.check(strings.TrimSpace(class) != "" && ok && finite(n) && n > 0, "projection class pace value")
	}
}

func (c *validator) projectionPit(v any) {
	c.presence(get(v, "presence"))
	intervals := get(v, "observedIntervals")
	c.check(intervals == nil || arr(intervals) != nil, "projection pit intervals shape")
	for _, interval := range arr(intervals) {
		n, ok := asF64(get(interval, "durationSeconds"))
		c.check(ok && n > 0, "projection pit duration")
		for _, key := range []string{"hasFuelRise", "hasVERise", "ambiguous"} {
			c.boolean(get(interval, key), "projection pit flag")
		}
		fuel := get(interval, "hasFuelRise") == true
		ve := get(interval, "hasVERise") == true
		ambiguous := get(interval, "ambiguous") == true
		c.check(fuel || ve || ambiguous, "projection pit ambiguous without rise")
		c.check(!ambiguous || str(get(interval, "ambiguityReason")) != "", "projection pit ambiguity reason")
		c.check(fuel || get(interval, "fuelRateLPerS") == nil, "projection pit fuel rise")
		c.check(ve || get(interval, "veRatePPerS") == nil, "projection pit VE rise")
	}
}

func (c *validator) projectionContract(v any) {
	c.utcTimestamp(get(v, "generatedAt"))
	c.check(str(get(v, "computationVersion")) != "", "projection computationVersion")
	buckets := get(v, "representativePaceByClimateBucket")
	c.check(buckets == nil || isObject(buckets), "projection pace buckets shape")
	for _, bucket := range sortedKeys(object(buckets)) {
		c.check(validBucket(bucket), "projection climate bucket")
		c.representativePace(object(buckets)[bucket])
	}
	if class := get(v, "classPace"); class != nil {
		c.classPace(class)
	}
	combined := get(v, "combinedStintPaceCurve")
	c.axes(combined)
	c.check(slices.Contains([]string{"combined_only", "separable"}, str(get(combined, "identifiability"))), "projection identifiability")
	for _, key := range []string{"fuelWeightCurve", "tyreAgeCurve"} {
		curve := get(v, key)
		if curve == nil {
			continue
		}
		c.check(str(get(combined, "identifiability")) == "separable", "projection separable curve")
		c.axes(curve)
		// En Go un float64 ausente vale cero.
		if slope := get(curve, "slopeSecondsPerUnit"); slope != nil {
			n, ok := asF64(slope)
			c.check(ok && finite(n) && (key != "fuelWeightCurve" || n >= 0), "projection slopeSecondsPerUnit")
		}
	}
	c.projectionPit(get(v, "pit"))
}

// ---------------------------------------------------------------------------
// Entrada del modelo: rechazos «invalid_input: …».

func inputChecks() *validator { return &validator{prefix: "invalid_input: "} }

func (c *validator) nonnegative(value F64, field string) {
	c.check(finite(float64(value)) && value >= 0, field)
}

// units pasa a millonésimas; el rechazo queda guardado.
func (c *validator) units(value float64) int64 {
	n, err := units(value)
	c.do(err)
	return n
}

// declared es un parámetro escrito por el usuario o de referencia.
func (c *validator) declared(provenance, confidence any) {
	kind := str(get(provenance, "kind"))
	c.check(kind == "manual" || kind == "reference", "source.kind")
	c.do(projectionProvenance(provenance))
	c.do(projectionConfidence(confidence))
}
