package studio

// Port de studio_geometry_tests.rs y de lo que el anfitrión usa de
// studio/geometry_tests.rs y monitor.rs. El ajuste magnético, las flechas y el
// encaje de la vista son gestos de la interfaz: el anfitrión no los ejecuta.

import (
	"math"
	"os"
	"strings"
	"testing"
	"time"
)

func move0(x, y string) string { return `{"kind":"move","x":` + x + `,"y":` + y + `}` }

func size(x, y, w, h float64) string {
	return `{"kind":"resize","x":` + num(x) + `,"y":` + num(y) + `,"width":` + num(w) + `,"height":` + num(h) + `}`
}

func num(v float64) string {
	data, _ := Coordinate(v).MarshalJSON()
	return string(data)
}

func TestOneGeometryOrderIsOneWriteAndOneUndo(t *testing.T) {
	m, path := fixture(t)
	initial := m.view(pro)
	moved := apply(t, m, geometry(t, move0("120.25", "-12.5")), initial.Revision, pro)
	if moved.Instances[0].X != 120.25 || moved.Instances[0].CanvasPlacement != "outside" || len(m.undo) != 1 {
		t.Fatalf("%+v", moved.Instances[0])
	}
	saved := contents(t, path)
	for _, raw := range []string{`{"a":  1.00}`, `{"x":  2.50}`, `{"path":"C:/Users/private"}`} {
		if !strings.Contains(saved, raw) {
			t.Fatal(saved)
		}
	}
	same := apply(t, m, geometry(t, move0("120.25", "-12.5")), moved.Revision, pro)
	if same.Revision != moved.Revision || len(m.undo) != 1 {
		t.Fatal("sin cambio")
	}
	undone := apply(t, m, undo, moved.Revision, pro)
	unchanged(t, path, fixtureBytes)
	apply(t, m, redo, undone.Revision, pro)
	unchanged(t, path, saved)
}

func TestStaleRevisionConflictsWithoutReplayOrMutation(t *testing.T) {
	a, path := fixture(t)
	old := a.view(pro)
	b := New(a.files, path)
	b.Monitors = oneMonitor
	current := apply(t, b, geometry(t, move0("500", "200")), old.Revision, pro)
	bytes := contents(t, path)
	_, _, err := a.Edit(geometry(t, move0("10", "10")), old.Revision, pro)
	failed(t, err, "studioConflict")
	if data := conflictOf(t, err); data.Current.Revision != current.Revision || data.Current.CanUndo {
		t.Fatalf("%+v", data.Current)
	}
	unchanged(t, path, bytes)
	if len(a.undo) != 0 {
		t.Fatal("historial")
	}
}

func TestResizeEnforcesAspectAndLimitsAndAutoKeepsExtensions(t *testing.T) {
	m, path := fixture(t)
	document := layout(t, path)
	object0(t, at(document, "instances", 0, "geometry"))["future"] = map[string]any{"keep": []int{1, 2}}
	replace(t, path, document)
	const aspect = 338.0 / 304.0
	sized := apply(t, m, geometry(t, size(48.5, 62, 676, 608)), m.view(pro).Revision, pro)
	item := sized.Instances[0]
	w, h := float64(item.Size.Width), float64(item.Size.Height)
	if item.SizeMode != "explicit" || w > 3840 || h > 2160+1e-9 || math.Abs(w/h-aspect) >= 1e-9 {
		t.Fatalf("%+v", item)
	}
	unlocked := apply(t, m, geometry(t, `{"kind":"aspectLocked","value":false}`), sized.Revision, pro)
	again := apply(t, m, geometry(t, `{"kind":"aspectLocked","value":false}`), unlocked.Revision, pro)
	if again.Revision != unlocked.Revision {
		t.Fatal("repetir")
	}
	stretched := apply(t, m, geometry(t, size(48.5, 62, 64, 2160)), unlocked.Revision, pro)
	if stretched.Instances[0].Size != (OverlaySize{64, 2160}) {
		t.Fatal(stretched.Instances[0].Size)
	}
	auto := apply(t, m, geometry(t, `{"kind":"autoSize"}`), stretched.Revision, pro)
	if auto.Instances[0].SizeMode != "auto" || auto.Instances[0].AspectLocked {
		t.Fatalf("%+v", auto.Instances[0])
	}
	same(t, at(layout(t, path), "instances", 0, "geometry", "future"), `{"keep":[1,2]}`)
	saved := contents(t, path)
	if again := apply(t, m, geometry(t, `{"kind":"autoSize"}`), auto.Revision, pro); again.Revision != auto.Revision {
		t.Fatal("automático dos veces")
	}
	unchanged(t, path, saved)
}

