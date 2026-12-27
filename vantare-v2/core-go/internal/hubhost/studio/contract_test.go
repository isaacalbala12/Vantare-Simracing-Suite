package studio

// Contra lo que genera Rust: el corpus de mensajes y los vectores de studio.ts.

import (
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"vantare/core/internal/hubhost/corpustest"
	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/hubhost/settings"
	"vantare/core/internal/hubhost/strict"
)

func TestCorpus(t *testing.T) {
	requests := map[string]func() any{
		"studio.get": func() any { return &struct{}{} }, "studio.visibility": func() any { return &visibilityParams{} },
		"studio.add": func() any { return &addParams{} }, "studio.duplicate": func() any { return &idParams{} },
		"studio.remove": func() any { return &idParams{} }, "studio.instance": func() any { return &instanceParams{} },
		"studio.geometry": func() any { return &geometryParams{} }, "studio.canvas": func() any { return &canvasParams{} },
		"studio.undo": func() any { return &based{} }, "studio.redo": func() any { return &based{} },
		"studio.track": func() any { return &trackParams{} },
	}
	for _, m := range corpustest.Messages(t, "studio") {
		var v any
		switch {
		case m.Where == "request":
			v = requests[m.Name]()
		case m.Name == "studio.add" || m.Name == "studio.duplicate":
			v = &addedReply{}
		case m.Where == "response" || m.Name == "studio":
			v = &module.Value[View]{}
		case m.Name == "studioConflict":
			v = &conflictData{}
		default:
			t.Errorf("sin tipo Go: %s %s", m.Where, m.Name)
			continue
		}
		corpustest.Roundtrip(t, m.Where+" "+m.Name, m.Body, v)
		if m.Where == "request" {
			if _, err := orders.Read(m.Name, m.Body); err != nil {
				t.Errorf("%s: %v %s", m.Name, err, m.Body)
			}
		}
	}
}

func TestMethodsMatchTheContract(t *testing.T) {
	same(t, slices.Sorted(slices.Values(New(disk{}, "").Methods())), marshal(t, generated[[]string](t, "studioMethods")))
}

func TestInvalidPatchesAreRejected(t *testing.T) {
	data, err := os.ReadFile("../../../../hub-web/src/contract/generated/corpus/studio.json")
	if err != nil {
		t.Fatal(err)
	}
	var file struct{ InvalidSettings, InvalidFrequencies []json.RawMessage }
	if err := json.Unmarshal(data, &file); err != nil {
		t.Fatal(err)
	}
	if len(file.InvalidSettings) != 91 || len(file.InvalidFrequencies) != 12 {
		t.Fatal(len(file.InvalidSettings), len(file.InvalidFrequencies))
	}
	for _, raw := range file.InvalidSettings {
		if p, err := parseSettingsPatch(raw); err == nil && p.validate() == nil {
			t.Errorf("admitido: %s", raw)
		}
	}
	for _, raw := range file.InvalidFrequencies {
		var p InstancePatch
		if strict.Unmarshal(raw, &p) == nil {
			t.Errorf("admitido: %s", raw)
		}
	}
}

func TestCatalogAndLimitsMatchTheContract(t *testing.T) {
	same(t, unavailable(Missing, nil).Catalog, marshal(t, generated[any](t, "studioCatalog")))
	same(t, AllKinds, marshal(t, generated[any](t, "studioKinds")))
	same(t, CatalogKinds, marshal(t, generated[any](t, "studioAddKinds")))
	var freeKinds []WidgetKind
	for _, kind := range CatalogKinds {
		if kind.Info(free).Allowed {
			freeKinds = append(freeKinds, kind)
		}
	}
	same(t, freeKinds, marshal(t, generated[any](t, "studioFreeKinds")))
	limitsLine := fmt.Sprintf("studioLimits = {instances:%d,history:%d,opacityMin:%d,opacityMax:%d,id:%d,size:%d,label:256,about:512}",
		InstanceLimit, HistoryLimit, OpacityMin, OpacityMax, IDLimit, SizeLimit)
	if source, err := os.ReadFile("../../../../hub-web/src/contract/generated/studio.ts"); err != nil || !strings.Contains(string(source), limitsLine) {
		t.Error("límites", err)
	}
	for kind, size := range generated[map[WidgetKind]map[string]float32](t, "studioSizes") {
		d, ok := Defaults(kind)
		if !ok || d.Size.Width != size["width"] || d.Size.Height != size["height"] {
			t.Error(kind, d.Size, size)
		}
	}
	options := generated[map[string]any](t, "studioFrequencyOptions")
	same(t, frequencyChoices, marshal(t, options["choices"]))
	same(t, storedHz, marshal(t, options["stored"]))
	same(t, []int{maxOverrides, maxRateID}, marshal(t, []any{options["maxOverrides"], options["maxIdBytes"]}))
	limits := generated[map[string]any](t, "studioGeometryLimits")
	same(t, []any{[]float64{minWidth, minHeight}, []float64{maxWidth, maxHeight}, nudgeLimit, 64, SizeLimit},
		marshal(t, []any{limits["minSize"], limits["maxSize"], limits["nudgeLimit"], limits["canvasMin"], limits["canvasMax"]}))
}

