package studio

// Port de native/hub-host/src/settings/layout/studio_tests.rs.

import (
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"vantare/core/internal/services"

	"vantare/core/internal/domain"
	"vantare/core/internal/ipc"
	"vantare/core/internal/jsonx"
)

// normalized es el oráculo del dominio: leer, normalizar, asignar, normalizar.
func normalized(t testing.TB, settings map[string]any, assign func(domain.SettingsValue) domain.SettingsValue) map[string]any {
	t.Helper()
	read, err := decodeSettings([]byte(marshal(t, settings)))
	if err != nil {
		t.Fatal(err)
	}
	value := domain.WidgetSettings{Value: assign(read.Normalized().Value)}.Normalized()
	data, err := jsonx.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return object0(t, tree(t, string(data)))
}

func TestDrivingContentWriterMatchesNativeNormalization(t *testing.T) {
	delta := func(change func(*domain.DeltaSettings)) func(domain.SettingsValue) domain.SettingsValue {
		return func(v domain.SettingsValue) domain.SettingsValue {
			s := v.(domain.DeltaSettings)
			change(&s)
			return s
		}
	}
	pedals := func(change func(*domain.PedalsSettings)) func(domain.SettingsValue) domain.SettingsValue {
		return func(v domain.SettingsValue) domain.SettingsValue {
			s := v.(domain.PedalsSettings)
			change(&s)
			return s
		}
	}
	cases := []struct {
		patch, kind string
		assign      func(domain.SettingsValue) domain.SettingsValue
	}{
		{`{"kind":"delta","reference":"leader"}`, "delta", delta(func(s *domain.DeltaSettings) { s.Reference = "leader" })},
		{`{"kind":"delta","showSectors":false}`, "delta", delta(func(s *domain.DeltaSettings) { s.ShowSectors = false })},
		{`{"kind":"pedals","showBrakePeak":false}`, "pedals", pedals(func(s *domain.PedalsSettings) { s.ShowBrakePeak = false })},
		{`{"kind":"pedals","gap":2.7}`, "pedals", pedals(func(s *domain.PedalsSettings) { s.Gap = 2.7 })},
	}
	for _, legacy := range []bool{false, true} {
		for _, c := range cases {
			settings := map[string]any{"kind": "delta", "designSystem": "vantare", "size": "expanded", "reference": "optimal", "showSectors": true}
			if c.kind == "pedals" {
				settings = map[string]any{"kind": "pedals", "designSystem": "vantare", "gap": 2.7, "showBrakePeak": true}
			}
			if !legacy && c.kind == "delta" {
				settings["contentVersion"] = 1
			}
			if strings.Contains(c.patch, "gap") {
				settings["gap"] = 1.5
			}
			if legacy && c.kind == "pedals" {
				delete(settings, "designSystem")
			}
			settings["future"] = map[string]any{"z": 1, "a": []int{2, 3}}
			before := marshal(t, map[string]any{"version": 1, "futureRoot": 42, "instances": []any{
				map[string]any{"id": "widget-1", "x": 12, "y": 24, "settings": settings}}})
			m, path := studioAt(t, before)
			expected := normalized(t, settings, c.assign)
			expected["future"] = settings["future"]
			current := m.view(pro)
			changed := apply(t, m, setting(t, c.patch), current.Revision, pro)
			saved := contents(t, path)
			document := layout(t, path)
			same(t, at(document, "instances", 0, "settings"), marshal(t, expected), c.patch, legacy)
			same(t, []any{document["futureRoot"], at(document, "instances", 0, "x")}, `[42,12]`)
			if c.kind == "pedals" && !strings.Contains(saved, `"gap":2.7`) {
				t.Fatal(saved)
			}
			refused(t, m, setting(t, c.patch), current.Revision, pro, "studioConflict")
			unchanged(t, path, saved)
			noop := apply(t, m, setting(t, c.patch), changed.Revision, pro)
			unchanged(t, path, saved)
			apply(t, m, undo, noop.Revision, pro)
			unchanged(t, path, before)
		}
	}
}

func TestVisibilityUndoRedoPreservesOpaqueFields(t *testing.T) {
	m, path := fixture(t)
	view := m.view(pro)
	first := view.Instances[0]
	if view.State != Ready || first.Size != (OverlaySize{338, 304}) || first.X != 48.5 || first.Y != 62 || !first.AspectLocked {
		t.Fatalf("%+v", view)
	}
	projected := marshal(t, view)
	for _, private := range []string{"Users", "futureRoot", "private"} {
		if strings.Contains(projected, private) {
			t.Fatal(private)
		}
	}
	changed := apply(t, m, visibility("widget-1", false), view.Revision, pro)
	if changed.Instances[0].Visible {
		t.Fatal("visible")
	}
	saved := contents(t, path)
	for _, raw := range []string{`{"a":  1.00}`, `{"x":  2.50}`} {
		if !strings.Contains(saved, raw) {
			t.Fatal(saved)
		}
	}
	undone := apply(t, m, undo, changed.Revision, pro)
	if !undone.Instances[0].Visible || !undone.CanRedo {
		t.Fatal("deshacer")
	}
	unchanged(t, path, fixtureBytes)
	apply(t, m, redo, undone.Revision, pro)
	unchanged(t, path, saved)
}

