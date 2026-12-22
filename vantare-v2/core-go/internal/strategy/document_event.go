package strategy

import (
	"errors"
	"slices"
	"strings"
)

// Comprobaciones secuenciales del evento, en el orden de document.Validate.
func validateEvent(event any, schema string) error {
	if rules := get(event, "rules"); rules != nil {
		if err := check(schema == SchemaVersionV2Rules || schema == SchemaVersionV2Plan, "event.rules requires schemaVersion 2.1.0 or later"); err != nil {
			return err
		}
		if err := validateEventRules(rules); err != nil {
			return err
		}
	}
	for _, field := range []string{"name", "source", "track", "cls", "fillMode"} {
		if err := textValue(get(event, field, "value")); err != nil {
			return err
		}
	}
	for _, field := range []string{"seriesId", "team", "teamMode"} {
		if get(event, field) != nil {
			if err := textValue(get(event, field, "value")); err != nil {
				return err
			}
		}
	}
	for _, field := range []string{"drivers", "strategies", "weatherScenarios"} {
		if err := collection(get(event, field), true); err != nil {
			return err
		}
	}
	if err := collection(get(event, "availability"), false); err != nil {
		return err
	}
	if raw := get(event, "rawLegacy"); raw != nil {
		if err := base64Backup(raw); err != nil {
			return err
		}
	}
	for _, field := range []string{"name", "source", "track", "cls", "durationMin", "startAt", "tankLiters", "pitLossSeconds", "fillMode"} {
		if err := sourced(get(event, field)); err != nil {
			return err
		}
	}
	for _, field := range []string{"seriesId", "team", "teamMode", "lastOpenedAt"} {
		if get(event, field) != nil {
			if err := sourced(get(event, field)); err != nil {
				return err
			}
		}
	}
	if err := check(nonempty(get(event, "name", "value")), "event.name"); err != nil {
		return err
	}
	if err := check(slices.Contains([]string{"custom", "series", "roster"}, str(get(event, "source", "value"))), "event.source"); err != nil {
		return err
	}
	if get(event, "seriesId") != nil {
		if err := check(nonempty(get(event, "seriesId", "value")), "seriesId"); err != nil {
			return err
		}
	}
	duration, ok := asI64(get(event, "durationMin", "value"))
	if err := check(ok && duration > 0, "durationMin entero positivo"); err != nil {
		return err
	}
	if _, err := requireNumber(get(event, "tankLiters", "value"), 0, true); err != nil {
		return err
	}
	if _, err := requireNumber(get(event, "pitLossSeconds", "value"), 0, false); err != nil {
		return err
	}
	if err := check(str(get(event, "fillMode", "value")) == "manual", "fillMode"); err != nil {
		return err
	}
	if get(event, "teamMode") != nil {
		mode := str(get(event, "teamMode", "value"))
		if err := check(mode == "solo" || mode == "team", "teamMode"); err != nil {
			return err
		}
	}
	for _, field := range []string{"startAt", "lastOpenedAt"} {
		if at := get(event, field, "value"); at != nil {
			if _, err := timestamp(at); err != nil {
				return err
			}
		}
	}
	drivers := arr(get(event, "drivers"))
	driverIDs, err := uniqueIDs(drivers, "id")
	if err != nil {
		return err
	}
	orders := map[uint64]bool{}
	for _, driver := range drivers {
		if err := collection(get(driver, "rawExtra"), false); err != nil {
			return err
		}
		order, ok := asU64(get(driver, "order"))
		if !ok {
			return errors.New("driver.order entero requerido")
		}
		if err := check(order < uint64(len(drivers)) && !orders[order], "driver.order"); err != nil {
			return err
		}
		orders[order] = true
		for _, field := range []string{"name", "ini", "color", "cls"} {
			if get(driver, field) != nil {
				if err := textValue(get(driver, field, "value")); err != nil {
					return err
				}
				if err := sourced(get(driver, field)); err != nil {
					return err
				}
			}
		}
	}
	variants := arr(get(event, "strategies"))
	variantIDs, err := uniqueIDs(variants, "id")
	if err != nil {
		return err
	}
	for _, variant := range variants {
		if err := validateVariant(variant, driverIDs); err != nil {
			return err
		}
	}
	if active := get(event, "activeStrategyId"); active != nil {
		if err := check(variantIDs[str(active)], "activeStrategyId"); err != nil {
			return err
		}
	}
	availability := object(get(event, "availability"))
	for _, id := range sortedKeys(availability) {
		if err := validateAvailability(availability[id], driverIDs[id]); err != nil {
			return err
		}
	}
	if err := validateInventory(get(event, "tyreInventory")); err != nil {
		return err
	}
	if err := validatePlanning(event); err != nil {
		return err
	}
	scenarios := arr(get(event, "weatherScenarios"))
	if err := check(len(scenarios) <= 16, "weatherScenarios length"); err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, weighted := range scenarios {
		if _, err := requireNumber(get(weighted, "weight"), 0, true); err != nil {
			return err
		}
		scenario := get(weighted, "scenario")
		if err := ValidateWeather(scenario); err != nil {
			return err
		}
		id := str(get(scenario, "scenarioId"))
		if err := check(!seen[id], "scenario duplicate"); err != nil {
			return err
		}
		seen[id] = true
		if combination := get(event, "combination"); combination != nil {
			if err := check(str(get(scenario, "combinationId")) == str(get(combination, "combinationId")), "scenario.combination"); err != nil {
				return err
			}
		}
	}
	return nil
}