// Los ajustes de fábrica leídos y normalizados son los que publica Rust, y los
// miembros que el escritor recorre son todos los que existen.
func TestSettingsProjectionMatchesRustForEveryKind(t *testing.T) {
	defaults := generated[map[WidgetKind]any](t, "studioWidgetDefaults")
	keys := generated[map[string]struct{ All []string }](t, "studioWidgetKeys")
	if len(defaults) != len(AllKinds) {
		t.Fatal(len(defaults))
	}
	for _, kind := range AllKinds {
		d, _ := Defaults(kind)
		stored, err := parseObject(d.Settings)
		if err != nil {
			t.Fatal(kind, err)
		}
		typed, err := typedSettings(kind, stored)
		if err != nil {
			t.Fatal(kind, err)
		}
		same(t, &typed, marshal(t, defaults[kind]), kind)
		got := slices.Sorted(slices.Values(settingsKeys(kind)))
		if !reflect.DeepEqual(got, keys[string(kind)].All) {
			t.Error(kind, got, keys[string(kind)].All)
		}
		for key := range patchFields[kind] {
			if key != "tablePreset" && key != "threshold" && !slices.Contains(got, key) {
				t.Error(kind, "control sin ajuste", key)
			}
		}
	}
}

func TestPresetsMatchNative(t *testing.T) {
	same(t, json.RawMessage(presetsJSON), native(t, "hub-host/data/table-presets.json"))
	if len(presets()) != 2 {
		t.Fatal("recetas")
	}
}

func TestGeometryVectors(t *testing.T) {
	type p = [2]float64
	v := generated[struct {
		Anchor []struct {
			Size, Canvas, Expected p
			Column, Row            uint8
		}
		FreeSpot []struct {
			Canvas, Size, Expected p
			Taken                  [][4]float64
		}
		Resize []struct {
			Start, Size, Delta p
			Handle             p
			Locked             bool
			Expected           [2]p
		}
	}](t, "studioGeometryCases")
	if len(v.Anchor) != 9 || len(v.FreeSpot) != 3 || len(v.Resize) != 50 {
		t.Fatal(len(v.Anchor), len(v.FreeSpot), len(v.Resize))
	}
	of := func(a p) pair { return pair{a[0], a[1]} }
	for _, c := range v.Anchor {
		if got, ok := anchor(of(c.Size), of(c.Canvas), c.Column, c.Row); !ok || got != of(c.Expected) {
			t.Error("anchor", c, got)
		}
	}
	for _, c := range v.FreeSpot {
		var taken []rect
		for _, r := range c.Taken {
			taken = append(taken, rect{r[0], r[1], r[2], r[3]})
		}
		if got, ok := freeSpot(of(c.Canvas), of(c.Size), taken); !ok || got != of(c.Expected) {
			t.Error("freeSpot", c, got)
		}
	}
	// El gesto del asa es de la interfaz; el anfitrión acota el tamaño que pide.
	for _, c := range v.Resize {
		requested := pair{c.Size[0] + c.Delta[0]*c.Handle[0], c.Size[1] + c.Delta[1]*c.Handle[1]}
		next, ok := boundedSize(of(c.Size), requested, c.Locked)
		position := of(c.Start)
		if c.Handle[0] < 0 {
			position.x += c.Size[0] - next.x
		}
		if c.Handle[1] < 0 {
			position.y += c.Size[1] - next.y
		}
		if !ok || next != of(c.Expected[1]) || position != of(c.Expected[0]) {
			t.Error("resize", c, position, next)
		}
	}
}

