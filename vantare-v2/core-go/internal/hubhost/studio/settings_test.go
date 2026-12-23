package studio

// Port de studio_additional_tests.rs, table_preset_tests.rs y las pruebas de
// studio_settings.rs y widget_settings.rs.

import (
	"os"
	"strconv"
	"strings"
	"testing"

	"vantare/core/internal/domain"
)

// stored es una instancia con esos ajustes, con sus bytes.
func stored(t testing.TB, settings string) fields {
	t.Helper()
	return fields{"settings": []byte(settings)}
}

func patchOf(t testing.TB, data string) settingsPatch {
	t.Helper()
	p, err := parseSettingsPatch([]byte(data))
	if err != nil {
		t.Fatalf("%v: %s", err, data)
	}
	return p
}

// written aplica el parche y devuelve los ajustes guardados y si cambiaron.
func written(t testing.TB, f fields, patch string) (map[string]any, bool) {
	t.Helper()
	changed, err := writeSettings(f, patchOf(t, patch), pro)
	if err != nil {
		t.Fatal(err, patch)
	}
	return object0(t, tree(t, string(f["settings"]))), changed
}

func TestAdditionalControlsKeepInternalAndUnknownRawMembers(t *testing.T) {
	for _, c := range [][2]string{
		{`{"kind":"broadcast-tower","rowCount":99,"showSof":true,"future": {"z":  1.00}}`, `{"kind":"broadcast-tower","driverCarousel":true}`},
		{`{"kind":"delta-trace","reference":"best","showSectors":false,"showTrackMap":false,"future": {"z":  1.00}}`, `{"kind":"delta-trace","windowSeconds":8}`},
		{`{"kind":"session-alerts","companionFor":"opaque-parent","style":"neo","future": {"z":  1.00}}`, `{"kind":"session-alerts","soundZero":true}`},
		{`{"kind":"car-damage-visual","view":"car","showPercent":false,"future": {"z":  1.00}}`, `{"kind":"car-damage-visual","showAero":false}`},
		{`{"kind":"car-damage-numbers","future": {"z":  1.00}}`, `{"kind":"car-damage-numbers","showTyres":false}`},
		{`{"kind":"input-telemetry","historySeconds":2,"future": {"z":  1.00}}`, `{"kind":"input-telemetry","showClutch":true}`},
		{`{"kind":"racing-flags","contentVersion":0,"textColor":"#000000","future": {"z":  1.00}}`, `{"kind":"racing-flags","hideWhenGreen":true}`},
	} {
		f := stored(t, c[0])
		original, err := parseObject(f["settings"])
		if err != nil {
			t.Fatal(err)
		}
		if _, changed := written(t, f, c[1]); !changed {
			t.Fatal("sin cambio", c[1])
		}
		saved, err := object(f, "settings")
		if err != nil {
			t.Fatal(err)
		}
		kind, err := read[WidgetKind](saved, "kind")
		if err != nil {
			t.Fatal(err)
		}
		typed, err := typedSettings(kind, saved)
		if err != nil || strings.Contains(marshal(t, &typed), "future") {
			t.Fatal(err)
		}
		selected := patchOf(t, c[1]).fields
		for key, value := range original {
			if _, ok := selected[key]; key != "kind" && !ok && string(saved[key]) != string(value) {
				t.Fatal(key, string(saved[key]))
			}
		}
	}
}

func TestStaleWrongKindMissingRightsAndProtectedSettingsNeverWrite(t *testing.T) {
	m, path := fixture(t)
	document := layout(t, path)
	object0(t, at(document, "instances", 0))["settings"] = map[string]any{"kind": "radar", "showPhrases": true}
	bytes := replace(t, path, document)
	before := m.view(pro)
	hide := setting(t, `{"kind":"radar","showPhrases":false}`)
	refused(t, m, setting(t, `{"kind":"broadcast-tower","rowCount":3}`), before.Revision, pro, "denied")
	refused(t, m, hide, before.Revision, nil, "denied")
	unchanged(t, path, bytes)
	changed := bytes + " "
	write(t, path, []byte(changed))
	for range 2 {
		refused(t, m, hide, before.Revision, pro, "studioConflict")
		unchanged(t, path, changed)
	}
	object0(t, at(document, "instances", 0))["settings"] = map[string]any{"kind": "radar", "showPhrases": "bad"}
	protected := replace(t, path, document)
	refused(t, m, hide, hash(protected), pro, "protected")
	unchanged(t, path, protected)
}

