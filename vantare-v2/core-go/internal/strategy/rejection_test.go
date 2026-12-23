package strategy

// Cada rechazo del modelo y del documento con el texto de Rust: se parte de un
// caso válido de los oráculos y se estropea un solo dato.

import (
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// put escribe (o borra, con del) el valor de una ruta `a/0/b`.
type del struct{}

func put(t *testing.T, root any, path string, value any) {
	t.Helper()
	parts := strings.Split(path, "/")
	for _, part := range parts[:len(parts)-1] {
		if list, ok := root.([]any); ok {
			i, err := strconv.Atoi(part)
			if err != nil || i >= len(list) {
				t.Fatal(path, "índice")
			}
			root = list[i]
			continue
		}
		m := object(root)
		if m == nil {
			t.Fatal(path, "no es objeto en", part)
		}
		if m[part] == nil {
			m[part] = map[string]any{}
		}
		root = m[part]
	}
	last := parts[len(parts)-1]
	if list, ok := root.([]any); ok {
		i, _ := strconv.Atoi(last)
		list[i] = normalize(value)
		return
	}
	if _, ok := value.(del); ok {
		delete(object(root), last)
		return
	}
	object(root)[last] = normalize(value)
}

type rejection struct {
	want    string
	changes []any // ruta, valor, ruta, valor…
}

func oracleInput(t *testing.T, file, name string) any {
	t.Helper()
	for _, c := range cases(t, file) {
		if str(get(c, "name")) == name {
			return get(c, "input")
		}
	}
	t.Fatal("sin caso", name)
	return nil
}

func rejects(t *testing.T, base any, table []rejection) {
	t.Helper()
	check := func(v any) error {
		input, err := InputFromValue(v)
		if err != nil {
			return err
		}
		_, err = newModel(&input)
		return err
	}
	if err := check(deepCopy(base)); err != nil {
		t.Fatal("el caso base no vale", err)
	}
	for _, r := range table {
		v := deepCopy(base)
		for i := 0; i < len(r.changes); i += 2 {
			put(t, v, r.changes[i].(string), r.changes[i+1])
		}
		if err := check(v); err == nil || !strings.HasPrefix(err.Error(), r.want) {
			t.Errorf("%v: %v, se esperaba %s", r.changes, err, r.want)
		}
	}
}

func no(field string, changes ...any) rejection { return rejection{"invalid_input: " + field, changes} }

func TestModelRejectsTyres(t *testing.T) {
	base := oracleInput(t, "solver-tyres.json", "tyres-parallel-life0-sets1")
	pace := get(base, "compoundPace")
	tyre := "tyreInventory/tyres/0/"
	rejects(t, base, []rejection{
		no("compoundPace requires tyreInventory", "tyreInventory", del{}),
		no("inventory requires compound pace", "compoundPace", []any{}),
		no("inventory requires compound pace", "degradationPerLapSeconds/value", 0.1),
		no("inventory maximum", "tyreInventory/maximum", 1),
		no("physical tyre identity/compound", tyre+"id", "-x"),
		no("physical tyre identity/compound", tyre+"compound", "super"),
		no("tyre origin", tyre+"origin", "shop"),
		no("condition minimum", tyre+"condition/minimumRemainingPercent", del{}),
		no("condition maximum", tyre+"condition/maximumRemainingPercent", del{}),
		no("tyre condition", tyre+"condition/maximumRemainingPercent", 101),
		no("condition evidence kind", tyre+"condition/provenance/kind", "range"),
		no("tyre state/corner history", tyre+"state", "used"),
		no("duplicate compound parameter", "compoundPace", append(arr(deepCopy(pace)), arr(deepCopy(pace))[0])),
		no("compound/presence", "compoundPace/0/presence", "missing"),
		no("source.kind", "compoundPace/0/provenance/kind", "derived"),
		no("compound cost", "compoundPace/0/degradationPerLapSeconds", -1),
		no("compound curve and slope cannot coexist", "compoundPace/0/degradationPerLapSeconds", 1,
			"compoundPace/0/curve", []any{map[string]any{"lapInStint": 1, "deltaSeconds": 0.0}}),
		no("compound curve point", "compoundPace/0/degradationPerLapSeconds", 0, "compoundPace/0/curve", []any{map[string]any{"lapInStint": 0, "deltaSeconds": 0.0}}),
		no("compound produces nonpositive lap time", "compoundPace/0/paceDeltaSeconds", -1000),
		no("mandatory compound absent or duplicate", "eventRules/mandatoryCompounds", []any{"wet"}),
		no("eventRules: unknown field", "eventRules/otra", 1),
		no("initial resource exceeds capacity", "initialFuelLiters", tree(ManualScalar(1e6))),
		no("raceDurationSeconds", "raceDurationSeconds", 0.0),
		no("baseLapClimateBucket", "baseLapClimateBucket", "snow"),
		no("fuelWeight.presence", "fuelWeight", map[string]any{"presence": "missing", "secondsPerLiter": 1, "provenance": map[string]any{}, "confidence": map[string]any{}}),
		no("compound curve >256", "compoundPace/0/degradationPerLapSeconds", 0, "compoundPace/0/curve", make257()),
		no("compound produces nonpositive lap time", "compoundPace/0/degradationPerLapSeconds", 0, "compoundPace/0/curve", []any{},
			"compoundPace/0/paceDeltaSeconds", -f64Or(get(base, "baseLapSeconds", "value"))),
		no("tyre state/corner history", tyre+"state", "mounted", tyre+"stints", 1, tyre+"mountedCorner", "front_left", tyre+"lockedCorner", "front_right"),
		no("raceDurationSeconds", "formation/seconds/value", 10, "raceDurationSeconds", 10),
		{"unsupported_native_dimension: unknown field", []any{"telemetry", 1}},
	})
}

func TestModelRejectsSaving(t *testing.T) {
	source := func(kind string) map[string]any { return map[string]any{"kind": kind, "sourceId": "test"} }
	saving := func(role, kind string, levels ...any) any {
		return map[string]any{"presence": "valid", "role": role, "provenance": source(kind),
			"confidence": map[string]any{"computationVersion": "v"}, "levels": levels}
	}
	level := func(id string, fuel float64) any {
		return map[string]any{"level": id, "fuelSavedPerLap": fuel, "veSavedPerLap": 0.0, "timeCostPerLap": 0.1}
	}
	base := oracleInput(t, "solver-resources.json", str(get(cases(t, "solver-resources.json")[0], "name")))
	clean := deepCopy(base)
	delete(object(clean), "fuelWeight")
	delete(object(clean), "savingCost")
	rejects(t, clean, []rejection{
		no("savingCost.role", "savingCost", saving("derived", "manual", level("a", 0.1))),
		no("savingCost.override", "savingCost", saving("user_override", "reference", level("a", 0.1))),
		no("savingCost.levels", "savingCost", saving("fallback", "manual")),
		no("declared saving identifier", "savingCost", saving("fallback", "manual", level("none", 0.1))),
		no("declared saving identifier", "savingCost", saving("fallback", "manual", level("a", 0.1), level("a", 0.1))),
		no("declared saving fuel", "savingCost", saving("fallback", "manual", level("a", -0.1))),
		no("savingCost.levels", "savingCost", saving("fallback", "manual", levels17()...)),
		no("reserve.kind", "virtualEnergyReserve", map[string]any{"kind": "x", "selection": map[string]any{"provenance": source("manual"),
			"confidence": map[string]any{"level": "low", "basis": "b"}}}),
		no("reserve.kind", "fuelReserve", map[string]any{"kind": "x", "selection": map[string]any{"provenance": source("manual"),
			"confidence": map[string]any{"level": "low", "basis": "b"}}}),
		no("saving exceeds consumption", "savingCost", saving("fallback", "manual", level("a", 1000))),
	})
}

func TestModelRejectsDrivers(t *testing.T) {
	var base any
	for _, c := range cases(t, "solver-drivers.json") {
		if len(arr(get(c, "input", "driverProfiles"))) > 0 && get(c, "input", "driverProfiles") != nil && !isString(get(c, "error")) && get(arr(get(c, "input", "driverProfiles"))[0], "manual") != nil {
			base = get(c, "input")
			break
		}
	}
	if base == nil {
		t.Fatal("sin caso de pilotos manuales")
	}
	first := str(get(arr(get(base, "driverProfiles"))[0], "driverId"))
	limit := "eventRules/driverLimits/" + first + "/"
	clean := deepCopy(base)
	delete(object(get(clean, "eventRules")), "driverLimits")
	profile := map[string]any{"contractVersion": "pilotprofile.v1", "profileId": "p", "combinationId": "c", "displayName": "d",
		"condition": "dry", "exportedAt": "2026-01-01T00:00:00Z", "provenance": map[string]any{"kind": "manual", "sourceId": "s"},
		"pace": map[string]any{"baseSeconds": 90.0}, "fuel": map[string]any{"meanPerLap": 1.0}, "ve": map[string]any{"meanPerLap": 0.0}}
	imported := func(key string, value any) []any {
		p := object(deepCopy(profile))
		put(t, p, key, value)
		return []any{"driverProfiles/0/manual", nil, "driverProfiles/0/profile", p}
	}
	table := []rejection{
		no("driverId", "driverProfiles/0/driverId", " "),
		no("driver exactly one profile/manual", "driverProfiles/0/manual", nil),
		no("driver pace", "driverProfiles/0/manual/baseLapSeconds", 0),
		no("duplicate driver", "driverProfiles", append(arr(deepCopy(get(clean, "driverProfiles"))), arr(deepCopy(get(clean, "driverProfiles")))[0])),
		no("sequence driver absent", "driverSequence", []any{"nadie"}),
		no("limit driver absent", "eventRules/driverLimits/nadie/minLaps", 1),
		no("driver lap limit", limit+"minLaps", 1_000_000),
		no("driver lap range", limit+"minLaps", 2, limit+"maxLaps", 1),
		no("driver time limit", limit+"maxTotalTimeSeconds", 0),
		no("driver unavailable lap range", limit+"unavailable", []any{map[string]any{"fromLap": 0, "toLap": 1}}),
		no("driver unavailable time range", limit+"unavailableTime", []any{map[string]any{"fromSeconds": 2, "toSeconds": 1}}),
	}
	for want, changes := range map[string][]any{
		"pilotprofile version":  imported("contractVersion", "v2"),
		"pilotprofile identity": imported("displayName", " "),
		"profileId length":      imported("profileId", strings.Repeat("x", 129)),
		"profile condition":     imported("condition", "snow"),
		"profile exportedAt":    imported("exportedAt", "0001-01-01T00:00:00Z"),
		"driver pace":           imported("pace/baseSeconds", "x"),
		"driver fuel":           imported("fuel/meanPerLap", "x"),
		"driver VE":             imported("ve/meanPerLap", "x"),
	} {
		table = append(table, rejection{"invalid_input: " + want, changes})
	}
	rejects(t, clean, table)
}

func TestModelRejectsWeather(t *testing.T) {
	var base any
	for _, c := range cases(t, "solver-weather.json") {
		if len(arr(get(c, "input", "weather", "bucketParameters"))) > 0 && !isString(get(c, "error")) && get(c, "input", "projection") == nil {
			base = get(c, "input")
			break
		}
	}
	if base == nil {
		t.Fatal("sin caso de clima")
	}
	bucket := "weather/bucketParameters/0/"
	parameters := arr(get(base, "weather", "bucketParameters"))
	rejects(t, base, []rejection{
		no("weather thresholds", "weather/thresholds", map[string]any{"humidPercent": 70, "wetPercent": 60}),
		no("weather bucket duplicate/invalid", "weather/bucketParameters", append(arr(deepCopy(any(parameters))), arr(deepCopy(any(parameters)))[0])),
		no("source.kind", bucket+"provenance/kind", "observed"),
		no("precisión de servicio", bucket+"fuelPerLapLiters", -1),
		no("weather driver duplicate/empty", bucket+"driverProfiles", []any{map[string]any{"driverId": "", "paceDeltaSeconds": 0}}),
		no("weather driver absent", bucket+"driverProfiles", []any{map[string]any{"driverId": "nadie", "paceDeltaSeconds": 0}}),
		no("weather compound unknown/duplicate", bucket+"compoundPace", []any{map[string]any{"compound": "soft", "presence": "valid",
			"provenance": map[string]any{}, "confidence": map[string]any{}, "paceDeltaSeconds": 0, "degradationPerLapSeconds": 0}}),
		no("allowed climate bucket/compounds", "eventRules/allowedCompoundsByClimate", map[string]any{"snow": []any{"wet"}}),
		no("allowed compound invalid/duplicate", "eventRules/allowedCompoundsByClimate", map[string]any{"dry": []any{"wet", "wet"}}),
		no("allowed compounds requires weather", "weather", del{}, "eventRules/allowedCompoundsByClimate", map[string]any{"dry": []any{"wet"}}),
		{"campo inválido: weather.contractVersion", []any{"weather/scenario/contractVersion", "v2"}},
		{"campo inválido: weather.nodes", []any{"weather/scenario/nodes", []any{}}},
		{"campo inválido: rainChance", []any{"weather/scenario/nodes/0/rainChance", 101}},
		{"campo inválido: freshUntil", []any{"weather/scenario/provenance/freshUntil", "2000-01-01T00:00:00Z"}},
	})
}

func TestModelRejectsProjection(t *testing.T) {
	base := oracleInput(t, "solver-projection.json", "projection-curve-tail")
	curve := "projection/combinedStintPaceCurve/"
	digest := strings.Repeat("a", 64)
	ref := map[string]any{"sessionId": "s1", "baseDigest": digest, "revisionId": digest, "snapshotId": "A"}
	rejects(t, base, []rejection{
		no("projection.contractVersion", "projection/contractVersion", "v1"),
		{"campo inválido: projection UTC millisecond timestamp", []any{"projection/generatedAt", "2026-10-01T00:00:00+01:00"}},
		{"campo inválido: projection identifiability", []any{curve + "identifiability", "x"}},
		no("curve sample size", curve+"confidence/sampleSize", del{}),
		no("combined curve confidence", curve+"confidence/sampleSize", 0, curve+"confidence/rangeLower", 0, curve+"confidence/rangeUpper", 1),
		no("combined curve point", curve+"points/0/sampleSize", 0),
		no("curve point range", curve+"points/0/rangeLower", 2, curve+"points/0/rangeUpper", 1),
		no("curve incomplete point range", curve+"points/0/rangeLower", 2, curve+"points/0/rangeUpper", del{}),
		{"campo inválido: projection pit VE rise", []any{"projection/pit/presence", "valid", "projection/pit/observedIntervals",
			[]any{map[string]any{"durationSeconds": 1, "hasFuelRise": true, "veRatePPerS": 1}}}},
		{"campo inválido: projection class pace reference", []any{"projection/classPace", map[string]any{"presence": "missing",
			"provenance": map[string]any{"kind": "manual", "sourceId": "s"}, "confidence": map[string]any{"computationVersion": "v"}}}},
		no("derived saving levels", "projection/savingCost", map[string]any{"presence": "valid", "levels": levels17(),
			"provenance": map[string]any{"kind": "manual", "sourceId": "s"}, "confidence": map[string]any{"computationVersion": "v"}}),
		no("sourceRevisions must cover sessions", "projection/sourceRevisions", []any{}),
		no("sourceSessions empty/duplicate", "projection/sourceSessions", []any{strings.Repeat("s", 257)}, "projection/sourceRevisions", []any{ref}),
		no("sourceRevision digest", "projection/sourceRevisions", []any{ref}),
		{"campo inválido: projection pit duration", []any{"projection/pit/presence", "valid", "projection/pit/observedIntervals", []any{map[string]any{"durationSeconds": 0}}}},
		no("open pit interval cannot publish resources", "projection/pit/presence", "valid", "projection/pit/observedIntervals",
			[]any{map[string]any{"startTimestamp": "x", "ambiguous": true, "ambiguityReason": "open_pit_lane_interval", "hasFuelRise": true}}),
		no("derived and declared fuel weight cannot coexist", "projection/fuelWeightCurve",
			map[string]any{"presence": "valid", "provenance": map[string]any{"kind": "manual", "sourceId": "s"},
				"confidence": map[string]any{"computationVersion": "v"}, "slopeSecondsPerUnit": 0},
			curve+"identifiability", "separable",
			"fuelWeight", map[string]any{"presence": "valid", "secondsPerLiter": 0, "provenance": map[string]any{}, "confidence": map[string]any{}}),
	})
}

// Cada comprobación del documento, sobre un evento completo y válido.
func TestDocumentRejections(t *testing.T) {
	source := map[string]any{"kind": "manual", "sourceId": "test"}
	event := NewEvent("e", "Carrera", 60, 90, 30)
	event["rules"] = Manual(map[string]any{"minPitStops": 1, "driverLimits": map[string]any{"driver-1": map[string]any{}}})
	event["availability"] = map[string]any{"driver-1": []any{map[string]any{"state": "ok", "from": 0, "to": 10}}}
	event["tyreInventory"] = map[string]any{"sets": []any{map[string]any{"compound": "soft", "count": 1, "presence": "valid", "provenance": source}}}
	doc := map[string]any{"contractVersion": "strategy.v2", "schemaVersion": "2.1.0", "generatedAt": "2026-01-01T00:00:00Z", "events": []any{event}}
	event["combination"] = map[string]any{"combinationId": "c", "sessions": []any{
		map[string]any{"sessionId": "a", "included": true}, map[string]any{"sessionId": "b", "included": false}}}
	base := tree(doc)
	if err := ValidateDocument(base); err != nil {
		t.Fatal(err)
	}
	manual := map[string]any{"kind": "manual", "sourceId": "test"}
	weighted := func(id, at string) any { return map[string]any{"weight": 1, "scenario": weatherScenario(id, at)} }
	const utc = "2026-01-01T00:00:00Z"
	e, limit := "events/0/", "events/0/rules/value/driverLimits/driver-1/"
	set := e + "tyreInventory/sets/0/"
	window := func(from, to int) any { return map[string]any{"state": "ok", "from": from, "to": to} }
	for _, c := range []struct {
		want  string
		path  string
		value any
	}{
		{"campo inválido: contractVersion", "contractVersion", "x"},
		{"campo inválido: schemaVersion", "schemaVersion", "3.0.0"},
		{"campo inválido: events", "events", 1},
		{"campo inválido: activeEventId", "activeEventId", "otro"},
		{"campo inválido: event.rules requires", "schemaVersion", "2.0.0"},
		{"campo inválido: event.rules pit stop range", e + "rules/value/maxPitStops", 0},
		{"event.rules.minPitStops", e + "rules/value/minPitStops", -1},
		{"event.rules.requiredWindows.fromLap", e + "rules/value/requiredWindows", []any{map[string]any{}}},
		{"event.rules compounds must be a list", e + "rules/value/mandatoryCompounds", 1},
		{"campo inválido: event.rules compound", e + "rules/value/mandatoryCompounds", []any{"x"}},
		{"event.rules.minLaps", limit + "minLaps", -1},
		{"campo inválido: event.rules.driverLimits seconds", limit + "maxTotalTimeSeconds", 0},
		{"event.rules.driverLimits.unavailable", limit + "unavailable", 1},
		{"campo inválido: event.rules.driverLimits.unavailableTime", limit + "unavailableTime", []any{map[string]any{"fromSeconds": 2, "toSeconds": 1}}},
		{"campo inválido: valor de texto", e + "name/value", 1},
		{"campo inválido: forma JSON de colección", e + "drivers", map[string]any{}},
		{"campo inválido: event.name", e + "name/value", " "},
		{"campo inválido: event.source", e + "source/value", "x"},
		{"campo inválido: durationMin", e + "durationMin/value", 1.5},
		{"campo inválido: número fuera de rango", e + "tankLiters/value", 0},
		{"valor numérico requerido", e + "pitLossSeconds/value", "x"},
		{"campo inválido: fillMode", e + "fillMode/value", "auto"},
		{"campo inválido: teamMode", e + "teamMode", Manual("duo")},
		{"timestamp:", e + "startAt/value", "ayer"},
		{"campo inválido: timestamp cero", e + "startAt/value", "0001-01-01T00:00:00Z"},
		{"campo inválido: provenance.kind", e + "name/evidence/provenance/kind", "x"},
		{"campo inválido: unknown provenance", e + "name/evidence/provenance/kind", "unknown"},
		{"campo inválido: confidence.level", e + "name/evidence/confidence/level", "x"},
		{"campo inválido: confidence.basis", e + "name/evidence/confidence/basis", ""},
		{"campo inválido: sourced.value", e + "name", map[string]any{}},
		{"campo inválido: driver.order", e + "drivers/0/order", 1},
		{"driver.order entero requerido", e + "drivers/0/order", "0"},
		{"campo inválido: variant.name", e + "strategies/0/name/value", ""},
		{"campo inválido: variant.mode", e + "strategies/0/mode/value", "x"},
		{"campo inválido: variant.state", e + "strategies/0/state/value", "x"},
		{"campo inválido: variant.order", e + "strategies/0/order", []any{}},
		{"campo inválido: variant.driver", e + "strategies/0/order", []any{"nadie"}},
		{"campo inválido: activeStrategyId", e + "activeStrategyId", "nadie"},
		{"campo inválido: availability.driver", e + "availability/nadie", []any{}},
		{"campo inválido: availability.state", e + "availability/driver-1/0/state", "x"},
		{"availability.from", e + "availability/driver-1/0/from", "x"},
		{"campo inválido: availability.range", e + "availability/driver-1/0/to", 1441},
		{"campo inválido: availability.overlap", e + "availability/driver-1", []any{window(0, 10), window(5, 20)}},
		{"campo inválido: tyre.count", set + "count", 0},
		{"campo inválido: compoundRaw", set + "compoundRaw", 3},
		{"campo inválido: tyre.presence", set + "presence", "x"},
		{"campo inválido: byCompound", e + "tyreInventory/byCompound", map[string]any{"soft": -1}},
		{"campo inválido: planning override", e + "planningInputs/overrides/x", map[string]any{}},
		{"campo inválido: override.presence", e + "planningInputs/overrides/reserve_laps", map[string]any{"value": 0}},
		{"campo inválido: override.provenance", e + "planningInputs/overrides/reserve_laps", map[string]any{"value": 0, "presence": "valid"}},
		{"campo inválido: combinationId", e + "combination", map[string]any{"sessions": []any{}}},
		{"campo inválido: projection.contractVersion", e + "planningInputs/projection", map[string]any{}},
		{"campo inválido: weatherScenarios length", e + "weatherScenarios", make([]any, 17)},
		{"campo inválido: migration identity", "migrationMeta", map[string]any{}},
		{"campo inválido: migration.status", "migrationMeta", map[string]any{"sourceFingerprint": "a", "journalId": "b", "migratedAt": "2026-01-01T00:00:00Z"}},
		{"campo inválido: migration.sources", "migrationMeta", map[string]any{"sourceFingerprint": "a", "journalId": "b", "migratedAt": "2026-01-01T00:00:00Z", "status": "committed"}},
		{"campo inválido: absent source bytes", "migrationMeta", map[string]any{"sourceFingerprint": "a", "journalId": "b", "migratedAt": "2026-01-01T00:00:00Z", "status": "committed", "sources": []any{map[string]any{"key": "k", "raw": "AAAA"}}}},
		{"campo inválido: longitud base64", e + "rawLegacy", "AAA"},
		{"campo inválido: alfabeto base64", e + "rawLegacy", "AA*A"},
		{"campo inválido: padding base64", e + "rawLegacy", "A==="},
		{"campo inválido: backup byte array", e + "rawLegacy", []any{256}},
		{"campo inválido: archive.journalId", "migrationArchives", []any{map[string]any{}}},
		{"campo inválido: event.rules requires", "migrationArchives", []any{map[string]any{"journalId": "j", "archivedAt": utc, "generatedAt": utc, "events": []any{event}}}},
		{"campo inválido: driver.order", e + "drivers", []any{map[string]any{"id": "driver-1", "order": 0}, map[string]any{"id": "otro", "order": 0}}},
		{"campo inválido: event.rules.requiredWindows", e + "rules/value/requiredWindows", slices.Repeat([]any{map[string]any{"fromLap": 1, "toLap": 2}}, 17)},
		{"campo inválido: event.rules.requiredWindows", e + "rules/value/requiredWindows", []any{map[string]any{"fromLap": 1, "toLap": 100_000}}},
		{"campo inválido: event.rules.driverLimits.unavailableTime", limit + "unavailableTime", []any{map[string]any{"fromSeconds": 5, "toSeconds": 5}}},
		{"campo inválido: scenarioId", e + "weatherScenarios", []any{weighted(strings.Repeat("x", 129), utc)}},
		{"campo inválido: weather UTC", e + "weatherScenarios", []any{weighted("w", "2026-01-01T00:00:00+00:00")}},
		{"campo inválido: scenario duplicate", e + "weatherScenarios", []any{weighted("w", utc), weighted("w", utc)}},
		{"campo inválido: projection.selection", e + "planningInputs/projection", map[string]any{"contractVersion": "strategyinputprojection.v2",
			"generatedAt": utc, "computationVersion": "v", "combinationId": "c", "sourceSessions": []any{"b"}}},
		{"campo inválido: confidence.range", e + "planningInputs/overrides/reserve_laps", map[string]any{"value": 0, "presence": "valid",
			"provenance": manual, "confidence": map[string]any{"computationVersion": "v", "rangeLower": 2, "rangeUpper": 1}}},
	} {
		v := deepCopy(base)
		put(t, v, c.path, c.value)
		if err := ValidateDocument(v); err == nil || !strings.HasPrefix(err.Error(), c.want) {
			t.Errorf("%s: %v, se esperaba %s", c.path, err, c.want)
		}
	}
}

// Como en Rust, el primer rechazo corta el recorrido: las ventanas vacías no se
// solapan, así que seguir comparándolas cuesta el cuadrado.
func TestDocumentStopsAtTheFirstRejection(t *testing.T) {
	event := NewEvent("e", "Carrera", 60, 90, 30)
	windows := make([]any, 100_000)
	for i := range windows {
		windows[i] = map[string]any{"state": "ok", "from": int64(0), "to": int64(0)}
	}
	event["availability"] = map[string]any{"driver-1": windows}
	doc := map[string]any{"contractVersion": "strategy.v2", "schemaVersion": "2.1.0", "generatedAt": "2026-01-01T00:00:00Z", "events": []any{event}}
	base := tree(doc)
	start := time.Now()
	err := ValidateDocument(base)
	if err == nil || err.Error() != "campo inválido: availability.range" {
		t.Fatal(err)
	}
	if spent := time.Since(start); spent > 2*time.Second {
		t.Fatal("siguió recorriendo tras el rechazo:", spent)
	}
}

// Las fronteras de chrono::DateTime::parse_from_rfc3339; vacío es rechazo.
func TestTimestampsAcceptedLikeChrono(t *testing.T) {
	for s, want := range map[string]string{
		"2026-01-02T03:04:05Z":       "2026-01-02T03:04:05Z",
		"2026-01-02t03:04:05.5z":     "2026-01-02T03:04:05.5Z",
		"2026-01-02 03:04:60Z":       "2026-01-02T03:05:00Z",
		"2026-01-02T03:04:05+23:59":  "2026-01-01T03:05:05Z",
		"2026-01-02T03:04:05-00:59":  "2026-01-02T04:03:05Z",
		"2026-01-02T03:04:05−01:00":  "2026-01-02T04:04:05Z",
		"2026-01-02T03:04:05+24:00":  "",
		"2026-01-02T03:04:05+00:60":  "",
		"2026-01-02T03:04:05−24:00":  "",
		"2026-01-02T1:00:00.0Z":      "",
		"2026-01-02T03:04:05,5Z":     "",
		"2026−01-02T03:04:05Z":       "",
		"2026-01-02T03:04:05":        "",
		"2026-01-02T03:04:05+01":     "",
		"2026-01-02T24:00:00Z":       "",
		"2026-02-29T00:00:00Z":       "",
		"2026-01-02T03:04:05+01:00Z": "",
	} {
		got := ""
		if at, err := parseRFC3339(s); err == nil {
			got = at.UTC().Format(time.RFC3339Nano)
		}
		if got != want {
			t.Errorf("%q: %q, se esperaba %q", s, got, want)
		}
	}
}

// Rust usa floor: un límite enorme de vida de rueda no puede volverse negativo.
func TestAdverseTyreLifeRoundsDown(t *testing.T) {
	for lower, want := range map[float64]float64{12.9: 12, 1e19: 1e19} {
		input := Input{Extra: map[string]any{"projection": map[string]any{"tyreDegradation": map[string]any{"presence": "valid", "lifeLapsRangeLower": F64(lower)}}}}
		changed := envelope(&input, true)
		if got := f64Or(get(changed.Extra, "projection", "tyreDegradation", "lifeLapsEstimate")); got != want {
			t.Error(lower, got)
		}
	}
}

func make257() []any {
	out := make([]any, 257)
	for i := range out {
		out[i] = map[string]any{"lapInStint": i + 1, "deltaSeconds": 0.0}
	}
	return out
}

func levels17() []any {
	out := make([]any, 17)
	for i := range out {
		out[i] = map[string]any{"level": strconv.Itoa(i), "fuelSavedPerLap": 0.0, "veSavedPerLap": 0.0, "timeCostPerLap": 0.1}
	}
	return out
}