func TestDuplicateVectors(t *testing.T) {
	cases := generated[[]struct {
		Name                             string
		Position, Size, Canvas, Expected [2]float64
	}](t, "studioDuplicateCases")
	if len(cases) != 5 {
		t.Fatal(len(cases))
	}
	for _, c := range cases {
		m, path := fixture(t)
		document := layout(t, path)
		first := object0(t, at(document, "instances", 0))
		first["x"], first["y"] = c.Position[0], c.Position[1]
		object0(t, first["geometry"])["size"] = map[string]any{"width": c.Size[0], "height": c.Size[1]}
		document["canvasResolution"] = map[string]any{"width": c.Canvas[0], "height": c.Canvas[1]}
		replace(t, path, document)
		view := apply(t, m, duplicate("widget-1"), m.view(pro).Revision, pro)
		copied := view.Instances[1]
		if float64(copied.X) != c.Expected[0] || float64(copied.Y) != c.Expected[1] || copied.CanvasPlacement != "inside" {
			t.Error(c.Name, copied.X, copied.Y, copied.CanvasPlacement)
		}
	}
}

func TestAdditionalControlVectors(t *testing.T) {
	cases := generated[[]struct{ Before, Patch, After map[string]any }](t, "studioAdditionalCases")
	if len(cases) != 51 {
		t.Fatal(len(cases))
	}
	for _, c := range cases {
		m, path := fixture(t)
		document := layout(t, path)
		object0(t, at(document, "instances", 0))["settings"] = c.Before
		bytes := replace(t, path, document)
		before := m.view(pro)
		next := apply(t, m, setting(t, marshal(t, c.Patch)), before.Revision, pro)
		same(t, next.Instances[0].Settings, marshal(t, c.After), c.Patch)
		changed := !reflect.DeepEqual(c.Before, c.After)
		if len(m.undo) > 1 || (len(m.undo) == 1) != changed {
			t.Fatal(c.Patch, len(m.undo))
		}
		// Un umbral es una operación sobre una lista ordenada: no se repite.
		if _, ok := c.Patch["threshold"]; !ok {
			again := apply(t, m, setting(t, marshal(t, c.Patch)), next.Revision, pro)
			if again.Revision != next.Revision || len(m.undo) != 1 {
				t.Fatal("repetir", c.Patch)
			}
		}
		if changed {
			apply(t, m, undo, next.Revision, pro)
		}
		unchanged(t, path, bytes)
	}
}

func TestFrequencyVectors(t *testing.T) {
	cases := generated[[]struct {
		Kind       WidgetKind
		Level      settings.PerformanceLevel
		OverrideHz *uint16
		View       any
	}](t, "studioFrequencyCases")
	if len(cases) != len(AllKinds)*len(levels)*4 {
		t.Fatal(len(cases))
	}
	for _, c := range cases {
		same(t, frequencyView(c.Kind, c.Level, c.OverrideHz), marshal(t, c.View), c.Kind, c.Level)
	}
}

func TestMonitorVectors(t *testing.T) {
	cases := generated[[]struct {
		Name  string
		Value map[string]any
	}](t, "studioMonitorCases")
	if len(cases) != 6 {
		t.Fatal(len(cases))
	}
	physical := map[string]struct {
		left, top, right, bottom int32
		dpi                      uint32
		custom                   *CanvasView
	}{
		"native":        {0, 0, 2560, 1440, 96, nil},
		"preset":        {0, 0, 2560, 1440, 96, &CanvasView{1920, 1080, "custom"}},
		"scaled-preset": {-3840, 0, 0, 2160, 144, &CanvasView{1280, 720, "custom"}},
	}
	states := map[string]State{"disconnected": MonitorUnavailable, "unreadable": Protected, "missing": Missing}
	for _, c := range cases {
		view := unavailable(states[c.Name], nil)
		if p, ok := physical[c.Name]; ok {
			monitor, ok := monitorFrom(p.left, p.top, p.right, p.bottom, p.dpi, true)
			if !ok {
				t.Fatal(c.Name)
			}
			o := &opened{monitor: monitor}
			view = unavailable(Ready, nil)
			view.Monitor = o.monitorSize()
			view.Canvas = p.custom
			if view.Canvas == nil {
				canvas, err := canvasOf(fields{}, monitor)
				if err != nil {
					t.Fatal(err)
				}
				view.Canvas = &canvas
			}
		}
		same(t, view, marshal(t, c.Value), c.Name)
	}
}