func TestOutOfRangeControlsAreDeniedWithoutChangingBytes(t *testing.T) {
	for _, c := range [][2]string{
		{"broadcast-tower", `{"kind":"broadcast-tower","rowCount":99}`},
		{"session-alerts", `{"kind":"session-alerts","volume":71}`},
	} {
		m, path := fixture(t)
		document := layout(t, path)
		object0(t, at(document, "instances", 0))["settings"] = map[string]any{"kind": c[0]}
		bytes := replace(t, path, document)
		refused(t, m, setting(t, c[1]), m.view(pro).Revision, pro, "denied")
		unchanged(t, path, bytes)
		if len(m.undo) != 0 {
			t.Fatal("historial")
		}
	}
}

func TestFlagColorVersionIsPersistedOnlyWithAnExplicitColorEdit(t *testing.T) {
	for _, c := range [][3]string{{"#000000", "#000000", "#000000"}, {"#ABCDEF", "#A1b2C3", "#a1b2c3"}} {
		m, path := fixture(t)
		document := layout(t, path)
		object0(t, at(document, "instances", 0))["settings"] = map[string]any{
			"kind": "racing-flags", "contentVersion": 0, "textColor": c[0], "hideWhenGreen": false}
		bytes := replace(t, path, document)
		before := m.view(pro)
		shown := strings.ToLower(c[0])
		if c[0] == "#000000" {
			shown = domain.DefaultRacingFlagsSettings().TextColor
		}
		color := func(v View) string { return v.Instances[0].Settings.Value.(domain.RacingFlagsSettings).TextColor }
		if color(before) != shown {
			t.Fatal(color(before))
		}
		unchanged(t, path, bytes)
		other := apply(t, m, setting(t, `{"kind":"racing-flags","hideWhenGreen":true}`), before.Revision, pro)
		saved := object0(t, at(layout(t, path), "instances", 0, "settings"))
		if saved["contentVersion"] != 0.0 || saved["textColor"] != c[0] {
			t.Fatal(saved)
		}
		colored := apply(t, m, setting(t, `{"kind":"racing-flags","textColor":"`+c[1]+`"}`), other.Revision, pro)
		saved = object0(t, at(layout(t, path), "instances", 0, "settings"))
		if saved["contentVersion"] != 1.0 || saved["textColor"] != c[2] || color(colored) != c[2] || len(m.undo) != 2 {
			t.Fatal(saved, color(colored))
		}
	}
}

func TestSparseWritePreservesUnknownMembersAndTheDiskFormat(t *testing.T) {
	saved, changed := written(t, stored(t, `{"kind":"pedals","gap":2,"vendor":{"raw":42}}`), `{"kind":"pedals","gap":3}`)
	if !changed || saved["gap"] != 3.0 {
		t.Fatal(saved)
	}
	same(t, saved["vendor"], `{"raw":42}`)
	if _, ok := saved["brandVisible"]; ok {
		t.Fatal(saved)
	}
}

func TestUnchangedPatchNeitherSeedsNorChangesBytes(t *testing.T) {
	const raw = `{"kind":"pedals","gap":2,"extra":"untouched"}`
	f := stored(t, raw)
	if _, changed := written(t, f, `{"kind":"pedals","gap":2}`); changed || string(f["settings"]) != raw {
		t.Fatal(string(f["settings"]))
	}
}

func TestAnotherKindAndUnverifiedAccessCannotWrite(t *testing.T) {
	const raw = `{"kind":"pedals"}`
	f := stored(t, raw)
	_, err := writeSettings(f, patchOf(t, `{"kind":"delta","size":"pill"}`), pro)
	failed(t, err, "denied")
	_, err = writeSettings(f, patchOf(t, `{"kind":"pedals","gap":3}`), nil)
	failed(t, err, "denied")
	if string(f["settings"]) != raw {
		t.Fatal(string(f["settings"]))
	}
}