func TestCanvasSelectionAndAnchorsAreDurableAndUndoable(t *testing.T) {
	m, path := fixture(t)
	before := m.view(pro)
	if before.Canvas.Width != 1920 || before.Canvas.Height != 1080 || before.Canvas.Source != "monitor" {
		t.Fatal(before.Canvas)
	}
	custom := apply(t, m, canvas(t, `{"kind":"custom","width":2560.5,"height":1440}`), before.Revision, pro)
	if *custom.Canvas != (CanvasView{2560.5, 1440, "custom"}) {
		t.Fatal(custom.Canvas)
	}
	same := apply(t, m, canvas(t, `{"kind":"custom","width":2560.5,"height":1440}`), custom.Revision, pro)
	if same.Revision != custom.Revision || len(m.undo) != 1 {
		t.Fatal("repetir lienzo")
	}
	anchored := apply(t, m, geometry(t, `{"kind":"anchor","column":2,"row":2}`), custom.Revision, pro)
	if anchored.Instances[0].X != 2560.5-338 || anchored.Instances[0].Y != 1440-304 {
		t.Fatal(anchored.Instances[0])
	}
	monitor := apply(t, m, canvas(t, `{"kind":"monitor"}`), anchored.Revision, pro)
	if _, ok := layout(t, path)["canvasResolution"]; ok {
		t.Fatal("sigue el lienzo")
	}
	if again := apply(t, m, canvas(t, `{"kind":"monitor"}`), monitor.Revision, pro); again.Revision != monitor.Revision {
		t.Fatal("repetir monitor")
	}
	undone := apply(t, m, undo, monitor.Revision, pro)
	if undone.Canvas.Width != 2560.5 {
		t.Fatal(undone.Canvas)
	}
	bytes := contents(t, path)
	for _, choice := range []string{`{"kind":"custom","width":63,"height":1080}`, `{"kind":"custom","width":1920,"height":32769}`} {
		refused(t, m, canvas(t, choice), undone.Revision, pro, "rejected")
		unchanged(t, path, bytes)
	}
}

func TestCoordinatesAreCanvasLocalAndADropOutsideHasNoEffect(t *testing.T) {
	m, path := fixture(t)
	document := layout(t, path)
	object0(t, at(document, "instances", 0))["x"] = -1800
	replace(t, path, document)
	m.Monitors = leftMonitor
	current := m.view(pro)
	if current.Instances[0].X != 120 {
		t.Fatal(current.Instances[0].X)
	}
	moved := apply(t, m, geometry(t, move0("80.5", "90")), current.Revision, pro)
	if at(layout(t, path), "instances", 0, "x") != -1839.5 {
		t.Fatal(contents(t, path))
	}
	bytes := contents(t, path)
	for _, point := range [][2]float64{{-1, 20}, {20, -1}, {1920, 20}, {20, 1080}} {
		refused(t, m, addAt(Delta, point[0], point[1]), moved.Revision, pro, "rejected")
		unchanged(t, path, bytes)
	}
	added, id, err := m.Edit(addAt(Delta, 400.25, 70), moved.Revision, pro)
	if err != nil || id != "widget-2" || added.Instances[1].X != 400.25 || at(layout(t, path), "instances", 1, "x") != -1519.75 {
		t.Fatal(id, err)
	}
}

func TestBadGeometryNoRightsAndMissingMonitorNeverWrite(t *testing.T) {
	m, path := fixture(t)
	initial := m.view(pro)
	for _, change := range []string{`{"kind":"anchor","column":3,"row":0}`, size(1, 1, 0, 20), size(1, 1, 20, -1)} {
		refused(t, m, geometry(t, change), initial.Revision, pro, "rejected")
		unchanged(t, path, fixtureBytes)
	}
	refused(t, m, geometry(t, `{"kind":"autoSize"}`), initial.Revision, nil, "denied")
	refused(t, m, canvas(t, `{"kind":"monitor"}`), initial.Revision, nil, "denied")
	missing, path := fixture(t)
	missing.Monitors = noMonitors
	disconnected := missing.view(pro)
	if disconnected.State != MonitorUnavailable || disconnected.Monitor != nil {
		t.Fatal(disconnected.State)
	}
	refused(t, missing, geometry(t, move0("1", "1")), initial.Revision, pro, "protected")
	unchanged(t, path, fixtureBytes)
}