func TestBrokenLayoutsAreProtectedWithoutWrites(t *testing.T) {
	for _, content := range []string{
		"", `{`, `{"version":999,"instances":[]}`,
		`{"version":1,"instances":[{"id":"x","settings":{"kind":"standings"}}]}`,
		`{"version":1,"instances":[{"id":"x","x":"bad","y":0,"settings":{"kind":"standings"}}]}`,
		`{"version":1,"instances":[{"id":"x","x":1e100,"y":0,"settings":{"kind":"standings"}}]}`,
		`{"version":1,"version":1,"instances":[]}`,
		`{"version":1,"instances":null}`,
		"{\"version\":1,\"instances\":[],\"note\":\"\xff\"}",
		`{"version":1,"instances":[{"id":"x","x":0,"y":0,"opacity":null,"settings":{"kind":"standings"}}]}`,
		`{"version":1,"instances":[{"id":"x","x":0,"y":0,"settings":{"kind":"unknown"}}]}`,
		`{"version":1,"instances":[{"id":"x","x":0,"y":0,"settings":{"kind":"delta"}},{"id":"x","x":0,"y":0,"settings":{"kind":"delta"}}]}`,
		`{"version":1,"instances":[{"id":"","x":0,"y":0,"settings":{"kind":"delta"}}]}`,
		`{"version":1,"instances":[{"id":"x","x":0,"y":0,"offTrack":"later","settings":{"kind":"delta"}}]}`,
		`{"version":1,"instances":[{"id":"x","x":0,"y":0,"geometry":{"size":{"width":0,"height":1}},"settings":{"kind":"delta"}}]}`,
		strings.Repeat(" ", layoutLimit) + `{"version":1,"instances":[]}`,
	} {
		m, path := studioAt(t, content)
		view := m.view(nil)
		want := Protected
		if content == "" {
			want = Missing
		}
		if view.State != want || len(view.Instances) != 0 || view.Canvas != nil || view.Monitor != nil || view.CanUndo || view.CanRedo {
			t.Fatalf("%.80s: %+v", content, view)
		}
		if _, _, err := m.Edit(add(Standings), view.Revision, pro); err == nil {
			t.Fatal("editado", content)
		}
		if _, err := m.Track(true, pro); err == nil {
			t.Fatal("mostrado", content)
		}
		if content == "" {
			if _, err := os.Stat(path); !os.IsNotExist(err) {
				t.Fatal("creado")
			}
		} else {
			unchanged(t, path, content)
		}
	}
}

func TestStaleRevisionAndDeniedEditsNeverChangeTheLayout(t *testing.T) {
	m, path := fixture(t)
	view := m.view(free)
	refused(t, m, visibility("widget-1", false), strings.Repeat("f", 64), pro, "studioConflict")
	refused(t, m, add(Radar), view.Revision, free, "denied")
	refused(t, m, instance(t, "widget-1", `{"field":"opacity","value":19}`), view.Revision, pro, "denied")
	refused(t, m, instance(t, "widget-1", `{"field":"opacity","value":101}`), view.Revision, pro, "denied")
	refused(t, m, undo, view.Revision, pro, "denied")
	refused(t, m, redo, view.Revision, pro, "denied")
	unchanged(t, path, fixtureBytes)
}

func TestAddingUsesFactorySettingsAndAFreeIdentity(t *testing.T) {
	m, path := fixture(t)
	added := apply(t, m, add(Delta), m.view(pro).Revision, pro)
	if len(added.Instances) != 2 || added.Instances[1].ID != "widget-2" {
		t.Fatal(added.Instances)
	}
	saved := object0(t, at(layout(t, path), "instances", 1))
	// Primer hueco: margen del 2 %, pasos del 1 % y 12 px entre rectángulos.
	if x, y := saved["x"].(float64), saved["y"].(float64); !near(x, 403.2) && x-403.2 > 0.001 || y-38.4 > 0.001 || 38.4-y > 0.001 || 403.2-x > 0.001 {
		t.Fatal(x, y)
	}
	d, _ := Defaults(Delta)
	same(t, saved["settings"], string(d.Settings))
	removed := apply(t, m, remove("widget-2"), added.Revision, pro)
	if len(removed.Instances) != 1 {
		t.Fatal(removed.Instances)
	}
}

// Otro programa que guarda a la vez gana: conflicto, historial fuera y ni un
// byte tocado.
func TestAnExternalWriteInvalidatesHistory(t *testing.T) {
	m, path := fixture(t)
	saved := apply(t, m, visibility("widget-1", false), m.view(pro).Revision, pro)
	external := contents(t, path) + " "
	write(t, path, []byte(external))
	refused(t, m, undo, saved.Revision, pro, "studioConflict")
	if m.view(pro).CanUndo {
		t.Fatal("historial")
	}
	unchanged(t, path, external)
	// Tampoco revive si la siguiente orden ya trae la huella nueva.
	saved = apply(t, m, visibility("widget-1", false), m.view(pro).Revision, pro)
	external = contents(t, path) + " "
	write(t, path, []byte(external))
	saved = apply(t, m, visibility("widget-1", true), services.ContentHash([]byte(external)), pro)
	if apply(t, m, undo, saved.Revision, pro).CanUndo {
		t.Fatal("historial de antes de la escritura ajena")
	}
}

// Un resultado que ya no cabe en el archivo protege la disposición.
func TestAResultTooBigForTheFileIsProtected(t *testing.T) {
	const head, tail = `{"version":2,"pad":"`, `","instances":[{"id":"widget-1","x":1.0,"y":2.0,"settings":{"kind":"delta"}}]}`
	content := head + strings.Repeat("a", layoutLimit-len(head)-len(tail)) + tail
	m, path := studioAt(t, content)
	view := m.view(pro)
	if view.State != Ready {
		t.Fatal(view.State)
	}
	refused(t, m, visibility("widget-1", false), view.Revision, pro, "protected")
	unchanged(t, path, content)
}

// racing escribe justo antes de guardar, entre la lectura y el reemplazo.
type racing struct {
	disk
	before func()
}

func (r racing) Save(path string, data, expected []byte, o moduleSaveOptions) error {
	r.before()
	return r.disk.Save(path, data, expected, o)
}