func TestColumnEditsKeepOpaqueNestedFieldsAndIdentity(t *testing.T) {
	f := stored(t, `{"kind":"relative","contentVersion":1,"columns":[{"id":"native-id","metricId":"driverName","enabled":true,"widthPreset":"lg","format":{"mode":"full","maxChars":20,"extension":{"bytes":7}},"style":{"align":"left","future":true},"vendor":12}]}`)
	saved, changed := written(t, f, `{"kind":"relative","columns":[{"metric":"driverName","format":{"maxChars":21}}]}`)
	column := object0(t, at(saved, "columns", 0))
	if !changed || column["id"] != "native-id" || column["vendor"] != 12.0 || column["widthPreset"] != "lg" ||
		at(column, "format", "maxChars") != 21.0 || at(column, "style", "future") != true {
		t.Fatal(column)
	}
	same(t, at(column, "format", "extension"), `{"bytes":7}`)
}

func TestEditingFuelHistoryKeepsSourceAndUnknownBytes(t *testing.T) {
	f := stored(t, `{"kind":"fuel-strategy","contentVersion":1,"source":"virtual-energy","units":"liters","future":{"keep":  1.00}}`)
	written(t, f, `{"kind":"fuel-strategy","historyRows":3}`)
	saved, err := object(f, "settings")
	if err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]string{"source": `"virtual-energy"`, "units": `"liters"`, "future": `{"keep":  1.00}`} {
		if string(saved[key]) != want {
			t.Fatal(key, string(saved[key]))
		}
	}
}

func TestSessionOverrideKeepsInheritedFormatAndCanReturnToInheritance(t *testing.T) {
	f := stored(t, `{"kind":"standings","contentVersion":1,"columns":[{"id":"saved","metricId":"driverName","widthPreset":"lg","format":{"mode":"surname","future":17}}]}`)
	saved, _ := written(t, f, `{"kind":"standings","practiceColumns":[{"metric":"driverName","enabled":false}]}`)
	column := object0(t, at(saved, "practiceColumns", 0))
	if column["id"] != "saved" || column["widthPreset"] != "lg" || at(column, "format", "future") != 17.0 || saved["columns"] == nil {
		t.Fatal(saved)
	}
	saved, changed := written(t, f, `{"kind":"standings","practiceColumns":null}`)
	if _, ok := saved["practiceColumns"]; ok || !changed {
		t.Fatal(saved)
	}
}

func TestLegacyAndOutOfRangeSettingsSaveTheNormalizedStruct(t *testing.T) {
	columns := func(n int) string {
		var all []string
		for i := range n {
			all = append(all, `{"id":"`+strconv.Itoa(i)+`","metricId":"gap"}`)
		}
		return "[" + strings.Join(all, ",") + "]"
	}
	for _, c := range [][2]string{
		{"standings", `{"kind":"standings","rowCount":99,"windowAround":3,"columns":` + columns(13) + `}`},
		{"standings", `{"kind":"standings","designSystem":"vantare","classificationMode":"multiclass"}`},
		{"relative", `{"kind":"relative","designSystem":"eficiencia","columns":` + columns(9) + `}`},
		{"fuel-strategy", `{"kind":"fuel-strategy","designSystem":"vantare"}`},
	} {
		expected := normalized(t, object0(t, tree(t, c[1])), func(v domain.SettingsValue) domain.SettingsValue {
			switch s := v.(type) {
			case domain.StandingsSettings:
				s.Accent = domain.AccentWhite
				return s
			case domain.RelativeSettings:
				s.Accent = domain.AccentWhite
				return s
			case domain.FuelStrategySettings:
				s.Accent = domain.AccentWhite
				return s
			}
			return v
		})
		saved, _ := written(t, stored(t, c[1]), `{"kind":"`+c[0]+`","accent":"white"}`)
		same(t, saved, marshal(t, expected), c[1])
	}
}

func TestFractionalGapUsesTheNativeBytesAndNegativeZeroIsANoop(t *testing.T) {
	const raw = `{"kind":"pedals","gap":0.0}`
	f := stored(t, raw)
	if _, changed := written(t, f, `{"kind":"pedals","gap":-0.0}`); changed || string(f["settings"]) != raw {
		t.Fatal(string(f["settings"]))
	}
	written(t, f, `{"kind":"pedals","gap":2.7}`)
	saved, err := object(f, "settings")
	if err != nil || string(saved["gap"]) != "2.7" {
		t.Fatal(string(saved["gap"]), err)
	}
}

