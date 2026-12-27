package strategy

import (
	"slices"
	"strings"
)

// Comprobaciones de un documento V2, en el orden de document.Validate.

// ValidateDocument comprueba un documento V2 ya leído.
func ValidateDocument(doc any) error {
	return fields(func(c *validator) { c.document(doc) })
}

func (c *validator) document(doc any) {
	c.check(str(get(doc, "contractVersion")) == "strategy.v2", "contractVersion")
	schema := str(get(doc, "schemaVersion"))
	c.check(slices.Contains([]string{SchemaVersionV2, SchemaVersionV2Rules, SchemaVersionV2Plan}, schema), "schemaVersion")
	c.timestamp(get(doc, "generatedAt"))
	events := get(doc, "events")
	c.check(events == nil || arr(events) != nil, "events")
	ids := c.uniqueIDs(arr(events), "id")
	for _, event := range arr(events) {
		c.event(event, schema)
	}
	if active := get(doc, "activeEventId"); active != nil {
		c.check(ids[str(active)], "activeEventId")
	}
	if meta := get(doc, "migrationMeta"); meta != nil {
		c.migration(meta)
	}
	for _, archive := range arr(get(doc, "migrationArchives")) {
		c.check(nonempty(get(archive, "journalId")), "archive.journalId")
		c.timestamp(get(archive, "archivedAt"))
		archivedSchema, ok := get(archive, "schemaVersion").(string)
		if !ok {
			archivedSchema = SchemaVersionV2
		}
		c.document(map[string]any{
			"contractVersion": "strategy.v2", "schemaVersion": archivedSchema,
			"generatedAt": get(archive, "generatedAt"), "events": get(archive, "events"), "activeEventId": get(archive, "activeEventId"),
		})
	}
}

func (c *validator) event(event any, schema string) {
	if rules := get(event, "rules"); rules != nil {
		c.check(schema == SchemaVersionV2Rules || schema == SchemaVersionV2Plan, "event.rules requires schemaVersion 2.1.0 or later")
		c.eventRules(rules)
	}
	c.texts(event, "name", "source", "track", "cls", "fillMode", "seriesId", "team", "teamMode")
	for _, field := range []string{"drivers", "strategies", "weatherScenarios"} {
		c.list(get(event, field))
	}
	c.dict(get(event, "availability"))
	if raw := get(event, "rawLegacy"); raw != nil {
		c.base64Backup(raw)
	}
	for _, field := range []string{"name", "source", "track", "cls", "durationMin", "startAt", "tankLiters", "pitLossSeconds", "fillMode"} {
		c.sourced(get(event, field))
	}
	for _, field := range []string{"seriesId", "team", "teamMode", "lastOpenedAt"} {
		if get(event, field) != nil {
			c.sourced(get(event, field))
		}
	}
	c.check(nonempty(get(event, "name", "value")), "event.name")
	c.check(slices.Contains([]string{"custom", "series", "roster"}, str(get(event, "source", "value"))), "event.source")
	if get(event, "seriesId") != nil {
		c.check(nonempty(get(event, "seriesId", "value")), "seriesId")
	}
	duration, ok := asI64(get(event, "durationMin", "value"))
	c.check(ok && duration > 0, "durationMin entero positivo")
	c.number(get(event, "tankLiters", "value"), 0, true)
	c.number(get(event, "pitLossSeconds", "value"), 0, false)
	c.check(str(get(event, "fillMode", "value")) == "manual", "fillMode")
	if get(event, "teamMode") != nil {
		mode := str(get(event, "teamMode", "value"))
		c.check(mode == "solo" || mode == "team", "teamMode")
	}
	for _, field := range []string{"startAt", "lastOpenedAt"} {
		if at := get(event, field, "value"); at != nil {
			c.timestamp(at)
		}
	}
	drivers := arr(get(event, "drivers"))
	driverIDs := c.uniqueIDs(drivers, "id")
	orders := map[uint64]bool{}
	for _, driver := range drivers {
		c.dict(get(driver, "rawExtra"))
		order, ok := asU64(get(driver, "order"))
		c.need(ok, "driver.order entero requerido")
		c.check(order < uint64(len(drivers)) && !orders[order], "driver.order")
		orders[order] = true
		for _, field := range []string{"name", "ini", "color", "cls"} {
			if get(driver, field) != nil {
				c.texts(driver, field)
				c.sourced(get(driver, field))
			}
		}
	}
	variants := arr(get(event, "strategies"))
	variantIDs := c.uniqueIDs(variants, "id")
	for _, variant := range variants {
		c.variant(variant, driverIDs)
	}
	if active := get(event, "activeStrategyId"); active != nil {
		c.check(variantIDs[str(active)], "activeStrategyId")
	}
	availability := object(get(event, "availability"))
	for _, id := range sortedKeys(availability) {
		c.availability(availability[id], driverIDs[id])
	}
	c.inventory(get(event, "tyreInventory"))
	c.planning(event)
	scenarios := arr(get(event, "weatherScenarios"))
	c.check(len(scenarios) <= 16, "weatherScenarios length")
	seen := map[string]bool{}
	for _, weighted := range scenarios {
		c.number(get(weighted, "weight"), 0, true)
		scenario := get(weighted, "scenario")
		c.weather(scenario)
		id := str(get(scenario, "scenarioId"))
		c.check(!seen[id], "scenario duplicate")
		seen[id] = true
		if combination := get(event, "combination"); combination != nil {
			c.check(str(get(scenario, "combinationId")) == str(get(combination, "combinationId")), "scenario.combination")
		}
	}
}