func TestAWriterBetweenReadAndSaveWinsAndLockedSavesAreBusy(t *testing.T) {
	_, path := fixture(t)
	external := fixtureBytes + " "
	m := New(racing{before: func() { write(t, path, []byte(external)) }}, path)
	m.Monitors = oneMonitor
	view := m.view(pro)
	_, _, err := m.Edit(visibility("widget-1", false), view.Revision, pro)
	failed(t, err, "studioConflict")
	unchanged(t, path, external)
	if len(m.undo) != 0 {
		t.Fatal("historial")
	}
	release, _, err := lockNow(path + ".lock")
	if err != nil {
		t.Fatal(err)
	}
	m.files = disk{}
	refused(t, m, visibility("widget-1", false), hash(external), pro, "busy")
	release()
	unchanged(t, path, external)
	apply(t, m, visibility("widget-1", false), hash(external), pro)
}

func TestShowRequestsUseTheCounterAndHideRemovesTheRequest(t *testing.T) {
	m, path := fixture(t)
	show := strings.TrimSuffix(path, ".json") + ".show.json"
	for range 2 {
		if view, err := m.Track(true, pro); err != nil || !view.Showing {
			t.Fatal(view.Showing, err)
		}
		unchanged(t, show, "1")
	}
	if view, err := m.Track(false, pro); err != nil || view.Showing {
		t.Fatal(view.Showing, err)
	}
	if _, err := os.Stat(show); !os.IsNotExist(err) {
		t.Fatal("sigue")
	}
	unchanged(t, path, fixtureBytes)
	// El contador que ya existe avanza si se pide de nuevo tras borrarlo otro.
	write(t, show, []byte("41"))
	if err := m.askShow(); err != nil {
		t.Fatal(err)
	}
	unchanged(t, show, "42")
	for _, content := range []string{"", "1.5", "null", "18446744073709551615", "-1"} {
		write(t, show, []byte(content))
		failed(t, m.askShow(), "protected")
		unchanged(t, show, content)
	}
}

func TestShowingAndHidingShareTheOverlaysLock(t *testing.T) {
	m, path := fixture(t)
	m.files = disk{}
	show := strings.TrimSuffix(path, ".json") + ".show.json"
	release, _, err := lockNow(show + ".lock")
	if err != nil {
		t.Fatal(err)
	}
	for _, wanted := range []bool{true, false} {
		_, err := m.Track(wanted, pro)
		failed(t, err, "busy")
	}
	if _, err := os.Stat(show); !os.IsNotExist(err) {
		t.Fatal("escrito")
	}
	unchanged(t, path, fixtureBytes)
	release()
	if view, err := m.Track(true, pro); err != nil || !view.Showing {
		t.Fatal(err)
	}
}

func TestHideNeedsNoRightsOrValidLayout(t *testing.T) {
	m, path := fixture(t)
	show := strings.TrimSuffix(path, ".json") + ".show.json"
	for _, content := range []string{"", "invalid counter"} {
		write(t, show, []byte(content))
		write(t, show+".bak", []byte("old"))
		write(t, path, []byte("invalid layout"))
		if !m.view(nil).Showing {
			t.Fatal("cualquier contenido cuenta")
		}
		if view, err := m.Track(false, nil); err != nil || view.Showing {
			t.Fatal(err)
		}
		for _, gone := range []string{show, show + ".bak"} {
			if _, err := os.Stat(gone); !os.IsNotExist(err) {
				t.Fatal(gone)
			}
		}
		unchanged(t, path, "invalid layout")
		_, err := m.Track(true, nil)
		failed(t, err, "denied")
	}
}

func TestRedoCannotRestoreAProAdditionAfterADowngrade(t *testing.T) {
	m, path := fixture(t)
	added := apply(t, m, add(Radar), m.view(pro).Revision, pro)
	undone := apply(t, m, undo, added.Revision, pro)
	before := contents(t, path)
	refused(t, m, redo, undone.Revision, free, "denied")
	unchanged(t, path, before)
	apply(t, m, redo, undone.Revision, pro)
}

func TestUndoCannotRestoreARemovedProWithoutTheRight(t *testing.T) {
	m, path := fixture(t)
	document := layout(t, path)
	object0(t, at(document, "instances", 0, "settings"))["kind"] = "radar"
	replace(t, path, document)
	removed := apply(t, m, remove("widget-1"), m.view(pro).Revision, pro)
	bytes := contents(t, path)
	refused(t, m, undo, removed.Revision, free, "denied")
	unchanged(t, path, bytes)
}

func byID(t testing.TB, path, id string) any {
	t.Helper()
	for _, v := range list(t, layout(t, path)["instances"]) {
		if at(v, "id") == id {
			return v
		}
	}
	t.Fatal("se perdió " + id)
	return nil
}

// Lo que el plan no permite no se edita, pero nunca se pierde.
func TestLockedWidgetsSurviveEveryEditOfOthers(t *testing.T) {
	m, path := fixture(t)
	document := layout(t, path)
	document["instances"] = append(list(t, document["instances"]), map[string]any{
		"id": "paid", "x": 10, "y": 10, "settings": map[string]any{"kind": "radar", "showPhrases": false, "mine": 7},
		"geometry": map[string]any{"size": map[string]any{"width": 200, "height": 100}}})
	replace(t, path, document)
	view := m.view(free)
	if len(view.Instances) != 2 || !view.Instances[1].Locked || view.Instances[0].Locked {
		t.Fatal(view.Instances)
	}
	paid := marshal(t, at(layout(t, path), "instances", 1))
	for _, e := range []Edit{visibility("widget-1", false), add(Delta), duplicate("widget-1"), remove("widget-1"), undo} {
		view = apply(t, m, e, view.Revision, free)
		same(t, byID(t, path, "paid"), paid, e.Op)
	}
	for _, e := range []Edit{duplicate("paid"), instance(t, "paid", `{"field":"settings","value":{"kind":"radar","showPhrases":true}}`)} {
		refused(t, m, e, view.Revision, free, "denied")
	}
	// Quitarlo sí es decisión del usuario; deshacerlo sin plan, no.
	view = apply(t, m, remove("paid"), view.Revision, free)
	refused(t, m, undo, view.Revision, free, "denied")
	apply(t, m, undo, view.Revision, pro)
	same(t, byID(t, path, "paid"), paid)
}