func TestCompleteColumnListsDeleteReorderAndRejectIDCollisions(t *testing.T) {
	const raw = `{"kind":"relative","contentVersion":1,"columns":[{"id":"gap","metricId":"driverName"},{"id":"old","metricId":"position"}]}`
	f := stored(t, raw)
	_, err := writeSettings(f, patchOf(t, `{"kind":"relative","columns":[{"metric":"gap"}]}`), pro)
	failed(t, err, "denied")
	if string(f["settings"]) != raw {
		t.Fatal(string(f["settings"]))
	}
	saved, _ := written(t, stored(t, `{"kind":"relative","contentVersion":1,"columns":[{"id":"p","metricId":"position"},{"id":"d","metricId":"driverName"},{"id":"g","metricId":"gap"}]}`),
		`{"kind":"relative","columns":[{"metric":"gap"},{"metric":"driverName","format":{"maxChars":0}}]}`)
	if len(list(t, saved["columns"])) != 2 || at(saved, "columns", 0, "id") != "g" || at(saved, "columns", 1, "format", "maxChars") != 0.0 {
		t.Fatal(saved)
	}
	duplicated := stored(t, `{"kind":"relative","columns":[{"id":"a","metricId":"gap"},{"id":"b","metricId":"gap"}]}`)
	_, err = writeSettings(duplicated, patchOf(t, `{"kind":"relative","columns":[{"metric":"gap"}]}`), pro)
	failed(t, err, "protected")
}

func TestRemovingMainAndCreatingASessionKeepsUnknownMembers(t *testing.T) {
	f := stored(t, `{"kind":"standings","contentVersion":1,"columns":[{"id":"saved","metricId":"driverName","vendor":{"keep":17},"format":{"mode":"surname","future":42}}]}`)
	saved, changed := written(t, f, `{"kind":"standings","columns":[],"practiceColumns":[{"metric":"driverName"}]}`)
	column := object0(t, at(saved, "practiceColumns", 0))
	if !changed || len(list(t, saved["columns"])) != 0 || column["id"] != "saved" || at(column, "vendor", "keep") != 17.0 ||
		at(column, "format", "future") != 42.0 || at(column, "format", "mode") != "surname" {
		t.Fatal(saved)
	}
}

func TestARealChangeRemovesNativeOmissionsAndExplicitNulls(t *testing.T) {
	for _, c := range [][2]string{
		{"delta", `{"kind":"delta","transparentBackground":false,"brandVisible":null}`},
		{"standings", `{"kind":"standings","contentVersion":1,"practiceColumns":null,"qualifyingColumns":null,"footerSlots":null,"brandVisible":null}`},
	} {
		saved, changed := written(t, stored(t, c[1]), `{"kind":"`+c[0]+`","accent":"white"}`)
		for _, key := range []string{"transparentBackground", "brandVisible", "practiceColumns", "qualifyingColumns", "footerSlots"} {
			if _, ok := saved[key]; ok || !changed {
				t.Fatal(key, saved)
			}
		}
	}
}

func TestRequestingTheNormalizedValueDoesNotRewriteStorage(t *testing.T) {
	const raw = `{"kind":"standings","contentVersion":1,"rowCount":99,"private":  1.00}`
	f := stored(t, raw)
	if _, changed := written(t, f, `{"kind":"standings","rowCount":30}`); changed || string(f["settings"]) != raw {
		t.Fatal(string(f["settings"]))
	}
}

func TestPatchRejectsUnknownFieldsDuplicatesAndFallbackEnums(t *testing.T) {
	for _, data := range []string{
		`{"kind":"delta","brandVisible":false}`, `{"kind":"delta","path":"C:/a"}`,
		`{"kind":"delta","designSystem":"unknown"}`, `{"kind":"delta","style":"unknown"}`,
		`{"kind":"delta","accent":"unknown"}`, `{"kind":"delta","size":"unknown"}`,
		`{"kind":"relative","columns":[{"metric":"driverName","id":"invented"}]}`, `{"kind":"pedals","gap":null}`,
		`{"kind":"pedals","gap":1,"gap":2}`, `{"kind":"relative","columns":[{"metric":"driverName","metric":"gap"}]}`,
		`{"kind":"relative","columns":[{"metric":"driverName","format":{"maxChars":0,"maxChars":1}}]}`,
		`{"kind":"relative","columns":[{"metric":"driverName","enabled":null}]}`,
		`{"kind":"relative","columns":[{"metric":"driverName","format":null}]}`,
		`{"kind":"relative","footerSlots":null}`, `{"kind":"standings","rowCount":1.5}`, `{"kind":"unknown"}`, `{}`,
	} {
		if _, err := parseSettingsPatch([]byte(data)); err == nil {
			t.Error("admitido", data)
		}
	}
}