func validateVariant(variant any, driverIDs map[string]bool) error {
	text := []string{"name", "note", "mode", "state"}
	for _, field := range text {
		if err := textValue(get(variant, field, "value")); err != nil {
			return err
		}
	}
	for _, field := range []string{"overrides", "tyres"} {
		if err := collection(get(variant, field), false); err != nil {
			return err
		}
	}
	for _, field := range text {
		if err := sourced(get(variant, field)); err != nil {
			return err
		}
	}
	if err := check(nonempty(get(variant, "name", "value")), "variant.name"); err != nil {
		return err
	}
	if err := check(slices.Contains([]string{"dry", "wet", "eco", "humid"}, str(get(variant, "mode", "value"))), "variant.mode"); err != nil {
		return err
	}
	state := str(get(variant, "state", "value"))
	if err := check(state == "draft" || state == "ok", "variant.state"); err != nil {
		return err
	}
	order := arr(get(variant, "order"))
	if err := check(len(order) > 0, "variant.order"); err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, v := range order {
		id := str(v)
		if err := check(driverIDs[id] && !seen[id], "variant.driver"); err != nil {
			return err
		}
		seen[id] = true
	}
	return nil
}

func validateAvailability(windows any, known bool) error {
	if err := collection(windows, true); err != nil {
		return err
	}
	if err := check(known, "availability.driver"); err != nil {
		return err
	}
	var ranges [][2]int64
	for _, window := range arr(windows) {
		state := str(get(window, "state"))
		if err := check(state == "ok" || state == "no", "availability.state"); err != nil {
			return err
		}
		from, ok := asI64(get(window, "from"))
		if !ok {
			return errors.New("availability.from")
		}
		to, ok := asI64(get(window, "to"))
		if !ok {
			return errors.New("availability.to")
		}
		if err := check(from >= 0 && from < to && to <= 1440, "availability.range"); err != nil {
			return err
		}
		for _, r := range ranges {
			if from < r[1] && r[0] < to {
				return check(false, "availability.overlap")
			}
		}
		ranges = append(ranges, [2]int64{from, to})
	}
	return nil
}

