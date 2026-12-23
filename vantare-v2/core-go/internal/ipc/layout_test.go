package ipc

import (
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"vantare/core/internal/domain"
	"vantare/core/internal/ipc/files"
	"vantare/core/internal/jsonx"
)

func layoutFile(t *testing.T, name ...string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(append([]string{rustNative, "ui", "fixtures"}, name...)...))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func mustLayout(t *testing.T, data []byte) Layout {
	t.Helper()
	layout, err := LayoutFromJSON(data)
	if err != nil {
		t.Fatalf("%v: %s", err, data)
	}
	return layout
}

// again guarda y relee: tiene que dar la misma disposición.
func again(t *testing.T, layout Layout) []byte {
	t.Helper()
	data, err := jsonx.Marshal(layout)
	if err != nil {
		t.Fatal(err)
	}
	if read := mustLayout(t, data); !reflect.DeepEqual(read, layout) {
		t.Fatalf("ida y vuelta:\n%+v\n%+v", layout, read)
	}
	return data
}

func TestLayoutFixtures(t *testing.T) {
	old := mustLayout(t, layoutFile(t, "layout.json"))
	if old.Instances[0].Settings.Kind() != domain.WidgetKindStandings || old.Instances[1].Settings.Kind() != domain.WidgetKindRadar ||
		old.Instances[1].Visible || old.CanvasResolution != nil || old.HideOffTrack || old.Preferences != (LayoutPreferences{}) {
		t.Fatalf("documento anterior: %+v", old)
	}
	for _, i := range old.Instances {
		if !i.Geometry.IsDefault() || i.OffTrack != OffTrackInherit || !i.ShowIn.IsAll() {
			t.Errorf("valores por defecto: %+v", i)
		}
	}
	saved := string(again(t, old))
	for _, absent := range []string{"canvasResolution", "reducedMotion", "extensions", "hideOffTrack", "performance", "geometry", "offTrack", "showIn"} {
		if strings.Contains(saved, `"`+absent+`"`) {
			t.Errorf("no debía escribirse %s: %s", absent, saved)
		}
	}
	for _, name := range []string{"native-beta-v0.0.975.json", "v2-bridge.json"} {
		data := layoutFile(t, "layouts", name)
		layout := mustLayout(t, data)
		var original, written map[string]any
		if err := json.Unmarshal(data, &original); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(again(t, layout), &written); err != nil {
			t.Fatal(err)
		}
		for _, key := range []string{"version", "reducedMotion", "extensions"} {
			if !reflect.DeepEqual(original[key], written[key]) {
				t.Errorf("%s %s: %v -> %v", name, key, original[key], written[key])
			}
		}
	}
}

func TestLayoutOptionsRoundTrip(t *testing.T) {
	layout := mustLayout(t, layoutFile(t, "layout.json"))
	layout.Instances[0].Geometry = domain.Geometry{Size: &domain.Size{Width: 600, Height: 400}}
	layout.Instances[0].OffTrack = OffTrackAlwaysVisible
	layout.Instances[0].ShowIn = domain.ShowIn{Race: true}
	layout.Instances[1].OffTrack = OffTrackHide
	layout.HideOffTrack = true
	layout.Preferences = LayoutPreferences{domain.FormatPreferences{Units: domain.UnitsImperial, Language: domain.LanguageEn}}
	layout.CanvasResolution = &CanvasResolution{2560, 1440}
	data := string(again(t, layout))
	if !strings.Contains(data, `"preferences":{"units":"imperial","language":"en"}`) {
		t.Error(data)
	}
}