func TestBoundsAreRejectedInsteadOfNormalizedOnWrite(t *testing.T) {
	for _, data := range []string{`{"kind":"standings","rowCount":1}`, `{"kind":"standings","rowCount":30}`, `{"kind":"standings","columns":null}`} {
		if err := patchOf(t, data).validate(); err != nil {
			t.Error(data, err)
		}
	}
	for _, data := range []string{
		`{"kind":"standings","rowCount":0}`, `{"kind":"standings","rowCount":31}`, `{"kind":"standings","windowAround":3}`,
		`{"kind":"relative","rangeAhead":9}`, `{"kind":"relative","rangeBehind":9}`,
		`{"kind":"fuel-strategy","historyRows":0}`, `{"kind":"fuel-strategy","historyRows":9}`,
		`{"kind":"relative","columns":[{"metric":"driverName","format":{"maxChars":65}}]}`,
		`{"kind":"relative","columns":[{"metric":"driverName"},{"metric":"driverName"}]}`,
		`{"kind":"relative","footerSlots":["time","time"]}`,
		`{"kind":"standings","columns":[{"metric":"carNumber"},{"metric":"safetyRating"}]}`,
		`{"kind":"relative","columns":[{"metric":"lastLap","format":{"display":"compact"}}]}`,
		`{"kind":"relative","columns":[{"metric":"lastLap","format":{"decimals":null}}]}`,
		`{"kind":"standings","columns":[{"metric":"driverName","format":{"display":"compact"}}]}`,
		`{"kind":"standings","columns":[{"metric":"driverName","format":{"decimals":null}}]}`,
	} {
		failed(t, patchOf(t, data).validate(), "denied")
	}
	// Relative no tiene el límite antiguo de siete columnas.
	var columns []string
	for _, metric := range domain.RelativeVantareColumns {
		columns = append(columns, `{"metric":"`+metric+`"}`)
	}
	if len(columns) <= domain.RelativeLegacyEficienciaColumnsMax ||
		patchOf(t, `{"kind":"relative","columns":[`+strings.Join(columns, ",")+`]}`).validate() != nil {
		t.Fatal("siete columnas")
	}
}

// known quita los miembros futuros para comparar con lo que escribe la interfaz.
func known(value, expected map[string]any) map[string]any {
	keep := func(v, sample map[string]any) {
		for key := range v {
			if _, ok := sample[key]; !ok {
				delete(v, key)
			}
		}
	}
	keep(value, expected)
	for _, key := range columnKeys {
		reference, _ := expected[key].([]any)
		actual, _ := value[key].([]any)
		for i := range min(len(reference), len(actual)) {
			column, sample := actual[i].(map[string]any), reference[i].(map[string]any)
			keep(column, sample)
			for _, nested := range []string{"format", "style"} {
				if v, ok := column[nested].(map[string]any); ok {
					keep(v, sample[nested].(map[string]any))
				}
			}
		}
	}
	return value
}