func validateEventRules(rules any) error {
	if err := sourced(rules); err != nil {
		return err
	}
	value := get(rules, "value")
	if err := check(isObject(value), "event.rules.value"); err != nil {
		return err
	}
	minimum, err := optionalInteger(value, "minPitStops")
	if err != nil {
		return err
	}
	maximum, err := optionalInteger(value, "maxPitStops")
	if err != nil {
		return err
	}
	if minimum != nil && maximum != nil {
		if err := check(*minimum <= *maximum, "event.rules pit stop range"); err != nil {
			return err
		}
	}
	if windows := get(value, "requiredWindows"); windows != nil {
		list, ok := windows.([]any)
		if !ok {
			return errors.New("event.rules.requiredWindows")
		}
		if err := check(len(list) <= 16, "event.rules.requiredWindows"); err != nil {
			return err
		}
		if err := lapWindows(list, "event.rules.requiredWindows"); err != nil {
			return err
		}
	}
	if compounds := get(value, "mandatoryCompounds"); compounds != nil {
		if err := validateCompounds(compounds, false); err != nil {
			return err
		}
	}
	if byClimate := get(value, "allowedCompoundsByClimate"); byClimate != nil {
		m, ok := byClimate.(map[string]any)
		if !ok {
			return errors.New("event.rules.allowedCompoundsByClimate")
		}
		for _, bucket := range sortedKeys(m) {
			if err := check(validBucket(bucket), "event.rules.allowedCompoundsByClimate bucket"); err != nil {
				return err
			}
			if err := validateCompounds(m[bucket], true); err != nil {
				return err
			}
		}
	}
	if !has(value, "driverLimits") {
		return nil
	}
	return validateDriverLimits(get(value, "driverLimits"))
}

func lapWindows(windows []any, field string) error {
	for _, window := range windows {
		from, ok := asU64(get(window, "fromLap"))
		if !ok {
			return errors.New(field + ".fromLap")
		}
		to, ok := asU64(get(window, "toLap"))
		if !ok {
			return errors.New(field + ".toLap")
		}
		if err := check(from > 0 && from <= to && to < 100_000, field); err != nil {
			return err
		}
	}
	return nil
}

func optionalInteger(value any, field string) (*uint64, error) {
	v := get(value, field)
	if v == nil {
		return nil, nil
	}
	n, ok := asU64(v)
	if !ok {
		return nil, errors.New("event.rules." + field)
	}
	return &n, nil
}

var compounds = []string{"soft", "medium", "hard", "wet"}

func validCompound(s string) bool { return slices.Contains(compounds, s) }
func validBucket(s string) bool   { return s == "dry" || s == "humid" || s == "wet" }

func validateCompounds(v any, required bool) error {
	list, ok := v.([]any)
	if !ok {
		return errors.New("event.rules compounds must be a list")
	}
	if err := check(!required || len(list) > 0, "event.rules compounds"); err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, inner := range list {
		compound, ok := inner.(string)
		if !ok {
			return errors.New("event.rules compound must be a string")
		}
		if err := check(validCompound(compound), "event.rules compound"); err != nil {
			return err
		}
		if err := check(!seen[compound], "event.rules duplicate compound"); err != nil {
			return err
		}
		seen[compound] = true
	}
	return nil
}