func (c *validator) variant(variant any, driverIDs map[string]bool) {
	text := []string{"name", "note", "mode", "state"}
	c.texts(variant, text...)
	for _, field := range []string{"overrides", "tyres"} {
		c.dict(get(variant, field))
	}
	for _, field := range text {
		c.sourced(get(variant, field))
	}
	c.check(nonempty(get(variant, "name", "value")), "variant.name")
	c.check(slices.Contains([]string{"dry", "wet", "eco", "humid"}, str(get(variant, "mode", "value"))), "variant.mode")
	state := str(get(variant, "state", "value"))
	c.check(state == "draft" || state == "ok", "variant.state")
	order := arr(get(variant, "order"))
	c.check(len(order) > 0, "variant.order")
	seen := map[string]bool{}
	for _, v := range order {
		id := str(v)
		c.check(driverIDs[id] && !seen[id], "variant.driver")
		seen[id] = true
	}
}

func (c *validator) availability(windows any, known bool) {
	list := c.list(windows)
	c.check(known, "availability.driver")
	var ranges [][2]int64
	for _, window := range list {
		state := str(get(window, "state"))
		c.check(state == "ok" || state == "no", "availability.state")
		from, ok := asI64(get(window, "from"))
		c.need(ok, "availability.from")
		to, ok := asI64(get(window, "to"))
		c.need(ok, "availability.to")
		c.check(from >= 0 && from < to && to <= 1440, "availability.range")
		c.check(!slices.ContainsFunc(ranges, func(r [2]int64) bool { return from < r[1] && r[0] < to }), "availability.overlap")
		ranges = append(ranges, [2]int64{from, to})
	}
}

func (c *validator) eventRules(rules any) {
	c.sourced(rules)
	value := get(rules, "value")
	c.check(isObject(value), "event.rules.value")
	minimum := c.optionalInteger(value, "minPitStops")
	maximum := c.optionalInteger(value, "maxPitStops")
	c.check(minimum == nil || maximum == nil || *minimum <= *maximum, "event.rules pit stop range")
	if windows := get(value, "requiredWindows"); windows != nil {
		list, ok := windows.([]any)
		c.need(ok, "event.rules.requiredWindows")
		c.check(len(list) <= 16, "event.rules.requiredWindows")
		c.lapWindows(list, "event.rules.requiredWindows")
	}
	if compounds := get(value, "mandatoryCompounds"); compounds != nil {
		c.compounds(compounds, false)
	}
	if byClimate := get(value, "allowedCompoundsByClimate"); byClimate != nil {
		m, ok := byClimate.(map[string]any)
		c.need(ok, "event.rules.allowedCompoundsByClimate")
		for _, bucket := range sortedKeys(m) {
			c.check(validBucket(bucket), "event.rules.allowedCompoundsByClimate bucket")
			c.compounds(m[bucket], true)
		}
	}
	if has(value, "driverLimits") {
		c.driverLimits(get(value, "driverLimits"))
	}
}

func (c *validator) lapWindows(windows []any, field string) {
	for _, window := range windows {
		from, ok := asU64(get(window, "fromLap"))
		c.need(ok, field+".fromLap")
		to, ok := asU64(get(window, "toLap"))
		c.need(ok, field+".toLap")
		c.check(from > 0 && from <= to && to < 100_000, field)
	}
}

func (c *validator) optionalInteger(value any, field string) *uint64 {
	v := get(value, field)
	if v == nil {
		return nil
	}
	n, ok := asU64(v)
	c.need(ok, "event.rules."+field)
	return &n
}

var compounds = []string{"soft", "medium", "hard", "wet"}