func TestLayoutRejections(t *testing.T) {
	base := `{"version":1,"instances":[`
	radar := `{"id":"a","x":1,"y":1,"settings":{"kind":"radar"}}`
	for name, data := range map[string]string{
		"cortado":           "{",
		"vacío":             "{}",
		"nulo":              "null",
		"campo ajeno":       `{"version":1,"instances":[],"x":1}`,
		"campo repetido":    `{"version":1,"version":1,"instances":[]}`,
		"instancias nulas":  `{"version":1,"instances":null}`,
		"instancia ajena":   base + `{"id":"a","x":1,"y":1,"settings":{"kind":"radar"},"z":1}]}`,
		"sin ajustes":       base + `{"id":"a","x":1,"y":1}]}`,
		"widget futuro":     base + `{"id":"a","x":1,"y":1,"settings":{"kind":"tomorrow"}}]}`,
		"visible nulo":      base + `{"id":"a","x":1,"y":1,"visible":null,"settings":{"kind":"radar"}}]}`,
		"x nula":            base + `{"id":"a","x":null,"y":1,"settings":{"kind":"radar"}}]}`,
		"offTrack ajeno":    base + `{"id":"a","x":1,"y":1,"offTrack":"x","settings":{"kind":"radar"}}]}`,
		"id en blanco":      base + `{"id":"  ","x":1,"y":1,"settings":{"kind":"radar"}}]}`,
		"id repetido":       base + radar + "," + radar + "]}",
		"tamaño cero":       base + `{"id":"a","x":1,"y":1,"geometry":{"size":{"width":0,"height":100}},"settings":{"kind":"radar"}}]}`,
		"lienzo pequeño":    `{"version":1,"instances":[],"canvasResolution":{"width":0,"height":1080}}`,
		"lienzo negativo":   `{"version":1,"instances":[],"canvasResolution":{"width":1920,"height":-1}}`,
		"lienzo infinito":   `{"version":1,"instances":[],"canvasResolution":{"width":800,"height":1e39}}`,
		"lienzo enorme":     `{"version":1,"instances":[],"canvasResolution":{"width":100000,"height":1080}}`,
		"lienzo a medias":   `{"version":1,"instances":[],"canvasResolution":{"width":800}}`,
		"idioma":            `{"version":1,"instances":[],"preferences":{"units":"metric","language":"it"}}`,
		"unidades":          `{"version":1,"instances":[],"preferences":{"units":"invalid","language":"es"}}`,
		"preferencia ajena": `{"version":1,"instances":[],"preferences":{"units":"metric","language":"es","extra":true}}`,
		"ocultar texto":     `{"version":1,"instances":[],"hideOffTrack":"yes"}`,
		"frecuencia":        `{"version":1,"instances":[],"performance":{"widgets":{"a":7}}}`,
		"extensiones nulas": `{"version":2,"instances":[],"extensions":null}`,
		"sustituto suelto":  `{"version":1,"instances":[{"id":"\ud800","x":1,"y":1,"settings":{"kind":"radar"}}]}`,
		"demasiado grande":  `{"version":1,"instances":[]}` + strings.Repeat(" ", LayoutMaxBytes),
	} {
		if _, err := LayoutFromJSON([]byte(data)); err == nil {
			t.Errorf("%s: aceptado", name)
		}
	}
	for _, data := range []string{
		`{"version":0,"instances":[]}`, `{"version":3,"instances":[]}`, `{"version":4,"instances":[]}`,
		`{"version":1,"instances":[],"reducedMotion":true}`, `{"version":1,"instances":[],"extensions":{"a":1}}`,
	} {
		var unsupported files.UnsupportedError
		if _, err := LayoutFromJSON([]byte(data)); !errors.As(err, &unsupported) {
			t.Errorf("%s: %v", data, err)
		}
	}
}

func TestLayoutBounds(t *testing.T) {
	layout := mustLayout(t, layoutFile(t, "layout.json"))
	layout.Instances[0].X, layout.Instances[0].Y, layout.Instances[0].Opacity = jsonx.F32(math.Inf(1)), -200_000, 8
	layout.Instances[1].Opacity = jsonx.F32(math.NaN())
	got, err := layout.Normalized()
	if err != nil {
		t.Fatal(err)
	}
	a, b := got.Instances[0], got.Instances[1]
	if a.X != 0 || a.Y != -100_000 || a.Opacity != 1 || b.Opacity != 1 {
		t.Errorf("acotado: %+v %+v", a, b)
	}
	if layout.Instances[0].Opacity != 8 {
		t.Error("se modificó el original")
	}
}

// El aviso guardado sin mini la recibe; la huérfana se retira.
func TestLayoutAlertsCompanion(t *testing.T) {
	alerts := `{"id":"alert","x":20,"y":30,"visible":false,"opacity":0.5,"offTrack":"hide","geometry":{"size":{"width":300,"height":200}},"settings":{"kind":"session-alerts","miniLimit":2}}`
	layout := mustLayout(t, []byte(`{"version":1,"instances":[`+alerts+`]}`))
	if len(layout.Instances) != 2 {
		t.Fatalf("sin mini: %+v", layout.Instances)
	}
	mini := layout.Instances[1]
	settings, _ := alertsOf(&mini)
	if mini.ID != "alert-mini" || mini.X != 1694 || mini.Y != 92 || mini.Visible || mini.Opacity != 0.5 ||
		mini.OffTrack != OffTrackHide || !mini.Geometry.IsDefault() || settings.CompanionFor == nil || *settings.CompanionFor != "alert" || settings.MiniLimit != 2 {
		t.Fatalf("mini: %+v %+v", mini, settings)
	}
	again(t, layout) // idempotente

	// El ancho del lienzo coloca la mini; la existente sigue al aviso sin moverse.
	wide := mustLayout(t, []byte(`{"version":1,"canvasResolution":{"width":2560,"height":1440},"instances":[`+alerts+`]}`))
	if wide.Instances[1].X != 2334 {
		t.Errorf("x: %v", wide.Instances[1].X)
	}
	moved := layout
	moved.Instances = []Instance{layout.Instances[0], layout.Instances[1]}
	moved.Instances[0].Visible, moved.Instances[0].Opacity = true, 1
	moved.Instances[1].X = 1400
	followed, err := moved.Normalized()
	if err != nil || len(followed.Instances) != 2 || followed.Instances[1].X != 1400 || !followed.Instances[1].Visible || followed.Instances[1].Opacity != 1 {
		t.Errorf("mini existente: %+v %v", followed.Instances, err)
	}
	orphan := layout
	orphan.Instances = layout.Instances[1:]
	if got, err := orphan.Normalized(); err != nil || len(got.Instances) != 0 {
		t.Errorf("huérfana: %+v %v", got.Instances, err)
	}
	// Si el nombre de la mini lo ocupa otro widget, no se crea.
	taken := mustLayout(t, []byte(`{"version":1,"instances":[`+alerts+`,{"id":"alert-mini","x":1,"y":1,"settings":{"kind":"radar"}}]}`))
	if len(taken.Instances) != 2 || taken.Instances[1].Settings.Kind() != domain.WidgetKindRadar {
		t.Errorf("nombre ocupado: %+v", taken.Instances)
	}
}
