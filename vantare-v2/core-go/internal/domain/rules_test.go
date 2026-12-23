package domain

import (
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"vantare/core/internal/jsonx"
)

// La lista de volantes se lee del propio Rust.
func TestPedalsWheelsMatchRust(t *testing.T) {
	source := string(readNative(t, "domain/src/pedals_telemetry.rs"))
	_, rest, ok := strings.Cut(source, "pub const WHEELS: &[&str] = &[")
	body, _, closed := strings.Cut(rest, "];")
	if !ok || !closed {
		t.Fatal("no se encuentra WHEELS")
	}
	var rust []string
	for _, m := range regexp.MustCompile(`"([^"]+)"`).FindAllStringSubmatch(body, -1) {
		rust = append(rust, m[1])
	}
	if !slices.Equal(rust, PedalsWheels) {
		t.Fatalf("Go %d, Rust %d:\n%v", len(PedalsWheels), len(rust), rust)
	}
}

func decode(t *testing.T, in string) WidgetSettings {
	t.Helper()
	var w WidgetSettings
	if err := json.Unmarshal([]byte(in), &w); err != nil {
		t.Fatalf("%s: %v", in, err)
	}
	return w
}

func TestInvalidTextAndDepthAreRejected(t *testing.T) {
	deep := func(n int) string { return strings.Repeat("[", n) + strings.Repeat("]", n) }
	for name, in := range map[string]string{
		"utf8":        "{\"kind\":\"standings\",\"templateId\":\"\xff\"}",
		"surrogate":   `{"kind":"standings","templateId":"\ud800"}`,
		"look":        `{"kind":"standings","designSystem":"\ud800"}`,
		"ignorado":    `{"kind":"standings","futuro":"\udc00"}`,
		"profundidad": `{"kind":"standings","futuro":` + deep(127) + `}`,
	} {
		var w WidgetSettings
		if w.UnmarshalJSON([]byte(in)) == nil {
			t.Error("WidgetSettings acepta", name)
		}
		var s StandingsSettings
		if s.UnmarshalJSON([]byte(in)) == nil {
			t.Error("StandingsSettings acepta", name)
		}
	}
	decode(t, `{"kind":"standings","futuro":`+deep(126)+`}`)
	for _, in := range []string{`"\ud800"`, "\"\xff\""} {
		var look Look
		var tone Tone
		var accent Accent
		for _, dst := range []json.Unmarshaler{&look, &tone, &accent} {
			if dst.UnmarshalJSON([]byte(in)) == nil {
				t.Errorf("%T acepta %q", dst, in)
			}
		}
	}
}

func TestRepeatedKeys(t *testing.T) {
	for _, in := range []string{
		`{"kind":"standings","rowCount":1,"rowCount":2}`,
		`{"kind":"standings","kind":"standings"}`,
		`{"kind":"radar","kind":"standings"}`,
		`{"kind":"standings","columns":[{"id":"a","id":"b"}]}`,
		`{"kind":"standings","columns":[{"format":{"mode":"a","mode":"b"}}]}`,
	} {
		var w WidgetSettings
		if json.Unmarshal([]byte(in), &w) == nil {
			t.Error("aceptado", in)
		}
	}
	var g Geometry
	if json.Unmarshal([]byte(`{"aspectLocked":true,"aspectLocked":false}`), &g) == nil {
		t.Error("geometría repetida")
	}
	// Como serde: en campos ignorados y mapas gana la última.
	decode(t, `{"kind":"standings","futuro":1,"futuro":2}`)
	var p PerformancePreferences
	if err := json.Unmarshal([]byte(`{"widgets":{"a":1,"a":4}}`), &p); err != nil || p.Widgets["a"] != 4 {
		t.Fatal(p, err)
	}
}

// scribble escribe en todo lo que se alcanza por punteros y listas.
func scribble(v reflect.Value) {
	switch v.Kind() {
	case reflect.Pointer:
		if !v.IsNil() {
			scribble(v.Elem())
		}
	case reflect.Struct:
		for i := range v.NumField() {
			scribble(v.Field(i))
		}
	case reflect.Slice:
		for i := range v.Len() {
			scribble(v.Index(i))
		}
		if v.Cap() > v.Len() { // un append tampoco puede pisar el original
			scribble(v.Slice(v.Len(), v.Len()+1).Index(0))
		}
	case reflect.String:
		if v.CanSet() {
			v.SetString("escrito")
		}
	case reflect.Uint, reflect.Uint8:
		if v.CanSet() {
			v.SetUint(99)
		}
	case reflect.Bool:
		if v.CanSet() {
			v.SetBool(!v.Bool())
		}
	}
}