func validCompound(s string) bool { return slices.Contains(compounds, s) }
func validBucket(s string) bool   { return s == "dry" || s == "humid" || s == "wet" }

func (c *validator) compounds(v any, required bool) {
	list, ok := v.([]any)
	c.need(ok, "event.rules compounds must be a list")
	c.check(!required || len(list) > 0, "event.rules compounds")
	seen := map[string]bool{}
	for _, inner := range list {
		compound, ok := inner.(string)
		c.need(ok, "event.rules compound must be a string")
		c.check(validCompound(compound), "event.rules compound")
		c.check(!seen[compound], "event.rules duplicate compound")
		seen[compound] = true
	}
}

func (c *validator) driverLimits(v any) {
	limits, ok := v.(map[string]any)
	c.need(ok, "event.rules.driverLimits")
	const field = "event.rules.driverLimits"
	for _, id := range sortedKeys(limits) {
		limit := limits[id]
		c.check(strings.TrimSpace(id) != "" && isObject(limit), field)
		minimum := c.optionalInteger(limit, "minLaps")
		maximum := c.optionalInteger(limit, "maxLaps")
		c.check(minimum == nil || maximum == nil || *minimum <= *maximum, field+" lap range")
		for _, name := range []string{"maxContinuousTimeSeconds", "maxTotalTimeSeconds"} {
			if !has(limit, name) {
				continue
			}
			seconds, ok := asF64(get(limit, name))
			c.need(ok, field+"."+name)
			c.check(finite(seconds) && seconds > 0, field+" seconds")
		}
		if has(limit, "unavailable") {
			windows, ok := get(limit, "unavailable").([]any)
			c.need(ok, field+".unavailable")
			c.lapWindows(windows, field+".unavailable")
		}
		if has(limit, "unavailableTime") {
			windows, ok := get(limit, "unavailableTime").([]any)
			c.need(ok, field+".unavailableTime")
			for _, window := range windows {
				from, ok := asF64(get(window, "fromSeconds"))
				c.need(ok, field+".unavailableTime.fromSeconds")
				to, ok := asF64(get(window, "toSeconds"))
				c.need(ok, field+".unavailableTime.toSeconds")
				c.check(finite(from) && finite(to) && from >= 0 && from < to, field+".unavailableTime")
			}
		}
	}
}

func (c *validator) inventory(inventory any) {
	c.dict(inventory)
	sets := c.list(get(inventory, "sets"))
	c.dict(get(inventory, "byCompound"))
	for _, set := range sets {
		raw, compound := get(set, "compoundRaw"), get(set, "compound")
		c.check(raw != nil || compound != nil, "tyre.compound")
		if raw != nil {
			n, ok := asU64(raw)
			c.check(ok && n <= 2, "compoundRaw")
		}
		c.check(compound == nil || nonempty(compound), "compound")
		count, ok := asI64(get(set, "count"))
		c.check(ok && count > 0, "tyre.count")
		c.check(slices.Contains(presences, str(get(set, "presence"))), "tyre.presence")
		c.provenance(get(set, "provenance"))
	}
	counts := object(get(inventory, "byCompound"))
	for _, compound := range sortedKeys(counts) {
		count, ok := asI64(counts[compound])
		c.check(strings.TrimSpace(compound) != "" && ok && count >= 0, "byCompound")
	}
}

var (
	planningOverrides = []string{"fuel_per_lap_liters", "ve_per_lap_percent", "base_pace_seconds", "tank_liters",
		"pit_loss_seconds", "tyre_life_laps", "degradation_per_lap_seconds", "saving_fuel_per_lap",
		"saving_time_cost_per_lap", "reserve_laps"}
	positiveOverrides = []string{"fuel_per_lap_liters", "ve_per_lap_percent", "base_pace_seconds", "tank_liters", "tyre_life_laps"}
)

