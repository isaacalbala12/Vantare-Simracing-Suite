package domain

import (
	"bytes"
	"encoding/json"
	"math"
	"os"
	"reflect"
	"testing"

	"vantare/core/internal/jsonx"
)

const native = "../../../native/"

func canonical(t *testing.T, data []byte) any {
	t.Helper()
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber() // conserva la forma "1.0" frente a "1"
	var v any
	if err := d.Decode(&v); err != nil {
		t.Fatalf("%v: %s", err, data)
	}
	return v
}

func readNative(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(native + path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// El export versionado de la app es el oráculo byte a byte (widget_settings_serde.rs).
func TestWidgetDefaultsRoundTrip(t *testing.T) {
	var doc struct {
		Widgets map[string]struct {
			Settings json.RawMessage `json:"settings"`
		} `json:"widgets"`
	}
	if err := json.Unmarshal(readNative(t, "hub-host/data/widget-defaults.json"), &doc); err != nil {
		t.Fatal(err)
	}
	seen := 0
	for name, widget := range doc.Widgets {
		var settings WidgetSettings
		if err := json.Unmarshal(widget.Settings, &settings); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		got, err := jsonx.Marshal(settings)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(canonical(t, got), canonical(t, widget.Settings)) {
			t.Errorf("%s:\n got %s\nwant %s", name, got, widget.Settings)
		}
		seen++
	}
	if seen < 18 {
		t.Fatalf("solo %d widgets en el export", seen)
	}
}

// Entradas de inspector_settings_migration.rs; la salida es la forma normalizada
// de Rust.
func TestInspectorSettingsMigration(t *testing.T) {
	for _, c := range []struct {
		kind  WidgetKind
		in    string
		check string // subconjunto de claves que deben quedar así
	}{
		{WidgetKindBroadcastTower, `{"rowCount":0,"showSof":true,"driverCarousel":true}`, `{"rowCount":3,"showSof":false,"driverCarousel":true}`},
		{WidgetKindBroadcastTower, `{"rowCount":99,"showWeather":true}`, `{"rowCount":11,"showWeather":true}`},
		{WidgetKindCarDamageNumbers, `{"format":"future","showTyres":false}`, `{"format":"percent","showTyres":false}`},
		{WidgetKindCarDamageVisual, `{"view":"future","toggleKey":"F12","showPercent":false}`, `{"view":"car","toggleKey":"f12","showPercent":false}`},
		{WidgetKindCarDamageVisual, `{"view":"numbers","toggleKey":"f01"}`, `{"view":"numbers","toggleKey":"f01"}`},
		{WidgetKindCarDamageVisual, `{"toggleKey":"bad"}`, `{"toggleKey":""}`},
		{WidgetKindDeltaTrace, `{"reference":"future","windowSeconds":0}`, `{"reference":"best","windowSeconds":1.0}`},
		{WidgetKindDeltaTrace, `{"reference":"leader","windowSeconds":99,"showSectors":false,"showTrackMap":false}`, `{"reference":"leader","windowSeconds":8.0,"showSectors":false,"showTrackMap":false}`},
		{WidgetKindDeltaTrace, `{"windowSeconds":2.5}`, `{"windowSeconds":2.5}`},
		{WidgetKindFastestLap, `{"durationSeconds":0,"showDriver":false}`, `{"durationSeconds":3,"showDriver":false}`},
		{WidgetKindFastestLap, `{"durationSeconds":255}`, `{"durationSeconds":15}`},
		{WidgetKindHeadToHead, `{"target":"future","showSectors":false}`, `{"target":"ahead","showSectors":false}`},
		{WidgetKindHeadToHead, `{"target":"behind"}`, `{"target":"behind"}`},
		{WidgetKindInputTelemetry, `{"historySeconds":0}`, `{"historySeconds":1}`},
		{WidgetKindInputTelemetry, `{"historySeconds":255,"showClutch":true}`, `{"historySeconds":8,"showClutch":true}`},
		{WidgetKindTrackMap, `{"transparent":true,"showTrackLabel":false}`, `{"transparent":true,"showTrackLabel":false}`},
		{WidgetKindMulticlassRelative, `{"rowCount":0,"classMode":"future"}`, `{"rowCount":7,"classMode":"all"}`},
		{WidgetKindMulticlassRelative, `{"rowCount":8,"classMode":"same","showClassDivider":true}`, `{"rowCount":7,"classMode":"same","showClassDivider":true}`},
		{WidgetKindMulticlassRelative, `{"rowCount":99,"classMode":"other"}`, `{"rowCount":9,"classMode":"other"}`},
		{WidgetKindPedalsTelemetry, `{"steeringWheel":"future","showPosition":false}`, `{"steeringWheel":"generic","showPosition":false}`},
		{WidgetKindPedalsTelemetry, `{"steeringWheel":"ferrari-499p","showClutch":false}`, `{"steeringWheel":"ferrari-499p","showClutch":false}`},
		{WidgetKindRadar, `{"showPhrases":false}`, `{"showPhrases":false}`},
		{WidgetKindRacingFlags, `{"textColor":"#000000"}`, `{"textColor":"#ece6e7","contentVersion":1}`},
		{WidgetKindRacingFlags, `{"textColor":"#000000","contentVersion":1}`, `{"textColor":"#000000","contentVersion":1}`},
		{WidgetKindRacingFlags, `{"textColor":"#A1b2C3","contentVersion":2}`, `{"textColor":"#a1b2c3","contentVersion":2}`},
		{WidgetKindRacingFlags, `{"textColor":"no","hideWhenGreen":true}`, `{"textColor":"#ece6e7","hideWhenGreen":true}`},
		{WidgetKindTrackWeather, `{"vertical":true,"showAmbient":false,"showRain":false}`, `{"vertical":true,"showAmbient":false,"showRain":false,"showTrack":true}`},
		{WidgetKindSessionAlerts, `{"thresholds":[0,99,5,5,1,60,30,15,2],"durationSeconds":0,"volume":255,"miniLimit":0,"miniSize":"future","style":"future","companionFor":"parent-opaque"}`,
			`{"thresholds":[60,30,15,5,2],"durationSeconds":4,"volume":100,"miniLimit":1,"miniSize":"m","style":"neo","companionFor":"parent-opaque"}`},
		{WidgetKindSessionAlerts, `{"thresholds":[],"durationSeconds":255,"miniLimit":255,"miniSize":"l","style":"carmin"}`,
			`{"thresholds":[],"durationSeconds":15,"miniLimit":3,"miniSize":"l","style":"carmin","companionFor":null}`},
		{WidgetKindStandings, `{"rowCount":99,"designSystem":"vantare","classificationMode":"multiclass","windowAround":5,"templateId":"x","footerFirst":"x"}`,
			`{"rowCount":30,"contentVersion":1,"classScope":"all-classes","windowAround":4,"templateId":"signature","footerFirst":"track","columns":null}`},
		{WidgetKindRelative, `{"designSystem":"eficiencia","rangeAhead":20,"includePlayer":false,"columns":[{"metricId":"trend"},{"metricId":"gap"}]}`,
			`{"rangeAhead":8,"includePlayer":true,"classScope":"sameClass","columns":[{"id":"","metricId":"gap","enabled":true,"widthPreset":"auto","format":{"mode":"","maxChars":null,"display":null,"decimals":null},"style":{"align":null}}],"footerSlots":[]}`},
		{WidgetKindDelta, `{"designSystem":"eficiencia","reference":"leader","size":"x"}`, `{"reference":"best","size":"pill","contentVersion":1}`},
		{WidgetKindFuelStrategy, `{"historyRows":1,"showProjection":false,"source":"virtual-energy"}`, `{"historyRows":4,"showProjection":true,"source":"fuel"}`},
		{WidgetKindPedals, `{"gap":99}`, `{"gap":12.0,"designSystem":"eficiencia"}`},
		{WidgetKindPedals, `{"designSystem":"future","style":"neutro","accent":"future"}`, `{"designSystem":"vantare","style":"neutro","accent":"red","gap":2.0}`},
	} {
		value, err := DecodeSettings(c.kind, []byte(c.in))
		if err != nil {
			t.Fatalf("%s %s: %v", c.kind.Name(), c.in, err)
		}
		got, err := jsonx.Marshal(WidgetSettings{value}.Normalized())
		if err != nil {
			t.Fatal(err)
		}
		all := canonical(t, got).(map[string]any)
		for key, want := range canonical(t, []byte(c.check)).(map[string]any) {
			if have, ok := all[key]; !ok || !reflect.DeepEqual(have, want) {
				t.Errorf("%s %s: %s = %v, quiero %v", c.kind.Name(), c.in, key, have, want)
			}
		}
		if all["kind"] != c.kind.Name() {
			t.Errorf("kind = %v", all["kind"])
		}
	}
}

func TestSettingsRejectWhatSerdeRejects(t *testing.T) {
	for _, in := range []string{
		`{"kind":"standings","rowCount":null}`,
		`{"kind":"standings","rowCount":-1}`,
		`{"kind":"standings","columns":[null]}`,
		`{"kind":"standings","designSystem":5}`,
		`{"kind":"session-alerts","thresholds":[300]}`,
		`{"kind":"pedals","gap":null}`,
		`{"kind":"nada"}`,
		`{"rowCount":1}`,
	} {
		var w WidgetSettings
		if err := json.Unmarshal([]byte(in), &w); err == nil {
			t.Errorf("aceptado: %s", in)
		}
	}
	// Claves desconocidas, o con otras mayúsculas, se ignoran.
	var s StandingsSettings
	if err := json.Unmarshal([]byte(`{"RowCount":3,"futuro":1,"columns":null}`), &s); err != nil || s.RowCount != 20 || s.Columns != nil {
		t.Fatal(s, err)
	}
}

func TestSetThreshold(t *testing.T) {
	s := DefaultWidgetSettings(WidgetKindSessionAlerts).Value.(SessionAlertsSettings)
	s.SetThreshold(4, 60)
	if !reflect.DeepEqual(s.Thresholds, Uint8List{60, 5, 1}) {
		t.Fatal(s.Thresholds)
	}
	s.SetThreshold(0, 0)
	if !reflect.DeepEqual(s.Thresholds, Uint8List{5, 1}) {
		t.Fatal(s.Thresholds)
	}
}

// widget_limits.rs: valores congelados de las opciones del inspector.
func TestWidgetLimitsMatchFrozenTable(t *testing.T) {
	var frozen struct {
		Values map[string]json.RawMessage `json:"values"`
	}
	if err := json.Unmarshal(readNative(t, "domain/tests/widget-limits-nightly.json"), &frozen); err != nil {
		t.Fatal(err)
	}
	ours := map[string]any{
		"COLUMN_METRIC_POSITION":         ColumnMetricPosition,
		"COLUMN_METRIC_POSITIONS_GAINED": ColumnMetricPositionsGained,
		"COLUMN_METRIC_DRIVER_NUMBER":    ColumnMetricDriverNumber,
		"COLUMN_METRIC_DRIVER_NAME":      ColumnMetricDriverName,
		"COLUMN_METRIC_VEHICLE":          ColumnMetricVehicle,
		"COLUMN_METRIC_TIRE_COMPOUND":    ColumnMetricTireCompound,
		"COLUMN_METRIC_PIT":              ColumnMetricPit,
		"COLUMN_METRIC_SECTORS":          ColumnMetricSectors,
		"COLUMN_METRIC_LAST_LAP":         ColumnMetricLastLap,
		"COLUMN_METRIC_BEST_LAP":         ColumnMetricBestLap,
		"COLUMN_METRIC_INTERVAL":         ColumnMetricInterval,
		"COLUMN_METRIC_GAP":              ColumnMetricGap,
		"COLUMN_METRIC_CAR_NUMBER":       ColumnMetricCarNumber,
		"COLUMN_METRIC_LAP_DELTA":        ColumnMetricLapDelta,
		"COLUMN_METRIC_DRIVER_RATING":    ColumnMetricDriverRating,
		"COLUMN_METRIC_SAFETY_RATING":    ColumnMetricSafetyRating,
		"COLUMN_METRIC_TREND":            ColumnMetricTrend,
		"COLUMN_METRIC_TRACK_STRIP":      ColumnMetricTrackStrip,
		"COLUMN_METRIC_VEHICLE_CLASS":    ColumnMetricVehicleClass,
		"COLUMN_METRIC_CLASS":            ColumnMetricClass,
		"COLUMN_METRIC_CURRENT_LAP":      ColumnMetricCurrentLap,
		"FOOTER_TIME":                    FooterTime,
		"FOOTER_LAP":                     FooterLap,
		"FOOTER_POSITION":                FooterPosition,
		"FOOTER_GAP":                     FooterGap,
		"FOOTER_BEST_LAP":                FooterBestLap,
		"FOOTER_LAST_LAP":                FooterLastLap,
		"FOOTER_TRACK":                   FooterTrack,
		"FOOTER_AMBIENT":                 FooterAmbient,
		"FOOTER_WIND":                    FooterWind,
		"STANDINGS_ROWS_MIN":             StandingsRowsMin, "STANDINGS_ROWS_MAX": StandingsRowsMax,
		"STANDINGS_ROWS_STEP": StandingsRowsStep, "STANDINGS_COLUMNS_MAX": StandingsColumnsMax,
		"STANDINGS_CLASSIFICATION_NORMAL":     StandingsClassificationNormal,
		"STANDINGS_CLASSIFICATION_MULTICLASS": StandingsClassificationMulticlass,
		"STANDINGS_TEMPLATE_SIGNATURE":        StandingsTemplateSignature,
		"STANDINGS_TEMPLATE_BROADCAST":        StandingsTemplateBroadcast,
		"STANDINGS_TEMPLATES":                 StandingsTemplates,
		"STANDINGS_SCOPE_PLAYER_CLASS":        StandingsScopePlayerClass,
		"STANDINGS_SCOPE_ALL_CLASSES":         StandingsScopeAllClasses,
		"STANDINGS_WINDOW_AROUND":             StandingsWindowAround,
		"STANDINGS_INFO_NONE":                 StandingsInfoNone,
		"STANDINGS_INFO_TRACK_TEMPERATURE":    StandingsInfoTrackTemperature,
		"STANDINGS_INFO_AIR_TEMPERATURE":      StandingsInfoAirTemperature,
		"STANDINGS_INFO_ESTIMATED_LAPS":       StandingsInfoEstimatedLaps,
		"STANDINGS_INFO_TOTAL_LAPS":           StandingsInfoTotalLaps,
		"STANDINGS_INFO_TRACK":                StandingsInfoTrack,
		"STANDINGS_INFO_REMAINING":            StandingsInfoRemaining,
		"STANDINGS_INFO_RAIN":                 StandingsInfoRain,
		"STANDINGS_INFO_WETNESS":              StandingsInfoWetness,
		"STANDINGS_VANTARE_COLUMNS":           StandingsVantareColumns,
		"STANDINGS_INFORMATION_KEYS":          StandingsInformationKeys,
		"STANDINGS_FOOTER_METRICS":            StandingsFooterMetrics,
		"STANDINGS_CLASSIFICATION_MODES":      StandingsClassificationModes,
		"STANDINGS_SCOPES":                    StandingsScopes,
		"FOOTER_ITEMS_MAX":                    FooterItemsMax, "FOOTER_KEYS": FooterKeys,
		"TABLE_SIZES": TableSizes, "TABLE_SIZE_COMPACT": TableSizeCompact,
		"TABLE_SIZE_STANDARD": TableSizeStandard, "TABLE_SIZE_EXPANDED": TableSizeExpanded,
		"RELATIVE_RANGE_MAX": RelativeRangeMax, "RELATIVE_RANGE_MIN": RelativeRangeMin,
		"RELATIVE_RANGE_STEP":                    RelativeRangeStep,
		"RELATIVE_LEGACY_EFICIENCIA_COLUMNS_MAX": RelativeLegacyEficienciaColumnsMax,
		"RELATIVE_SCOPE_ALL":                     RelativeScopeAll, "RELATIVE_SCOPE_SAME_CLASS": RelativeScopeSameClass,
		"RELATIVE_SCOPES": RelativeScopes, "RELATIVE_VANTARE_COLUMNS": RelativeVantareColumns,
		"FUEL_HISTORY_MIN": FuelHistoryMin, "FUEL_HISTORY_MAX": FuelHistoryMax,
		"FUEL_HISTORY_STEP": FuelHistoryStep, "MAX_CHARS_LIMIT": MaxCharsLimit,
		"GAP_STEP": jsonx.F32(PedalsGapStep), "GAP_MAX": jsonx.F32(PedalsGapMax),
		"GAP_MIN": jsonx.F32(PedalsGapMin), "DEFAULT_GAP": jsonx.F32(PedalsDefaultGap),
		"DELTA_SIZE_PILL": DeltaSizePill, "DELTA_SIZE_BAR": DeltaSizeBar,
		"DELTA_SIZE_EXPANDED": DeltaSizeExpanded, "DELTA_REFERENCE_BEST": DeltaReferenceBest,
		"DELTA_REFERENCE_OPTIMAL": DeltaReferenceOptimal, "DELTA_REFERENCE_LEADER": DeltaReferenceLeader,
		"DELTA_TEMPLATE_INSTRUMENT": DeltaTemplateInstrument, "DELTA_TEMPLATE_CAPSULE": DeltaTemplateCapsule,
		"DELTA_TEMPLATES": DeltaTemplates, "DELTA_REFERENCES": DeltaReferences, "DELTA_SIZES": DeltaSizes,
		"COLUMN_NAME_FULL": ColumnNameFull, "COLUMN_NAME_INITIAL": ColumnNameInitial,
		"COLUMN_NAME_SURNAME": ColumnNameSurname, "COLUMN_NAME_TRUNCATE": ColumnNameTruncate,
		"COLUMN_NAME_MODES": ColumnNameModes, "COLUMN_ALIGNS": ColumnAligns, "COLUMN_WIDTHS": ColumnWidths,
		"COLUMN_WIDTH_XS": ColumnWidthXs, "COLUMN_WIDTH_SM": ColumnWidthSm, "COLUMN_WIDTH_MD": ColumnWidthMd,
		"COLUMN_WIDTH_LG": ColumnWidthLg, "COLUMN_WIDTH_AUTO": ColumnWidthAuto,
		"COLUMN_ALIGN_LEFT": ColumnAlignLeft, "COLUMN_ALIGN_CENTER": ColumnAlignCenter,
		"COLUMN_ALIGN_RIGHT": ColumnAlignRight, "LEGACY_TABLE_COLUMNS": LegacyTableColumns,
	}
	for name, raw := range frozen.Values {
		value, ok := ours[name]
		if !ok {
			t.Error("congelado sin portar:", name)
			continue
		}
		got, err := jsonx.Marshal(value)
		if err != nil || !reflect.DeepEqual(canonical(t, got), canonical(t, raw)) {
			t.Errorf("%s = %s, quiero %s", name, got, raw)
		}
	}
}

func TestNonFiniteWindowsFallBack(t *testing.T) {
	for _, w := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
		if got := (DeltaTraceSettings{WindowSeconds: jsonx.F64(w)}).Normalized().WindowSeconds; got != 4 {
			t.Fatal(w, got)
		}
	}
}

// Settings::default_for: el Default de Rust, no lo que se lee de «{}».
func TestDefaultWidgetSettings(t *testing.T) {
	for _, kind := range AllWidgetKinds() {
		got, err := jsonx.Marshal(DefaultWidgetSettings(kind))
		if err != nil {
			t.Fatal(err)
		}
		all := canonical(t, got).(map[string]any)
		if v, ok := all["contentVersion"]; ok && v != json.Number("1") {
			t.Errorf("%s: contentVersion %v", kind.Name(), v)
		}
		if v, ok := all["designSystem"]; ok && v != "vantare" {
			t.Errorf("%s: designSystem %v", kind.Name(), v)
		}
		if DefaultWidgetSettings(kind).Kind() != kind {
			t.Error(kind.Name())
		}
	}
}