func TestResettingAComponentWithUnknownFieldsKeepsIt(t *testing.T) {
	m, path := fixture(t)
	document := layout(t, path)
	object0(t, at(document, "instances", 0, "geometry", "size"))["future"] = map[string]any{"keep": true}
	document["canvasResolution"] = map[string]any{"width": 1920, "height": 1080, "future": map[string]any{"keep": true}}
	bytes := replace(t, path, document)
	current := m.view(pro)
	refused(t, m, geometry(t, `{"kind":"autoSize"}`), current.Revision, pro, "protected")
	refused(t, m, canvas(t, `{"kind":"monitor"}`), current.Revision, pro, "protected")
	unchanged(t, path, bytes)
}

func TestCrossingToAnotherMonitorKeepsTheSessionCanvas(t *testing.T) {
	m, path := fixture(t)
	document := layout(t, path)
	second := object0(t, tree(t, marshal(t, at(document, "instances", 0))))
	second["id"], second["x"] = "widget-2", 200
	document["instances"] = append(list(t, document["instances"]), second)
	replace(t, path, document)
	m.Monitors = twoMonitors
	before := m.view(pro)
	moved := apply(t, m, geometry(t, move0("2100", "100")), before.Revision, pro)
	same(t, moved.Canvas, marshal(t, before.Canvas))
	same(t, moved.Instances[1], marshal(t, before.Instances[1]))
	if moved.Instances[0].CanvasPlacement != "outside" {
		t.Fatal("dentro")
	}
	same(t, m.view(pro), marshal(t, moved))
	undone := apply(t, m, undo, moved.Revision, pro)
	same(t, undone.Instances, marshal(t, before.Instances))
	same(t, undone.Canvas, marshal(t, before.Canvas))
	redone := apply(t, m, redo, undone.Revision, pro)
	same(t, redone.Instances, marshal(t, moved.Instances))
	same(t, m.view(pro), marshal(t, redone))
}

func TestRevisionComesBeforeAnInvalidDocumentAndResizeIsNotAdjusted(t *testing.T) {
	m, path := fixture(t)
	before := m.view(pro)
	for _, change := range []string{size(0, 0, 40000, 50000), move0("100001", "0"), move0("0", "-100001")} {
		refused(t, m, geometry(t, change), before.Revision, pro, "rejected")
		unchanged(t, path, fixtureBytes)
	}
	write(t, path, []byte("{broken"))
	refused(t, m, geometry(t, `{"kind":"autoSize"}`), before.Revision, pro, "studioConflict")
	refused(t, m, geometry(t, `{"kind":"autoSize"}`), hash("{broken"), pro, "protected")
	unchanged(t, path, "{broken")
}

// sized deja la instancia con un tamaño explícito y devuelve lo escrito.
func sized(t testing.TB, width, height float64) (*Module, string, View, string) {
	t.Helper()
	m, path := fixture(t)
	document := layout(t, path)
	object0(t, at(document, "instances", 0, "geometry"))["size"] = map[string]any{"width": width, "height": height}
	bytes := replace(t, path, document)
	return m, path, m.view(pro), bytes
}

func resizeTo(t testing.TB, before View, width, height float64) Edit {
	t.Helper()
	item := before.Instances[0]
	return geometry(t, size(float64(item.X), float64(item.Y), width, height))
}

func TestFloatingPointDriftDoesNotWriteOrCreateUndo(t *testing.T) {
	m, path, before, bytes := sized(t, 84, 42)
	after := apply(t, m, resizeTo(t, before, 84.00000000000006, 42), before.Revision, pro)
	if after.Revision != before.Revision || len(m.undo) != 0 {
		t.Fatal("cambió")
	}
	unchanged(t, path, bytes)
}

func TestASizeRoundTrippedThroughF32DoesNotWrite(t *testing.T) {
	m, path, before, bytes := sized(t, 84.3, 42.15)
	w, h := float32(84.3), float32(42.15)
	after := apply(t, m, resizeTo(t, before, float64(w), float64(h)), before.Revision, pro)
	same(t, after, marshal(t, before))
	unchanged(t, path, bytes)
	// Un cambio real y representable sí se escribe.
	changed := apply(t, m, resizeTo(t, before,
		float64(math.Nextafter32(w, 1e9)), float64(math.Nextafter32(h, 1e9))), before.Revision, pro)
	if changed.Revision == before.Revision || len(m.undo) != 1 {
		t.Fatal("tragado")
	}
}

func TestRoundingDoesNotChangeLockedAspectOrRelaxLimits(t *testing.T) {
	for _, c := range []struct {
		stored        float64
		width, height float32
	}{{84.3, 84.3, 42}, {3840, 3840, 1920}} {
		m, path, before, bytes := sized(t, c.stored, float64(c.height))
		same(t, apply(t, m, resizeTo(t, before, float64(c.width), float64(c.height)), before.Revision, pro), marshal(t, before))
		if c.width > 100 {
			refused(t, m, resizeTo(t, before, 3840.00001, 1920.000005), before.Revision, pro, "rejected")
		}
		unchanged(t, path, bytes)
		if len(m.undo) != 0 {
			t.Fatal("historial")
		}
	}
}