func TestNormalizedSharesNothing(t *testing.T) {
	column := `{"metricId":"gap","format":{"maxChars":3,"display":"x","decimals":1},"style":{"align":"left"}}`
	columns := "[" + strings.Repeat(column+",", 12) + column + "]"
	slots := `["a","a","a","a","a","a","a","a","a","a"]`
	for _, in := range []string{
		`{"kind":"standings","columns":` + columns + `,"practiceColumns":` + columns + `,"qualifyingColumns":[` + column + `],"footerSlots":` + slots + `,"brandVisible":true}`,
		`{"kind":"standings","columns":[` + column + `],"footerSlots":["a"]}`,
		`{"kind":"relative","columns":[` + column + `],"footerSlots":` + slots + `,"brandVisible":true}`,
		`{"kind":"delta","brandVisible":true}`,
		`{"kind":"pedals","brandVisible":true}`,
		`{"kind":"fuel-strategy","brandVisible":true}`,
		`{"kind":"session-alerts","thresholds":[9,8,7,6,5,4],"companionFor":"a"}`,
	} {
		original := decode(t, in)
		before, _ := jsonx.Marshal(original)
		out := original.Normalized()
		copied := reflect.New(reflect.TypeOf(out.Value)).Elem()
		copied.Set(reflect.ValueOf(out.Value))
		scribble(copied)
		if after, _ := jsonx.Marshal(original); string(after) != string(before) {
			t.Errorf("Normalized comparte memoria:\n%s\n%s", before, after)
		}
	}
}

func TestPedalsGap(t *testing.T) {
	for in, want := range map[string]string{
		"1e39": "2.0", "-1e39": "2.0", "-0.0": "-0.0", "-1": "0.0", "13": "12.0", "12": "12.0",
	} {
		got, _ := jsonx.Marshal(decode(t, `{"kind":"pedals","gap":`+in+`}`).Normalized())
		if !strings.Contains(string(got), `"gap":`+want+`}`) {
			t.Errorf("gap %s: %s", in, got)
		}
	}
}

func list(n int, item string) string { return "[" + strings.Repeat(item+",", n-1) + item + "]" }

func TestListLimits(t *testing.T) {
	gap := `{"metricId":"gap"}`
	s := decode(t, `{"kind":"standings","columns":`+list(13, gap)+`,"practiceColumns":`+list(13, gap)+
		`,"qualifyingColumns":`+list(13, gap)+`,"footerSlots":`+list(10, `"a"`)+`}`).Normalized().Value.(StandingsSettings)
	if len(*s.Columns) != 12 || len(*s.PracticeColumns) != 12 || len(*s.QualifyingColumns) != 12 || len(*s.FooterSlots) != 9 {
		t.Error("Standings", len(*s.Columns), len(*s.PracticeColumns), len(*s.QualifyingColumns), len(*s.FooterSlots))
	}
	// Recortada del todo: un append no escribe sobre lo descartado.
	if cap(*s.Columns) != 12 || cap(*s.FooterSlots) != 9 {
		t.Error("capacidad", cap(*s.Columns), cap(*s.FooterSlots))
	}
	r := decode(t, `{"kind":"relative","designSystem":"eficiencia","columns":`+list(8, gap)+
		`,"footerSlots":`+list(10, `"a"`)+`}`).Normalized().Value.(RelativeSettings)
	if len(*r.Columns) != 7 || len(r.FooterSlots) != 9 {
		t.Error("Relative", len(*r.Columns), len(r.FooterSlots))
	}
	for in, want := range map[uint8]uint8{0: 1, 8: 8, 9: 8} {
		f := decode(t, fmt.Sprintf(`{"kind":"fuel-strategy","contentVersion":1,"historyRows":%d}`, in))
		if got := f.Normalized().Value.(FuelStrategySettings).HistoryRows; got != want {
			t.Errorf("filas %d: %d", in, got)
		}
	}
}