func TestTablePresetsMatchTheInterfaceWriterAndUndoRecoversColumns(t *testing.T) {
	cases := list(t, at(tree(t, native(t, "hub-host/fixtures/studio-table-preset-golden.json")), "cases"))
	if len(cases) != 18 {
		t.Fatal(len(cases))
	}
	for _, c := range cases {
		name, kind, preset := at(c, "name").(string), at(c, "kind").(string), at(c, "size").(string)
		document := map[string]any{"version": 1, "futureRoot": map[string]any{"keep": 41}, "instances": []any{map[string]any{
			"id": "widget-1", "x": 3, "y": 7, "futureInstance": 43, "settings": at(c, "input")}}}
		bytes := marshal(t, document)
		m, path := studioAt(t, bytes)
		before := m.view(free)
		if before.State != Ready {
			t.Fatal(name, before.State)
		}
		order := setting(t, `{"kind":"`+kind+`","tablePreset":"`+preset+`"}`)
		edited := apply(t, m, order, before.Revision, free)
		saved := contents(t, path)
		actual := layout(t, path)
		settings := object0(t, at(actual, "instances", 0, "settings"))
		expected := object0(t, at(c, "expected"))
		same(t, known(object0(t, tree(t, marshal(t, settings))), expected), marshal(t, expected), name)
		if _, ok := settings["tablePreset"]; ok {
			t.Fatal(name)
		}
		if strings.Contains(name, "custom") {
			column := func(key, metric string) map[string]any {
				for _, v := range list(t, settings[key]) {
					if at(v, "metricId") == metric {
						return object0(t, v)
					}
				}
				return nil
			}
			same(t, settings["futureSetting"], `{"keep":11}`)
			driver := column("columns", "driverName")
			same(t, []any{driver["futureColumn"], at(driver, "format", "futureFormat"), at(driver, "style", "futureStyle")},
				`[{"keep":23},{"keep":29},{"keep":31}]`)
			if kind == "standings" {
				for _, key := range columnKeys[1:] {
					inherited := column(key, "driverName")
					same(t, []any{inherited["futureColumn"], at(inherited, "format", "futureFormat")}, `[{"keep":23},{"keep":29}]`)
				}
			}
			if column("columns", "custom-metric") != nil {
				t.Fatal(name, "métrica ajena")
			}
		}
		object0(t, at(actual, "instances", 0))["settings"] = at(c, "input")
		same(t, actual, bytes, name)
		// Repetir la receta no toca un byte ni añade historial.
		repeated := apply(t, m, order, edited.Revision, free)
		if repeated.Revision != edited.Revision {
			t.Fatal(name, "repetir")
		}
		unchanged(t, path, saved)
		if edited.Revision != before.Revision {
			undone := apply(t, m, undo, edited.Revision, free)
			unchanged(t, path, bytes)
			apply(t, m, redo, undone.Revision, free)
			unchanged(t, path, saved)
		}
	}
}

func TestRecipeConflictsUnverifiedAccessAndMixedFieldsNeverWrite(t *testing.T) {
	for _, kind := range []string{"standings", "relative"} {
		for _, extra := range []string{`,"columns":null`, `,"style":"neo"`, ""} {
			bytes := `{"version":1,"instances":[{"id":"widget-1","x":0,"y":0,"settings":{"kind":"` + kind + `"}}]}`
			m, path := studioAt(t, bytes)
			before := m.view(free)
			revision := before.Revision
			if extra == "" {
				revision = strings.Repeat("f", 64)
			}
			order := setting(t, `{"kind":"`+kind+`","tablePreset":"expanded"`+extra+`}`)
			if _, _, err := m.Edit(order, revision, free); err == nil {
				t.Fatal(kind, extra)
			}
			unchanged(t, path, bytes)
			if m.view(free).CanUndo {
				t.Fatal("historial")
			}
			refused(t, m, setting(t, `{"kind":"`+kind+`","tablePreset":"compact"}`), before.Revision, nil, "denied")
			unchanged(t, path, bytes)
		}
	}
}

func TestRecipeNeverRecoversAProtectedDocumentOrChangesEficiencia(t *testing.T) {
	for _, content := range []string{
		"", "{", `{"version":999,"instances":[]}`,
		`{"version":1,"instances":[{"id":"widget-1","x":0,"y":0,"settings":{"kind":"standings","columns":42}}]}`,
		`{"version":1,"instances":[{"id":"widget-1","x":0,"y":0,"settings":{"kind":"standings","designSystem":"eficiencia"}}]}`,
	} {
		m, path := studioAt(t, content)
		dir := strings.TrimSuffix(path, "layout.json")
		entries := func() int {
			all, err := os.ReadDir(dir)
			if err != nil {
				t.Fatal(err)
			}
			return len(all)
		}
		initial := entries()
		before := m.view(pro)
		if _, _, err := m.Edit(setting(t, `{"kind":"standings","tablePreset":"compact"}`), before.Revision, pro); err == nil {
			t.Fatal(content)
		}
		if content != "" {
			unchanged(t, path, content)
		}
		if entries() != initial || m.view(pro).CanUndo {
			t.Fatal(content)
		}
	}
}

func TestTheFiveFamiliesRoundTripTheDomainDefaults(t *testing.T) {
	for _, kind := range []WidgetKind{Standings, Relative, Delta, Pedals, FuelStrategy} {
		native, _ := domain.ParseWidgetKind(string(kind))
		value := domain.DefaultWidgetSettings(native).Normalized()
		saved, err := settingsObject(value)
		if err != nil {
			t.Fatal(err)
		}
		typed, err := typedSettings(kind, saved)
		if err != nil {
			t.Fatal(kind, err)
		}
		want, err := value.MarshalJSON()
		if err != nil {
			t.Fatal(err)
		}
		same(t, &typed, string(want), kind)
	}
}