func TestPartialSessionDefaultsSurviveAPatch(t *testing.T) {
	m, path := fixture(t)
	document := layout(t, path)
	object0(t, at(document, "instances", 0))["showIn"] = map[string]any{"practice": false, "future": map[string]any{"a": 1}}
	replace(t, path, document)
	view := m.view(pro)
	if view.Instances[0].ShowIn != (ShowIn{false, true, true}) {
		t.Fatal(view.Instances[0].ShowIn)
	}
	apply(t, m, instance(t, "widget-1", `{"field":"showIn","value":{"practice":true,"qualifying":false,"race":true}}`), view.Revision, pro)
	same(t, at(layout(t, path), "instances", 0, "showIn"), `{"practice":true,"qualifying":false,"race":true,"future":{"a":1}}`)
}

func TestRemovingAndReaddingAnIdentityDoesNotInheritFrequency(t *testing.T) {
	m, path := studioAt(t, strings.Replace(fixtureBytes, "{",
		`{"performance":{"widgets":{"z":10,"widget-1":4,"a":5},"level":"balanced"},`, 1))
	removed := apply(t, m, remove("widget-1"), m.view(pro).Revision, pro)
	if raw := contents(t, path); !strings.Contains(raw, `"widgets":{"z":10,"a":5}`) {
		t.Fatal(raw)
	}
	view, id, err := m.Edit(add(Delta), removed.Revision, pro)
	if err != nil || id != "widget-1" || view.Instances[0].ID != id {
		t.Fatal(id, err)
	}
	if at(layout(t, path), "performance", "widgets", id) != nil {
		t.Fatal("heredada")
	}
}

func TestCompanionsAreHiddenAndFollowTheirParent(t *testing.T) {
	seed, err := ipc.LayoutFromJSON([]byte(`{"version":1,"instances":[{"id":"alerts","x":1,"y":1,"settings":{"kind":"session-alerts"}}]}`))
	if err != nil || len(seed.Instances) != 2 || seed.Instances[1].ID != "alerts-mini" {
		t.Fatal(seed.Instances, err)
	}
	m, path := studioAt(t, marshal(t, seed))
	initial := m.view(pro)
	if len(initial.Instances) != 1 || initial.Instances[0].ID != "alerts" {
		t.Fatal(initial.Instances)
	}
	hidden := apply(t, m, visibility("alerts", false), initial.Revision, pro)
	for _, v := range list(t, layout(t, path)["instances"]) {
		if at(v, "visible") != false {
			t.Fatal(v)
		}
	}
	refused(t, m, remove("alerts-mini"), hidden.Revision, pro, "denied")
	removed := apply(t, m, remove("alerts"), hidden.Revision, pro)
	if len(removed.Instances) != 0 || len(list(t, layout(t, path)["instances"])) != 0 {
		t.Fatal("quedan")
	}
	added, id, err := m.Edit(add(SessionAlerts), removed.Revision, pro)
	if err != nil || len(added.Instances) != 1 || added.Instances[0].ID != id || len(list(t, layout(t, path)["instances"])) != 1 {
		t.Fatal(err)
	}
}

func TestHistoryKeepsExactlyFiftySteps(t *testing.T) {
	m, _ := fixture(t)
	view := m.view(pro)
	for n := range 60 {
		view = apply(t, m, visibility("widget-1", n%2 != 0), view.Revision, pro)
	}
	for range HistoryLimit {
		view = apply(t, m, undo, view.Revision, pro)
	}
	if view.CanUndo {
		t.Fatal("más de 50")
	}
	refused(t, m, undo, view.Revision, pro, "denied")
}

// filled repite la instancia de la prueba n veces, widget-first en adelante.
func filled(t testing.TB, path string, first int, settings any) string {
	t.Helper()
	document := layout(t, path)
	original := object0(t, at(document, "instances", 0))
	var all []any
	for n := first; n < first+InstanceLimit; n++ {
		item := map[string]any{}
		for k, v := range original {
			item[k] = v
		}
		item["id"] = "widget-" + strconv.Itoa(n)
		if settings != nil {
			item["settings"] = settings
		}
		all = append(all, item)
	}
	document["instances"] = all
	return replace(t, path, document)
}

func TestInstanceLimitUnknownRemovalAndOutsideCatalog(t *testing.T) {
	small, _ := fixture(t)
	refused(t, small, add(CarDamageNumbers), small.view(pro).Revision, pro, "denied")

	m, path := fixture(t)
	bytes := filled(t, path, 0, nil)
	view := m.view(pro)
	if len(view.Instances) != InstanceLimit {
		t.Fatal(len(view.Instances))
	}
	for _, e := range []Edit{add(Delta), duplicate("widget-1"), remove("missing"), add(CarDamageNumbers)} {
		refused(t, m, e, view.Revision, pro, "denied")
		unchanged(t, path, bytes)
	}
	// Una instancia de más protege el documento entero.
	document := layout(t, path)
	document["instances"] = append(list(t, document["instances"]),
		map[string]any{"id": "extra", "x": 0, "y": 0, "settings": map[string]any{"kind": "delta"}})
	replace(t, path, document)
	if m.view(pro).State != Protected {
		t.Fatal("257")
	}
}

func TestAFullCanvasUsesTheFallbackAndAnInvalidCanvasDoesNotWrite(t *testing.T) {
	m, path := fixture(t)
	document := layout(t, path)
	document["canvasResolution"] = map[string]any{"width": 64, "height": 64}
	replace(t, path, document)
	apply(t, m, add(Delta), m.view(pro).Revision, pro)
	saved := layout(t, path)
	same(t, []any{at(saved, "instances", 1, "x"), at(saved, "instances", 1, "y")}, `[0,14]`)
	for _, choice := range []any{
		map[string]any{"width": 0, "height": 1080}, map[string]any{"width": 1920, "height": 40000},
		map[string]any{"width": "bad", "height": 1080},
	} {
		saved["canvasResolution"] = choice
		bytes := replace(t, path, saved)
		if m.view(pro).State != Protected {
			t.Fatal(choice)
		}
		refused(t, m, add(Delta), hash(bytes), pro, "protected")
		unchanged(t, path, bytes)
	}
}