func TestDisconnectingThePinnedMonitorProtectsWithoutChoosingAnother(t *testing.T) {
	m, path := fixture(t)
	m.Monitors = twoMonitors
	before := m.view(pro)
	m.Monitors = func() []Monitor { return twoMonitors()[1:] }
	if state := m.view(pro).State; state != MonitorUnavailable {
		t.Fatal(state)
	}
	refused(t, m, geometry(t, move0("100", "100")), before.Revision, pro, "protected")
	unchanged(t, path, fixtureBytes)
	m.Monitors = twoMonitors
	same(t, m.view(pro), marshal(t, before))
}

func TestACustomCanvasNeverReplacesThePinnedMonitorSize(t *testing.T) {
	m, _ := fixture(t)
	m.Monitors = twoMonitors
	before := m.view(pro)
	detected := *before.Monitor
	if detected != (OverlaySize{1920, 1080}) {
		t.Fatal(detected)
	}
	custom := apply(t, m, canvas(t, `{"kind":"custom","width":1280,"height":720}`), before.Revision, pro)
	if *custom.Monitor != detected || *custom.Canvas != (CanvasView{1280, 720, "custom"}) || *m.view(pro).Monitor != detected {
		t.Fatal(custom.Monitor, custom.Canvas)
	}
	back := apply(t, m, canvas(t, `{"kind":"monitor"}`), custom.Revision, pro)
	if *back.Monitor != detected || *back.Canvas != (CanvasView{1920, 1080, "monitor"}) {
		t.Fatal(back.Canvas)
	}
	apply(t, m, undo, back.Revision, pro)
	if *m.view(pro).Monitor != detected {
		t.Fatal("monitor")
	}
	m.Monitors = func() []Monitor { return twoMonitors()[1:] }
	if missing := m.view(pro); missing.State != MonitorUnavailable || missing.Monitor != nil {
		t.Fatal(missing.State)
	}
}

// El límite de la trama cuenta todo lo que viaja, monitor incluido.
func TestSettingsFrameGuardCountsTheMonitor(t *testing.T) {
	m, _ := fixture(t)
	o, err := m.open()
	if err != nil {
		t.Fatal(err)
	}
	item := o.selectable(pro)[0]
	probe := func(length int) (bool, Instance) {
		stored, err := parseObject([]byte(`{"kind":"standings","columns":[{"id":"` + strings.Repeat("x", length) + `","metricId":"driverName"}]}`))
		if err != nil {
			t.Fatal(err)
		}
		typed, err := typedSettings(Standings, stored)
		if err != nil {
			t.Fatal(err)
		}
		candidate := item
		candidate.Settings = &typed
		view := unavailable(Ready, pro)
		view.Instances, view.Canvas = []Instance{candidate}, &o.canvas
		return m.fits(view), candidate
	}
	low, high := 0, frameLimit
	for low < high {
		middle := low + (high-low+1)/2
		if ok, _ := probe(middle); ok {
			low = middle
		} else {
			high = middle - 1
		}
	}
	fits, candidate := probe(low)
	over, _ := probe(low + 1)
	if !fits || over {
		t.Fatal(low)
	}
	o.projected[0] = candidate
	if m.fitsFrame(o, pro) {
		t.Fatal("el monitor no cuenta")
	}
}

func TestMonitorAndDocumentFailuresAreDistinctAndRecoverWithoutWrites(t *testing.T) {
	m, path := fixture(t)
	m.Monitors = twoMonitors
	host := newHost(pro)
	initial := host.tick(t, m, 0)
	if initial == nil || initial.State != Ready {
		t.Fatal(initial)
	}
	m.Monitors = noMonitors
	missing := host.tick(t, m, 500*time.Millisecond)
	if missing.State != MonitorUnavailable || missing.Canvas != nil || missing.Monitor != nil {
		t.Fatal(missing)
	}
	unchanged(t, path, fixtureBytes)
	if host.tick(t, m, time.Second) != nil {
		t.Fatal("repetido")
	}
	write(t, path, []byte("broken"))
	protected := host.tick(t, m, 1500*time.Millisecond)
	if protected.State != Protected || protected.Canvas != nil || protected.Monitor != nil {
		t.Fatal(protected)
	}
	unchanged(t, path, "broken")
	write(t, path, []byte(fixtureBytes))
	if got := host.tick(t, m, 2*time.Second); got.State != MonitorUnavailable {
		t.Fatal(got.State)
	}
	m.Monitors = twoMonitors
	same(t, host.tick(t, m, 2500*time.Millisecond), marshal(t, initial))
	unchanged(t, path, fixtureBytes)
	if len(m.undo)+len(m.redo) != 0 {
		t.Fatal("historial")
	}
}