func (c *validator) planning(event any) {
	combination := get(event, "combination")
	if combination != nil {
		sessions := c.list(get(combination, "sessions"))
		for _, session := range sessions {
			c.boolean(get(session, "included"), "session.included")
		}
		c.check(nonempty(get(combination, "combinationId")), "combinationId")
		c.uniqueIDs(sessions, "sessionId")
	}
	inputs := get(event, "planningInputs")
	c.dict(inputs)
	overrides := c.dict(get(inputs, "overrides"))
	for _, field := range sortedKeys(overrides) {
		value := overrides[field]
		c.check(slices.Contains(planningOverrides, field), "planning override")
		c.number(get(value, "value"), 0, slices.Contains(positiveOverrides, field))
		c.check(str(get(value, "presence")) == "valid", "override.presence")
		kind := str(get(value, "provenance", "kind"))
		c.check(kind == "manual" || kind == "reference", "override.provenance")
		c.source(get(value, "provenance"))
		c.confidence(get(value, "confidence"))
	}
	projection := get(inputs, "projection")
	if projection == nil {
		return
	}
	c.check(str(get(projection, "contractVersion")) == "strategyinputprojection.v2", "projection.contractVersion")
	c.timestamp(get(projection, "generatedAt"))
	c.check(nonempty(get(projection, "computationVersion")), "projection.computationVersion")
	sources := c.list(get(projection, "sourceSessions"))
	c.check(combination != nil && str(get(projection, "combinationId")) == str(get(combination, "combinationId")), "projection.combination")
	included := map[string]bool{}
	for _, session := range arr(get(combination, "sessions")) {
		if get(session, "included") == true {
			included[str(get(session, "sessionId"))] = true
		}
	}
	selected := len(included) == len(sources)
	for _, source := range sources {
		selected = selected && included[str(source)]
	}
	c.check(selected, "projection.selection")
	c.projectionContract(projection)
}

// ValidateWeather comprueba un escenario weatherscenario.v1.
func ValidateWeather(scenario any) error {
	return fields(func(c *validator) { c.weather(scenario) })
}

func (c *validator) weather(scenario any) {
	c.check(str(get(scenario, "contractVersion")) == "weatherscenario.v1", "weather.contractVersion")
	id := str(get(scenario, "scenarioId"))
	c.check(id != "" && len(id) <= 128, "scenarioId")
	c.check(str(get(scenario, "combinationId")) != "", "weather.combinationId")
	generated := c.timestamp(get(scenario, "generatedAt"))
	_, offset := generated.Zone()
	c.check(offset == 0 && strings.HasSuffix(str(get(scenario, "generatedAt")), "Z"), "weather UTC")
	nodes := arr(get(scenario, "nodes"))
	c.check(len(nodes) == 5, "weather.nodes")
	for i, progress := range []string{"START", "25", "50", "75", "FINISH"} {
		var node any
		if i < len(nodes) {
			node = nodes[i]
		}
		c.check(str(get(node, "progress")) == progress, "weather.progress")
		c.check(c.number(get(node, "rainChance"), 0, false) <= 100, "rainChance")
		c.check(slices.Contains([]string{"clear", "light_clouds", "mostly_cloudy", "overcast", "partially_cloudy", "drizzle"}, str(get(node, "sky"))), "sky")
		for _, field := range []string{"airTempC", "trackTempC"} {
			n, ok := asF64(get(node, field))
			c.check(ok && finite(n), field)
		}
	}
	c.check(str(get(scenario, "provenance", "source")) != "", "weather.source")
	fresh := c.timestamp(get(scenario, "provenance", "freshUntil"))
	captured := c.timestamp(get(scenario, "provenance", "capturedAt"))
	c.check(fresh.After(captured), "freshUntil")
}

func (c *validator) migration(meta any) {
	c.check(nonempty(get(meta, "sourceFingerprint")) && nonempty(get(meta, "journalId")), "migration identity")
	c.timestamp(get(meta, "migratedAt"))
	c.check(slices.Contains([]string{"backed_up", "committed", "rolled_back"}, str(get(meta, "status"))), "migration.status")
	sources := arr(get(meta, "sources"))
	c.check(len(sources) > 0, "migration.sources")
	for _, source := range sources {
		present := get(source, "present")
		c.boolean(present, "source.present")
		if raw := get(source, "raw"); raw != nil {
			c.base64Backup(raw)
		}
		c.check(nonempty(get(source, "key")), "source.key")
		c.check(present == true || str(get(source, "raw")) == "", "absent source bytes")
	}
	for _, journal := range arr(get(meta, "supersededJournals")) {
		c.check(nonempty(get(journal, "sourceFingerprint")) && nonempty(get(journal, "journalId")) && len(arr(get(journal, "sources"))) > 0, "superseded journal")
		c.timestamp(get(journal, "backedUpAt"))
	}
}

func (c *validator) base64Backup(v any) {
	if list, ok := v.([]any); ok {
		for _, b := range list {
			n, ok := asU64(b)
			c.check(ok && n <= 255, "backup byte array")
		}
		return
	}
	text, ok := v.(string)
	c.need(ok, "backup base64 requerido")
	symbols := strings.NewReplacer("\r", "", "\n", "").Replace(text)
	c.check(len(symbols)%4 == 0, "longitud base64")
	data := strings.TrimRight(symbols, "=")
	c.check(len(symbols)-len(data) <= 2, "padding base64")
	c.check(strings.Trim(data, "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/") == "", "alfabeto base64")
}