func TestOffTrackUsesTheNativeSpellingAndProjectionClampsWithoutRewriting(t *testing.T) {
	m, path := fixture(t)
	document := layout(t, path)
	first := object0(t, at(document, "instances", 0))
	first["opacity"] = 2.5
	object0(t, first["geometry"])["size"] = map[string]any{"width": 40000, "height": 50000}
	before := replace(t, path, document)
	view := m.view(pro)
	if view.State != Ready || view.Instances[0].Opacity != 100 || view.Instances[0].Size != (OverlaySize{3840, 2160}) {
		t.Fatalf("%+v", view.Instances)
	}
	unchanged(t, path, before)
	changed := apply(t, m, instance(t, "widget-1", `{"field":"offTrack","value":"alwaysVisible"}`), view.Revision, pro)
	if changed.Instances[0].OffTrack != "alwaysVisible" || at(layout(t, path), "instances", 0, "offTrack") != "always_visible" {
		t.Fatal(changed.Instances[0].OffTrack)
	}
	for stored, shown := range map[string]string{"hide": "hide", "inherit": "inherit"} {
		changed = apply(t, m, instance(t, "widget-1", `{"field":"offTrack","value":"`+shown+`"}`), changed.Revision, pro)
		if at(layout(t, path), "instances", 0, "offTrack") != stored {
			t.Fatal(stored)
		}
	}
}

func TestTypedSettingsReadNeverSeedsAndSparseWriteUsesTheSameCAS(t *testing.T) {
	m, path := fixture(t)
	view := m.view(pro)
	if view.Instances[0].Settings == nil {
		t.Fatal("sin ajustes")
	}
	unchanged(t, path, fixtureBytes)
	update := setting(t, `{"kind":"standings","rowCount":21}`)
	refused(t, m, update, strings.Repeat("f", 64), pro, "studioConflict")
	unchanged(t, path, fixtureBytes)
	changed := apply(t, m, update, view.Revision, pro)
	if changed.Revision == view.Revision {
		t.Fatal("sin cambio")
	}
	stored := object0(t, at(layout(t, path), "instances", 0, "settings"))
	same(t, []any{stored["rowCount"], at(stored, "private", "a")}, `[21,1]`)
	if _, ok := stored["brandVisible"]; ok {
		t.Fatal("brandVisible")
	}
	undone := apply(t, m, undo, changed.Revision, pro)
	unchanged(t, path, fixtureBytes)
	if undone.Revision != view.Revision {
		t.Fatal("revisión")
	}
}

func TestSettingsThatExceedTheTransportBecomeProtected(t *testing.T) {
	m, path := fixture(t)
	document := layout(t, path)
	object0(t, at(document, "instances", 0, "settings"))["columns"] = []any{
		map[string]any{"id": strings.Repeat("x", frameLimit+1), "metricId": "driverName"}}
	// El archivo entra justo por debajo de su límite.
	object0(t, at(document, "instances", 0, "settings"))["columns"] = []any{
		map[string]any{"id": strings.Repeat("x", layoutLimit-1024), "metricId": "driverName"}}
	bytes := replace(t, path, document)
	view := m.view(pro)
	if view.State != Protected || len(view.Instances) != 0 || view.Revision != hash(bytes) || !m.fits(view) {
		t.Fatal(view.State, len(view.Instances))
	}
	unchanged(t, path, bytes)
	refused(t, m, setting(t, `{"kind":"standings","rowCount":21}`), hash(bytes), pro, "protected")
	unchanged(t, path, bytes)
}