func TestMissingMonitorKeepsMutationErrorsAndHideAvailable(t *testing.T) {
	m, path := fixture(t)
	m.Monitors = noMonitors
	refused(t, m, canvas(t, `{"kind":"monitor"}`), hash(fixtureBytes), pro, "protected")
	_, _, err := m.Edit(canvas(t, `{"kind":"monitor"}`), strings.Repeat("0", 64), pro)
	failed(t, err, "studioConflict")
	if conflictOf(t, err).Current.State != MonitorUnavailable {
		t.Fatal("estado")
	}
	_, err = m.Track(true, pro)
	failed(t, err, "protected")
	marker := strings.TrimSuffix(path, ".json") + ".show.json"
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("escrito")
	}
	write(t, marker, []byte("7"))
	hidden, err := m.Track(false, nil)
	if err != nil || hidden.Showing || hidden.State != MonitorUnavailable {
		t.Fatal(hidden.State, err)
	}
	unchanged(t, path, fixtureBytes)
}

func TestBoundedSizeHandlesExtremeAspectsAndBadNumbers(t *testing.T) {
	for _, c := range []struct{ previous, expected pair }{
		{pair{100_000, 1}, pair{3840, 32}}, {pair{1, 100_000}, pair{64, 2160}},
	} {
		next, ok := boundedSize(c.previous, pair{c.previous.x + 10, c.previous.y + 10}, true)
		if !ok || !near(next.x, c.expected.x) || !near(next.y, c.expected.y) {
			t.Fatal(next, ok)
		}
	}
	if _, ok := boundedSize(pair{338, 364}, pair{math.NaN(), 1}, true); ok {
		t.Fatal("NaN")
	}
	if _, ok := anchor(pair{300, 200}, pair{1920, 1080}, 3, 0); ok {
		t.Fatal("ancla")
	}
	if got, _ := anchor(pair{300, 200}, pair{64, 64}, 1, 1); got != (pair{-118, -68}) {
		t.Fatal(got)
	}
	if _, ok := freeSpot(pair{math.SmallestNonzeroFloat64, 1000}, pair{1, 1}, nil); ok {
		t.Fatal("lienzo")
	}
	for _, v := range []float64{math.NaN(), math.Inf(1), math.Inf(-1), math.MaxFloat64} {
		if _, err := coordinate(v); err == nil {
			t.Fatal(v)
		}
	}
}

func TestLogicalUnitsAndMonitorChoice(t *testing.T) {
	left, _ := monitorFrom(-2560, 0, 0, 1440, 144, false)
	main, _ := monitorFrom(0, 0, 1920, 1080, 96, true)
	scaled := 2560.0 / 1.5
	if left.X != -scaled || left.Width != scaled || left.Height != 960 {
		t.Fatal(left)
	}
	got, _ := chooseMonitor([]Monitor{main, left}, []position{{pair{-1500, 100}, false}, {pair{-1000, 200}, true}})
	if got != left {
		t.Fatal(got)
	}
	if got, _ := chooseMonitor([]Monitor{left, main}, []position{{pair{-3000, 0}, true}}); got != main {
		t.Fatal(got)
	}
	if got, _ := chooseMonitor([]Monitor{left}, nil); got != left {
		t.Fatal(got)
	}
	if _, ok := chooseMonitor(nil, []position{{pair{0, 0}, true}}); ok {
		t.Fatal("sin monitores")
	}
	for _, dpi := range []uint32{96, 0} {
		right := int32(100)
		if dpi != 0 {
			right = 0
		}
		if _, ok := monitorFrom(0, 0, right, 100, dpi, true); ok {
			t.Fatal("rectángulo")
		}
	}
}

// La llamada a Windows devuelve como mucho 64 monitores y unidades utilizables;
// en un equipo sin escritorio, ninguno.
func TestMonitorSnapshotIsBoundedAndRepeatable(t *testing.T) {
	first := snapshotMonitors()
	if len(first) > monitorLimit {
		t.Fatal(len(first))
	}
	for _, m := range first {
		if !(m.Width > 0 && m.Height > 0) {
			t.Fatal(m)
		}
	}
	if second := snapshotMonitors(); len(second) != len(first) {
		t.Fatal(first, second)
	}
}