func validateDriverLimits(v any) error {
	limits, ok := v.(map[string]any)
	if !ok {
		return errors.New("event.rules.driverLimits")
	}
	for _, id := range sortedKeys(limits) {
		limit := limits[id]
		if err := check(strings.TrimSpace(id) != "" && isObject(limit), "event.rules.driverLimits"); err != nil {
			return err
		}
		minimum, err := optionalInteger(limit, "minLaps")
		if err != nil {
			return err
		}
		maximum, err := optionalInteger(limit, "maxLaps")
		if err != nil {
			return err
		}
		if minimum != nil && maximum != nil {
			if err := check(*minimum <= *maximum, "event.rules.driverLimits lap range"); err != nil {
				return err
			}
		}
		for _, field := range []string{"maxContinuousTimeSeconds", "maxTotalTimeSeconds"} {
			if !has(limit, field) {
				continue
			}
			seconds, ok := asF64(get(limit, field))
			if !ok {
				return errors.New("event.rules.driverLimits." + field)
			}
			if err := check(finite(seconds) && seconds > 0, "event.rules.driverLimits seconds"); err != nil {
				return err
			}
		}
		if has(limit, "unavailable") {
			windows, ok := get(limit, "unavailable").([]any)
			if !ok {
				return errors.New("event.rules.driverLimits.unavailable")
			}
			if err := lapWindows(windows, "event.rules.driverLimits.unavailable"); err != nil {
				return err
			}
		}
		if has(limit, "unavailableTime") {
			windows, ok := get(limit, "unavailableTime").([]any)
			if !ok {
				return errors.New("event.rules.driverLimits.unavailableTime")
			}
			for _, window := range windows {
				from, ok := asF64(get(window, "fromSeconds"))
				if !ok {
					return errors.New("event.rules.driverLimits.unavailableTime.fromSeconds")
				}
				to, ok := asF64(get(window, "toSeconds"))
				if !ok {
					return errors.New("event.rules.driverLimits.unavailableTime.toSeconds")
				}
				if err := check(finite(from) && finite(to) && from >= 0 && from < to, "event.rules.driverLimits.unavailableTime"); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func validateInventory(inventory any) error {
	if err := collection(inventory, false); err != nil {
		return err
	}
	if err := collection(get(inventory, "sets"), true); err != nil {
		return err
	}
	if err := collection(get(inventory, "byCompound"), false); err != nil {
		return err
	}
	for _, set := range arr(get(inventory, "sets")) {
		raw, compound := get(set, "compoundRaw"), get(set, "compound")
		if err := check(raw != nil || compound != nil, "tyre.compound"); err != nil {
			return err
		}
		if raw != nil {
			n, ok := asU64(raw)
			if err := check(ok && n <= 2, "compoundRaw"); err != nil {
				return err
			}
		}
		if compound != nil {
			if err := check(nonempty(compound), "compound"); err != nil {
				return err
			}
		}
		count, ok := asI64(get(set, "count"))
		if err := check(ok && count > 0, "tyre.count"); err != nil {
			return err
		}
		if err := check(slices.Contains(presences, str(get(set, "presence"))), "tyre.presence"); err != nil {
			return err
		}
		if err := documentProvenance(get(set, "provenance")); err != nil {
			return err
		}
	}
	counts := object(get(inventory, "byCompound"))
	for _, compound := range sortedKeys(counts) {
		count, ok := asI64(counts[compound])
		if err := check(strings.TrimSpace(compound) != "" && ok && count >= 0, "byCompound"); err != nil {
			return err
		}
	}
	return nil
}

var (
	planningOverrides = []string{"fuel_per_lap_liters", "ve_per_lap_percent", "base_pace_seconds", "tank_liters",
		"pit_loss_seconds", "tyre_life_laps", "degradation_per_lap_seconds", "saving_fuel_per_lap",
		"saving_time_cost_per_lap", "reserve_laps"}
	positiveOverrides = []string{"fuel_per_lap_liters", "ve_per_lap_percent", "base_pace_seconds", "tank_liters", "tyre_life_laps"}
)

func validatePlanning(event any) error {
	combination := get(event, "combination")
	if combination != nil {
		if err := collection(get(combination, "sessions"), true); err != nil {
			return err
		}
		for _, session := range arr(get(combination, "sessions")) {
			included := get(session, "included")
			_, isBool := included.(bool)
			if err := check(included == nil || isBool, "session.included"); err != nil {
				return err
			}
		}
		if err := check(nonempty(get(combination, "combinationId")), "combinationId"); err != nil {
			return err
		}
		if _, err := uniqueIDs(arr(get(combination, "sessions")), "sessionId"); err != nil {
			return err
		}
	}
	inputs := get(event, "planningInputs")
	if err := collection(inputs, false); err != nil {
		return err
	}
	if err := collection(get(inputs, "overrides"), false); err != nil {
		return err
	}
	overrides := object(get(inputs, "overrides"))
	for _, field := range sortedKeys(overrides) {
		value := overrides[field]
		if err := check(slices.Contains(planningOverrides, field), "planning override"); err != nil {
			return err
		}
		if _, err := requireNumber(get(value, "value"), 0, slices.Contains(positiveOverrides, field)); err != nil {
			return err
		}
		if err := check(str(get(value, "presence")) == "valid", "override.presence"); err != nil {
			return err
		}
		kind := str(get(value, "provenance", "kind"))
		if err := check(kind == "manual" || kind == "reference", "override.provenance"); err != nil {
			return err
		}
		if err := projectionProvenance(get(value, "provenance")); err != nil {
			return err
		}
		if err := projectionConfidence(get(value, "confidence")); err != nil {
			return err
		}
	}
	projection := get(inputs, "projection")
	if projection == nil {
		return nil
	}
	if err := check(str(get(projection, "contractVersion")) == "strategyinputprojection.v2", "projection.contractVersion"); err != nil {
		return err
	}
	if _, err := timestamp(get(projection, "generatedAt")); err != nil {
		return err
	}
	if err := check(nonempty(get(projection, "computationVersion")), "projection.computationVersion"); err != nil {
		return err
	}
	if err := collection(get(projection, "sourceSessions"), true); err != nil {
		return err
	}
	if err := check(combination != nil && str(get(projection, "combinationId")) == str(get(combination, "combinationId")), "projection.combination"); err != nil {
		return err
	}
	included := map[string]bool{}
	for _, session := range arr(get(combination, "sessions")) {
		if get(session, "included") == true {
			included[str(get(session, "sessionId"))] = true
		}
	}
	sources := arr(get(projection, "sourceSessions"))
	selected := len(included) == len(sources)
	for _, source := range sources {
		selected = selected && included[str(source)]
	}
	if err := check(selected, "projection.selection"); err != nil {
		return err
	}
	return validateProjectionContract(projection)
}

func projectionConfidence(v any) error {
	sample := get(v, "sampleSize")
	n, ok := asI64(sample)
	if err := check(sample == nil || (ok && n >= 0), "sampleSize"); err != nil {
		return err
	}
	if err := check(str(get(v, "computationVersion")) != "", "computationVersion"); err != nil {
		return err
	}
	lower, haveLower := asF64(get(v, "rangeLower"))
	upper, haveUpper := asF64(get(v, "rangeUpper"))
	if haveLower && haveUpper {
		return check(lower <= upper, "confidence.range")
	}
	return nil
}

// ValidateWeather comprueba un escenario weatherscenario.v1.
func ValidateWeather(scenario any) error {
	if err := check(str(get(scenario, "contractVersion")) == "weatherscenario.v1", "weather.contractVersion"); err != nil {
		return err
	}
	id := str(get(scenario, "scenarioId"))
	if err := check(id != "" && len(id) <= 128, "scenarioId"); err != nil {
		return err
	}
	if err := check(str(get(scenario, "combinationId")) != "", "weather.combinationId"); err != nil {
		return err
	}
	generated, err := timestamp(get(scenario, "generatedAt"))
	if err != nil {
		return err
	}
	_, offset := generated.Zone()
	if err := check(offset == 0 && strings.HasSuffix(str(get(scenario, "generatedAt")), "Z"), "weather UTC"); err != nil {
		return err
	}
	nodes := arr(get(scenario, "nodes"))
	if err := check(len(nodes) == 5, "weather.nodes"); err != nil {
		return err
	}
	for i, progress := range []string{"START", "25", "50", "75", "FINISH"} {
		node := nodes[i]
		if err := check(str(get(node, "progress")) == progress, "weather.progress"); err != nil {
			return err
		}
		rain, err := requireNumber(get(node, "rainChance"), 0, false)
		if err != nil {
			return err
		}
		if err := check(rain <= 100, "rainChance"); err != nil {
			return err
		}
		if err := check(slices.Contains([]string{"clear", "light_clouds", "mostly_cloudy", "overcast", "partially_cloudy", "drizzle"}, str(get(node, "sky"))), "sky"); err != nil {
			return err
		}
		for _, field := range []string{"airTempC", "trackTempC"} {
			n, ok := asF64(get(node, field))
			if err := check(ok && finite(n), field); err != nil {
				return err
			}
		}
	}
	if err := check(str(get(scenario, "provenance", "source")) != "", "weather.source"); err != nil {
		return err
	}
	fresh, err := timestamp(get(scenario, "provenance", "freshUntil"))
	if err != nil {
		return err
	}
	captured, err := timestamp(get(scenario, "provenance", "capturedAt"))
	if err != nil {
		return err
	}
	return check(fresh.After(captured), "freshUntil")
}

func validateMigration(meta any) error {
	if err := check(nonempty(get(meta, "sourceFingerprint")) && nonempty(get(meta, "journalId")), "migration identity"); err != nil {
		return err
	}
	if _, err := timestamp(get(meta, "migratedAt")); err != nil {
		return err
	}
	if err := check(slices.Contains([]string{"backed_up", "committed", "rolled_back"}, str(get(meta, "status"))), "migration.status"); err != nil {
		return err
	}
	sources := arr(get(meta, "sources"))
	if err := check(len(sources) > 0, "migration.sources"); err != nil {
		return err
	}
	for _, source := range sources {
		present := get(source, "present")
		_, isBool := present.(bool)
		if err := check(present == nil || isBool, "source.present"); err != nil {
			return err
		}
		if raw := get(source, "raw"); raw != nil {
			if err := base64Backup(raw); err != nil {
				return err
			}
		}
		if err := check(nonempty(get(source, "key")), "source.key"); err != nil {
			return err
		}
		if err := check(present == true || str(get(source, "raw")) == "", "absent source bytes"); err != nil {
			return err
		}
	}
	for _, journal := range arr(get(meta, "supersededJournals")) {
		if err := check(nonempty(get(journal, "sourceFingerprint")) && nonempty(get(journal, "journalId")) && len(arr(get(journal, "sources"))) > 0, "superseded journal"); err != nil {
			return err
		}
		if _, err := timestamp(get(journal, "backedUpAt")); err != nil {
			return err
		}
	}
	return nil
}

func collection(v any, list bool) error {
	var ok bool
	if list {
		_, ok = v.([]any)
	} else {
		ok = isObject(v)
	}
	return check(v == nil || ok, "forma JSON de colección")
}

func textValue(v any) error { return check(v == nil || isString(v), "valor de texto") }

func base64Backup(v any) error {
	if list, ok := v.([]any); ok {
		for _, b := range list {
			n, ok := asU64(b)
			if !ok || n > 255 {
				return check(false, "backup byte array")
			}
		}
		return nil
	}
	text, ok := v.(string)
	if !ok {
		return errors.New("backup base64 requerido")
	}
	symbols := []byte(strings.NewReplacer("\r", "", "\n", "").Replace(text))
	if err := check(len(symbols)%4 == 0, "longitud base64"); err != nil {
		return err
	}
	padding := 0
	for padding < len(symbols) && symbols[len(symbols)-1-padding] == '=' {
		padding++
	}
	if err := check(padding <= 2, "padding base64"); err != nil {
		return err
	}
	for _, c := range symbols[:len(symbols)-padding] {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '+' || c == '/') {
			return check(false, "alfabeto base64")
		}
	}
	return nil
}