func TestPerformanceAndSizeLimits(t *testing.T) {
	p := DefaultPerformancePreferences()
	for i := range 256 {
		p.Widgets[fmt.Sprint(i)] = 60
	}
	if !p.Valid() {
		t.Error("256 widgets valen")
	}
	p.Widgets["otro"] = 60
	if p.Valid() {
		t.Error("257 widgets")
	}
	for id, want := range map[string]bool{"": false, strings.Repeat("a", 128): true, strings.Repeat("a", 129): false} {
		p.Widgets = map[string]uint16{id: 0}
		if p.Valid() != want {
			t.Error("ID de", len(id))
		}
	}
	for _, c := range []struct{ in, want Size }{
		{Size{1, 1}, Size{64, 32}},
		{Size{3840, 2160}, Size{3840, 2160}},
		{Size{3841, 2161}, Size{3840, 2160}},
	} {
		if got := c.in.Bounded(); got != c.want {
			t.Error(c.in, got)
		}
	}
	if (Size{jsonx.F32(math.Inf(1)), 1}).Valid() || (Size{1, jsonx.F32(math.NaN())}).Valid() {
		t.Error("no finito")
	}
}

// Cada valor admitido se conserva; uno desconocido vuelve al de reserva.
func TestAllowedValuesSurviveNormalization(t *testing.T) {
	for _, c := range []struct {
		kind, key string
		fallback  string
		values    []string
	}{
		{"delta", "reference", "best", []string{"best", "optimal", "leader"}},
		{"delta", "size", "pill", []string{"pill", "bar", "expanded"}},
		{"delta", "templateId", "instrument", []string{"instrument", "capsule"}},
		{"delta-trace", "reference", "best", []string{"best", "optimal", "leader"}},
		{"fuel-strategy", "source", "fuel", []string{"fuel", "virtual-energy"}},
		{"fuel-strategy", "size", "standard", []string{"compact", "standard", "expanded"}},
		{"relative", "rowHeightMode", "compact", []string{"compact", "fill"}},
		{"relative", "classScope", "all", []string{"all", "sameClass"}},
		{"standings", "classScope", "player-class", []string{"player-class", "all-classes"}},
		{"standings", "classificationMode", "normal", []string{"normal", "multiclass"}},
		{"standings", "templateId", "signature", []string{"signature", "broadcast"}},
		{"standings", "headerFirst", "none", StandingsInformationKeys},
		{"standings", "headerSecond", "none", StandingsInformationKeys},
		{"standings", "footerFirst", "track", StandingsInformationKeys},
		{"standings", "footerSecond", "estimatedLaps", StandingsInformationKeys},
		{"session-alerts", "style", "neo", []string{"neo", "carmin", "limpio", "transparente"}},
		{"session-alerts", "miniSize", "m", []string{"s", "m", "l"}},
		{"multiclass-relative", "classMode", "all", []string{"all", "same", "other"}},
		{"head-to-head", "target", "ahead", []string{"ahead", "behind"}},
		{"car-damage-visual", "view", "car", []string{"car", "numbers"}},
	} {
		for _, value := range append(slices.Clone(c.values), "futuro") {
			want := value
			if value == "futuro" {
				want = c.fallback
			}
			in := fmt.Sprintf(`{"kind":%q,"contentVersion":1,%q:%q}`, c.kind, c.key, value)
			got, _ := jsonx.Marshal(decode(t, in).Normalized())
			if have := canonical(t, got).(map[string]any)[c.key]; have != want {
				t.Errorf("%s %s=%s: %v", c.kind, c.key, value, have)
			}
		}
	}
}