func TestAbsencePreservesSessionInheritanceAndTheLegacyPedalsLook(t *testing.T) {
	stored, err := parseObject([]byte(`{"kind":"standings","contentVersion":1,"columns":[{"id":"custom","metricId":"gap"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	typed, err := typedSettings(Standings, stored)
	if err != nil {
		t.Fatal(err)
	}
	value := object0(t, tree(t, marshal(t, &typed)))
	for _, key := range []string{"practiceColumns", "qualifyingColumns"} {
		if _, ok := value[key]; ok {
			t.Fatal(key)
		}
	}
	if at(value, "columns", 0, "id") != "custom" {
		t.Fatal(value)
	}
	stored, err = parseObject([]byte(`{"kind":"pedals"}`))
	if err != nil {
		t.Fatal(err)
	}
	if typed, err = typedSettings(Pedals, stored); err != nil || typed.Value.(domain.PedalsSettings).DesignSystem != domain.LookEficiencia {
		t.Fatal(typed.Value, err)
	}
}

// Los fixtures reales de Rust: una orden vacía no cambia un byte y cambiar el
// acento escribe lo mismo que el dominio, sin tocar nada más.
func TestWriterMatchesNativeForRealFixtures(t *testing.T) {
	families := map[WidgetKind]bool{}
	for _, name := range []string{
		"ui/fixtures/layouts/native-beta-v0.0.975.json", "packaging/fixtures/layout.golden.json",
		"ui/fixtures/layouts/widget-settings-families.json",
	} {
		fixture := native(t, name)
		document := object0(t, tree(t, fixture))
		input := fixture
		if slices.ContainsFunc(list(t, document["instances"]), func(v any) bool { return at(v, "x") == nil || at(v, "y") == nil }) {
			// Ese fixture solo trae ajustes: entero queda protegido.
			m, path := studioAt(t, fixture)
			if m.view(pro).State != Protected {
				t.Fatal(name)
			}
			unchanged(t, path, fixture)
			for _, v := range list(t, document["instances"]) {
				object0(t, v)["x"], object0(t, v)["y"] = 0, 0
			}
			input = marshal(t, document)
		}
		processed := 0
		for index, raw := range list(t, document["instances"]) {
			settings := object0(t, at(raw, "settings"))
			kind := WidgetKind(settings["kind"].(string))
			if !slices.Contains([]WidgetKind{Standings, Relative, Delta, Pedals, FuelStrategy}, kind) {
				continue
			}
			families[kind] = true
			processed++
			m, path := studioAt(t, input)
			current := m.view(pro)
			if current.State != Ready {
				t.Fatal(name, current.State)
			}
			id := at(raw, "id").(string)
			noop := apply(t, m, instance(t, id, `{"field":"settings","value":{"kind":"`+string(kind)+`"}}`), current.Revision, pro)
			unchanged(t, path, input)
			if noop.CanUndo || noop.CanRedo {
				t.Fatal("historial")
			}
			accent := "white"
			if settings["accent"] == "white" {
				accent = "red"
			}
			expected := normalized(t, settings, func(v domain.SettingsValue) domain.SettingsValue {
				switch s := v.(type) {
				case domain.StandingsSettings:
					s.Accent = domain.Accent(accent)
					return s
				case domain.RelativeSettings:
					s.Accent = domain.Accent(accent)
					return s
				case domain.DeltaSettings:
					s.Accent = domain.Accent(accent)
					return s
				case domain.PedalsSettings:
					s.Accent = domain.Accent(accent)
					return s
				case domain.FuelStrategySettings:
					s.Accent = domain.Accent(accent)
					return s
				}
				return v
			})
			apply(t, m, instance(t, id, `{"field":"settings","value":{"kind":"`+string(kind)+`","accent":"`+accent+`"}}`), current.Revision, pro)
			actual := layout(t, path)
			same(t, at(actual, "instances", index, "settings"), marshal(t, expected), name, id)
			object0(t, at(actual, "instances", index))["settings"] = settings
			same(t, actual, marshal(t, document), name, id)
		}
		if processed == 0 {
			t.Fatal(name)
		}
	}
	if len(families) != 5 {
		t.Fatal(families)
	}
}

func TestUnreadableSettingsProtectTheWholeDocumentWithoutCreatingFiles(t *testing.T) {
	for _, content := range []string{
		`{"version":1,"instances":[{"id":"widget-1","x":0,"y":0,"settings":{"kind":"pedals","gap":"broken"}}]}`,
		`{"version":1,"instances":[],"instances":[]}`,
	} {
		m, path := studioAt(t, content)
		entries := func() int {
			all, err := os.ReadDir(strings.TrimSuffix(path, "layout.json"))
			if err != nil {
				t.Fatal(err)
			}
			return len(all)
		}
		before := entries()
		if view := m.view(pro); view.State != Protected || len(view.Instances) != 0 {
			t.Fatal(view.State)
		}
		refused(t, m, setting(t, `{"kind":"pedals","gap":2.7}`), hash(content), pro, "protected")
		unchanged(t, path, content)
		if entries() != before {
			t.Fatal("archivos nuevos")
		}
	}
}

func TestFreePlanCannotEditPaidFuelSettings(t *testing.T) {
	m, path := fixture(t)
	document := layout(t, path)
	object0(t, at(document, "instances", 0))["settings"] = map[string]any{"kind": "fuel-strategy"}
	bytes := replace(t, path, document)
	view := m.view(free)
	if !view.Instances[0].Locked {
		t.Fatal("abierto")
	}
	refused(t, m, setting(t, `{"kind":"fuel-strategy","historyRows":3}`), view.Revision, free, "denied")
	unchanged(t, path, bytes)
}

// Bytes exactos que escribe Rust.
func TestWriterBytes(t *testing.T) {
	for _, c := range []struct{ input, fixture, order string }{
		{`{"version":1,"future":{"z":0, "a":1},"instances":[{"id":"widget-1","x":1.0,"y":2.0,"future":{"z":0, "a":1},"settings":{"kind":"standings","private":{"z":0, "a":1}}}]}`,
			"studio-opacity", `{"field":"opacity","value":50}`},
		{`{"version":1,"instances":[{"id":"widget-1","x":1.0,"y":2.0,"settings":{"kind":"pedals","designSystem":"vantare","style":"neo","accent":"red","transparentBackground":false,"showBrakePeak":true,"gap":2.0,"future":{"z":0, "a":1}}}]}`,
			"studio-settings", `{"field":"settings","value":{"kind":"pedals","gap":2.7}}`},
	} {
		m, path := studioAt(t, c.input)
		view := m.view(pro)
		if view.State != Ready {
			t.Fatal(view.State)
		}
		apply(t, m, instance(t, "widget-1", c.order), view.Revision, pro)
		unchanged(t, path, native(t, "hub-host/fixtures/writer-bytes/"+c.fixture+".json"))
	}
	input := `[{"z":2,"a":1},[{"z":4,"a":3}]]`
	encoded, err := knownObject(nil, []byte(input))
	if err != nil || string(encoded) != native(t, "hub-host/fixtures/writer-bytes/studio-known-array.json") {
		t.Fatal(string(encoded), err)
	}
}

func TestDesignSystemPatchMatchesNativeForAllFamiliesAndLegacy(t *testing.T) {
	cases := list(t, tree(t, native(t, "hub-host/fixtures/studio-look-cases.json")))
	if len(cases) != 13 {
		t.Fatal(len(cases))
	}
	for _, c := range cases {
		settings, look := object0(t, at(c, "settings")), at(c, "look").(string)
		expected := normalized(t, settings, func(v domain.SettingsValue) domain.SettingsValue {
			switch s := v.(type) {
			case domain.StandingsSettings:
				s.DesignSystem = domain.Look(look)
				return s
			case domain.RelativeSettings:
				s.DesignSystem = domain.Look(look)
				return s
			case domain.DeltaSettings:
				s.DesignSystem = domain.Look(look)
				return s
			case domain.PedalsSettings:
				s.DesignSystem = domain.Look(look)
				return s
			case domain.FuelStrategySettings:
				s.DesignSystem = domain.Look(look)
				return s
			}
			t.Fatal("tipo no admitido")
			return v
		})
		expected["futureLookMember"] = map[string]any{"keep": 17}
		m, path := fixture(t)
		document := layout(t, path)
		stored := map[string]any{"futureLookMember": map[string]any{"keep": 17}}
		for k, v := range settings {
			stored[k] = v
		}
		object0(t, at(document, "instances", 0))["settings"] = stored
		replace(t, path, document)
		before := m.view(pro)
		if before.State != Ready {
			t.Fatal(at(c, "name"), before.State)
		}
		kind := settings["kind"].(string)
		saved := apply(t, m, setting(t, `{"kind":"`+kind+`","designSystem":"`+look+`"}`), before.Revision, pro)
		if !saved.CanUndo {
			t.Fatal(at(c, "name"))
		}
		actual := layout(t, path)
		same(t, at(actual, "instances", 0, "settings"), marshal(t, expected), at(c, "name"))
		object0(t, at(actual, "instances", 0))["settings"] = stored
		same(t, actual, marshal(t, document), at(c, "name"))
	}
}

func TestDuplicatePreservesOpaqueFieldsAndRatesWithOneUndo(t *testing.T) {
	for _, hz := range []string{"", "0", "40", "60"} {
		rate := ""
		if hz != "" {
			rate = `"widget-1":` + hz + `,`
		}
		before := strings.Replace(fixtureBytes, `"futureRoot"`,
			`"performance":{"level":"balanced","widgets":{`+rate+`"widget-2":15}},"futureRoot"`, 1)
		m, path := studioAt(t, before)
		view := m.view(pro)
		changed, added, err := m.Edit(duplicate("widget-1"), view.Revision, pro)
		// Una frecuencia huérfana no se hereda.
		if err != nil || added != "widget-3" || len(changed.Instances) != 2 {
			t.Fatal(added, err)
		}
		copied := changed.Instances[1]
		if copied.ID != added || copied.X != 68.5 || copied.Y != 82 {
			t.Fatal(copied)
		}
		if got := copied.Frequency.OverrideHz; (got == nil) != (hz == "") || got != nil && strconv.Itoa(int(*got)) != hz {
			t.Fatal(hz, got)
		}
		saved := contents(t, path)
		actual := layout(t, path)
		expected := object0(t, tree(t, marshal(t, at(actual, "instances", 0))))
		expected["id"], expected["x"], expected["y"] = added, 68.5, 82
		same(t, at(actual, "instances", 1), marshal(t, expected))
		if at(actual, "performance", "widgets", "widget-2") != 15.0 || strings.Count(saved, `{"a":  1.00}`) != 2 ||
			!strings.Contains(saved, `{"x":  2.50}`) || strings.Contains(marshal(t, changed), "Users") || len(m.undo) != 1 {
			t.Fatal(saved)
		}
		refused(t, m, duplicate("widget-1"), view.Revision, pro, "studioConflict")
		unchanged(t, path, saved)
		undone := apply(t, m, undo, changed.Revision, pro)
		unchanged(t, path, before)
		apply(t, m, redo, undone.Revision, pro)
		unchanged(t, path, saved)
	}
}

func TestDuplicateRejectsNonCatalogMissingLockedAndTheLimit(t *testing.T) {
	m, path := fixture(t)
	document := layout(t, path)
	factory := func(kind WidgetKind) any {
		d, _ := Defaults(kind)
		return tree(t, string(d.Settings))
	}
	object0(t, at(document, "instances", 0))["settings"] = factory(CarDamageNumbers)
	bytes := replace(t, path, document)
	before := m.view(pro)
	if before.Instances[0].Kind != CarDamageNumbers || before.Instances[0].Locked || inCatalog(CarDamageNumbers) {
		t.Fatal(before.Instances)
	}
	for _, e := range []Edit{add(CarDamageNumbers), duplicate("widget-1")} {
		refused(t, m, e, before.Revision, pro, "denied")
		unchanged(t, path, bytes)
	}
	if len(m.undo) != 0 {
		t.Fatal("historial")
	}
	object0(t, at(document, "instances", 0))["settings"] = factory(Radar)
	bytes = replace(t, path, document)
	view := m.view(free)
	if !view.Instances[0].Locked {
		t.Fatal("abierto")
	}
	for _, c := range []struct {
		source string
		access *ipc.CatalogAccess
	}{{"widget-1", free}, {"widget-1", nil}, {"absent", pro}} {
		refused(t, m, duplicate(c.source), view.Revision, c.access, "denied")
		unchanged(t, path, bytes)
	}
	bytes = filled(t, path, 1, nil)
	refused(t, m, duplicate("widget-1"), m.view(pro).Revision, pro, "denied")
	unchanged(t, path, bytes)
}

// La mini la crea el lector de los overlays: la copia es solo del aviso y no
// pisa la identidad de la mini que ya había.
func TestDuplicateSessionAlertsCopiesOnlyTheParent(t *testing.T) {
	d, _ := Defaults(SessionAlerts)
	seed := `{"version":1,"instances":[{"id":"widget-1","x":48.5,"y":62.0,"settings":` + string(d.Settings) + `}]}`
	original, err := ipc.LayoutFromJSON([]byte(seed))
	if err != nil || len(original.Instances) != 2 {
		t.Fatal(original.Instances, err)
	}
	original.Instances[1].X, original.Instances[1].Y = 1400, 100
	before := marshal(t, original)
	m, path := studioAt(t, before)
	after, added, err := m.Edit(duplicate("widget-1"), m.view(pro).Revision, pro)
	if err != nil || added != "widget-2" || len(after.Instances) != 2 {
		t.Fatal(added, len(after.Instances), err)
	}
	all := list(t, layout(t, path)["instances"])
	if len(all) != 3 || at(all[1], "x") != 1400.0 || at(all[2], "settings", "companionFor") != nil {
		t.Fatal(all)
	}
	saved, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	effective, err := ipc.LayoutFromJSON(saved)
	if err != nil || len(effective.Instances) != 4 {
		t.Fatal(effective.Instances, err)
	}
	for _, mini := range effective.Instances {
		switch mini.ID {
		case "widget-1-mini":
			if mini.X != 1400 || mini.Y != 100 {
				t.Fatal("se movió la mini anterior", mini)
			}
		case added + "-mini":
			if mini.X != 1694 || mini.Y != 92 {
				t.Fatal(mini)
			}
		}
	}
	apply(t, m, undo, after.Revision, pro)
	unchanged(t, path, before)
}

func TestDuplicateSessionAlertsReservesTheImplicitMiniIdentity(t *testing.T) {
	alerts, _ := Defaults(SessionAlerts)
	radar, _ := Defaults(Radar)
	before := `{"version":1,"instances":[{"id":"widget-1","x":48.5,"y":62.0,"settings":` + string(alerts.Settings) +
		`},{"id":"widget-2-mini","x":100,"y":200,"settings":` + string(radar.Settings) + `}]}`
	m, path := studioAt(t, before)
	_, added, err := m.Edit(duplicate("widget-1"), m.view(pro).Revision, pro)
	if err != nil || added != "widget-3" {
		t.Fatal(added, err)
	}
	same(t, at(layout(t, path), "instances", 1), marshal(t, at(tree(t, before), "instances", 1)))
}

func TestColumnFormatVectorsWriteAndRestoreExactBytes(t *testing.T) {
	cases := generated[[]struct {
		Format   map[string]any
		Accepted bool
	}](t, "studioColumnFormatCases")
	if len(cases) != 15 {
		t.Fatal(len(cases))
	}
	for _, key := range columnKeys {
		for _, metric := range []string{"lastLap", "bestLap"} {
			for _, c := range cases {
				column := map[string]any{"id": "saved", "metricId": metric, "format": map[string]any{
					"mode": "surname", "maxChars": nil, "display": "compact", "decimals": 1, "future": 7}}
				before := marshal(t, map[string]any{"version": 1, "instances": []any{map[string]any{
					"id": "widget-1", "x": 10, "y": 20, "settings": map[string]any{"kind": "standings",
						"columns": []any{column}, "practiceColumns": []any{column}, "qualifyingColumns": []any{column}}}}})
				m, path := studioAt(t, before)
				view := m.view(pro)
				order := marshal(t, map[string]any{"field": "settings", "value": map[string]any{
					"kind": "standings", key: []any{map[string]any{"metric": metric, "format": c.Format}}}})
				var patch InstancePatch
				err := patch.UnmarshalJSON([]byte(order))
				if err == nil {
					_, _, err = m.Edit(Edit{Op: "instance", ID: "widget-1", Patch: &patch}, view.Revision, pro)
				}
				if (err == nil) != c.Accepted {
					t.Fatal(c.Format, err)
				}
				saved := contents(t, path)
				if err != nil {
					unchanged(t, path, before)
					if m.view(pro).CanUndo {
						t.Fatal("historial")
					}
					continue
				}
				expected := object0(t, tree(t, before))
				format := object0(t, at(expected, "instances", 0, "settings", key, 0, "format"))
				for field, value := range c.Format {
					if field == "mode" && value == nil {
						value = ""
					}
					format[field] = value
				}
				actual := layout(t, path)
				for _, all := range columnKeys {
					same(t, at(actual, "instances", 0, "settings", all, 0, "format"),
						marshal(t, at(expected, "instances", 0, "settings", all, 0, "format")), key, metric, c.Format)
				}
				if saved != before {
					apply(t, m, undo, m.view(pro).Revision, pro)
					unchanged(t, path, before)
					apply(t, m, redo, m.view(pro).Revision, pro)
					unchanged(t, path, saved)
				}
			}
		}
	}
}

func TestColumnFormatsFailClosedWithoutWritingOrHistory(t *testing.T) {
	m, path := fixture(t)
	view := m.view(pro)
	edit := setting(t, `{"kind":"standings","columns":[{"metric":"lastLap","format":{"display":"compact","decimals":2}}]}`)
	refused(t, m, edit, strings.Repeat("0", 64), pro, "studioConflict")
	refused(t, m, edit, view.Revision, nil, "denied")
	unchanged(t, path, fixtureBytes)
	if m.view(pro).CanUndo {
		t.Fatal("historial")
	}
	write(t, path, []byte("broken"))
	refused(t, m, edit, hash("broken"), pro, "protected")
	unchanged(t, path, "broken")
}

func TestTimeFormatOverrideDetachesOnlyTheChosenSession(t *testing.T) {
	bytes := `{"instances":[{"id":"widget-1","settings":{"columns":[{"format":{"decimals":1,"display":"compact","future":7,"maxChars":null,"mode":""},"id":"saved","metricId":"lastLap"}],"kind":"standings"},"x":10,"y":20}],"version":1}`
	m, path := studioAt(t, bytes)
	initial := m.view(pro)
	if initial.State != Ready {
		t.Fatal(initial.State)
	}
	after := apply(t, m, setting(t, `{"kind":"standings","practiceColumns":[{"metric":"lastLap","format":{"display":null,"decimals":null,"mode":null}}]}`), initial.Revision, pro)
	stored := object0(t, at(layout(t, path), "instances", 0, "settings"))
	if at(stored, "columns", 0, "format", "display") != "compact" || stored["qualifyingColumns"] != nil {
		t.Fatal(stored)
	}
	format := object0(t, at(stored, "practiceColumns", 0, "format"))
	same(t, []any{format["mode"], format["display"], format["decimals"], format["future"]}, `["",null,null,7]`)
	apply(t, m, undo, after.Revision, pro)
	unchanged(t, path, bytes)
}