// Los Default de Rust, campo a campo.
func TestRustDefaults(t *testing.T) {
	const look = `"style":"neo","accent":"red"`
	for kind, want := range map[WidgetKind]string{
		WidgetKindStandings: `"designSystem":"vantare","contentVersion":1,` + look + `,"rowCount":20,"columns":null,
			"classScope":"player-class","classificationMode":"normal","playerWindow":false,"windowAround":4,
			"showSessionHeader":true,"templateId":"signature","headerFirst":"none","headerSecond":"none",
			"showSessionFooter":true,"footerFirst":"track","footerSecond":"estimatedLaps","showBrand":false`,
		WidgetKindRelative: `"designSystem":"vantare","contentVersion":1,` + look + `,"columns":null,"rangeAhead":3,
			"rangeBehind":3,"classScope":"sameClass","includePlayer":true,"rowHeightMode":"compact","footerSlots":[]`,
		WidgetKindDelta: `"designSystem":"vantare","contentVersion":1,` + look + `,"size":"pill","reference":"best",
			"showBar":true,"showSectors":true,"templateId":"instrument"`,
		WidgetKindPedals: `"designSystem":"vantare",` + look + `,"transparentBackground":false,"showBrakePeak":true,"gap":2.0`,
		WidgetKindFuelStrategy: `"designSystem":"vantare",` + look + `,"size":"standard","contentVersion":1,
			"historyRows":4,"showProjection":true,"source":"fuel","units":"liters"`,
		WidgetKindSessionAlerts: `"thresholds":[5,1],"session":true,"calendar":true,"finished":true,"starts":true,
			"durationSeconds":8,"sound":true,"volume":70,"soundZero":false,"mini":true,"miniSession":true,
			"miniFinal":true,"miniCalendar":true,"miniStart":true,"miniLimit":3,"miniSize":"m","companionFor":null,"style":"neo"`,
		WidgetKindBroadcastTower:     `"driverCarousel":false,"rowCount":11,"showWeather":false,"showSof":false`,
		WidgetKindCarDamageNumbers:   `"showTyres":true,"format":"percent"`,
		WidgetKindCarDamageVisual:    `"showAero":true,"view":"car","toggleKey":"","showPercent":true`,
		WidgetKindDeltaTrace:         `"reference":"best","windowSeconds":4.0,"showSectors":true,"showTrackMap":true`,
		WidgetKindFastestLap:         `"showPersonal":true,"showClass":true,"durationSeconds":6,"showDriver":true`,
		WidgetKindHeadToHead:         `"target":"ahead","showSectors":true`,
		WidgetKindInputTelemetry:     `"historySeconds":6,"showClutch":false`,
		WidgetKindMulticlassRelative: `"rowCount":7,"classMode":"all","showClassDivider":false`,
		WidgetKindPedalsTelemetry:    `"steeringWheel":"generic","showClutch":true,"showPosition":true`,
		WidgetKindRadar:              `"showPhrases":true`,
		WidgetKindRacingFlags:        `"contentVersion":1,"textColor":"#ece6e7","showSectorFlags":true,"hideWhenGreen":false`,
		WidgetKindTrackMap:           `"showTrackLabel":true,"transparent":false`,
		WidgetKindTrackWeather:       `"vertical":false,"showAmbient":true,"showTrack":true,"showRain":true,"showWind":true`,
	} {
		got, _ := jsonx.Marshal(DefaultWidgetSettings(kind))
		expected := fmt.Sprintf(`{"kind":%q,%s}`, kind.Name(), want)
		if !reflect.DeepEqual(canonical(t, got), canonical(t, []byte(expected))) {
			t.Errorf("%s: %s", kind.Name(), got)
		}
	}
}

// Degradar solo caduca lo actual: ni inventa datos ni sube capacidades.
func TestDegradeByLevel(t *testing.T) {
	var state State
	fill(reflect.ValueOf(&state).Elem())
	for level, want := range map[QualityLevel]QualityLevel{
		QualityUnavailable: QualityUnavailable, QualityReliable: QualityStale,
		QualityEstimated: QualityStale, QualityStale: QualityStale,
	} {
		for capability, wantCapability := range map[Capability]Capability{
			CapabilityUnsupported: CapabilityUnsupported, CapabilitySupported: CapabilitySupported,
			CapabilityWithData: CapabilityWithData, CapabilityFresh: CapabilityWithData,
		} {
			got := state.Clone()
			walk(reflect.ValueOf(&got).Elem(), level, capability)
			Degrade(&got)
			expected := state.Clone()
			walk(reflect.ValueOf(&expected).Elem(), want, wantCapability)
			expected.DrivingSituation = DrivingSituationUnknown
			got.DrivingSituation = DrivingSituationUnknown
			if !reflect.DeepEqual(got, expected) {
				t.Errorf("nivel %d, capacidad %d: %+v", level, capability, got)
			}
		}
	}
}

// show_in lleva deny_unknown_fields en Rust, también dentro de un documento que
// ignora lo desconocido.
func TestShowInRejectsUnknownFields(t *testing.T) {
	var s ShowIn
	if err := jsonx.Unmarshal([]byte(`{"race":false}`), &s); err != nil || s != (ShowIn{true, true, false}) {
		t.Fatal(s, err)
	}
	if jsonx.Unmarshal([]byte(`{"warmup":true}`), &s) == nil {
		t.Fatal("campo desconocido aceptado")
	}
}
