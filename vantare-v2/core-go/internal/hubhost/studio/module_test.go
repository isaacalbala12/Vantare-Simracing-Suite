package studio

// Port de protocol/modules/studio/dispatch_tests.rs y lo que la vista previa
// pide al estudio.

import (
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/ipc"
)

type host struct {
	module.Host
	live, subscribed, verified bool
	catalog                    ipc.CatalogAccess
	now                        time.Time
	events                     []View
}

func newHost(access *ipc.CatalogAccess) *host {
	h := &host{subscribed: true, now: time.Unix(1000, 0)}
	if access != nil {
		h.verified, h.catalog = true, *access
	}
	return h
}

func (h *host) Status() module.CoreStatus {
	return module.CoreStatus{Live: h.live, Access: module.AccessView{Verified: h.verified}}
}
func (h *host) Policy() any            { return ipc.Policy{Catalog: h.catalog} }
func (h *host) Subscribed(string) bool { return h.subscribed }
func (h *host) Now() time.Time         { return h.now }
func (h *host) Emit(topic string, payload any) error {
	h.events = append(h.events, payload.(module.Value[View]).Value)
	return nil
}

// tick da una vuelta al cabo de after y devuelve lo emitido, o nil.
func (h *host) tick(t testing.TB, m *Module, after time.Duration) *View {
	t.Helper()
	before := len(h.events)
	h.now = time.Unix(1000, 0).Add(after)
	if err := m.Tick(h); err != nil {
		t.Fatal(err)
	}
	if len(h.events) == before {
		return nil
	}
	return &h.events[before]
}

func conflictOf(t testing.TB, err error) conflictData {
	t.Helper()
	var failure *module.Error
	if !errors.As(err, &failure) {
		t.Fatal(err)
	}
	data, ok := failure.Data.(conflictData)
	if !ok {
		t.Fatal(err)
	}
	return data
}

// ask manda una petición como la manda la interfaz.
func ask(t testing.TB, m *Module, h module.Host, method string, params map[string]any) (any, error) {
	t.Helper()
	body := map[string]any{"method": method}
	for k, v := range params {
		body[k] = v
	}
	return m.Request(h, 42, method, json.RawMessage(marshal(t, body)))
}

func TestMutationsAreDeniedInLiveOrWithoutRightsWithoutTouchingFiles(t *testing.T) {
	const content = `{"version":1,"instances":[]}`
	m, path := studioAt(t, content)
	zero := strings.Repeat("0", 64)
	for _, live := range []bool{false, true} {
		h := newHost(pro)
		h.live, h.verified = live, live
		for method, params := range map[string]map[string]any{
			"studio.add":      {"kind": "delta", "baseRevision": zero},
			"studio.instance": {"id": "widget-1", "baseRevision": zero, "patch": map[string]any{"field": "opacity", "value": 50}},
			"studio.track":    {"show": true},
			"studio.undo":     {"baseRevision": zero},
		} {
			_, err := ask(t, m, h, method, params)
			failed(t, err, "denied")
			unchanged(t, path, content)
			if _, err := os.Stat(strings.TrimSuffix(path, ".json") + ".show.json"); !os.IsNotExist(err) {
				t.Fatal("escrito")
			}
		}
		if _, err := ask(t, m, h, "studio.get", nil); err != nil {
			t.Fatal(err)
		}
	}
}

func TestHideRemainsAvailableLiveWithoutRightsAndABrokenDocument(t *testing.T) {
	m, path := studioAt(t, "broken")
	show := strings.TrimSuffix(path, ".json") + ".show.json"
	write(t, show, []byte("any request"))
	h := newHost(nil)
	h.live = true
	reply, err := ask(t, m, h, "studio.track", map[string]any{"show": false})
	if err != nil || reply.(module.Value[View]).Value.Showing {
		t.Fatal(err)
	}
	unchanged(t, path, "broken")
	if _, err := os.Stat(show); !os.IsNotExist(err) {
		t.Fatal("sigue")
	}
}

func TestPollingIsSubscriptionScopedAndNeverDuplicates(t *testing.T) {
	m, path := fixture(t)
	h := newHost(pro)
	h.subscribed = false
	if h.tick(t, m, 0) != nil {
		t.Fatal("sin suscripción")
	}
	h.subscribed, h.live = true, true
	if h.tick(t, m, 0) != nil {
		t.Fatal("en pista")
	}
	if err := m.Subscribe(h, topic); err != nil || len(h.events) != 0 {
		t.Fatal("en pista no se manda", err)
	}
	h.live = false
	if err := m.Subscribe(h, topic); err != nil || len(h.events) != 1 {
		t.Fatal(err)
	}
	first := h.events[0]
	if h.tick(t, m, 0) != nil {
		t.Fatal("repetido")
	}
	write(t, path, []byte(fixtureBytes+" "))
	if h.tick(t, m, 499*time.Millisecond) != nil {
		t.Fatal("antes de 500 ms")
	}
	if got := h.tick(t, m, 500*time.Millisecond); got == nil || got.Revision == first.Revision {
		t.Fatal(got)
	}
	if h.tick(t, m, time.Second) != nil {
		t.Fatal("sin cambios")
	}
	revision := m.revision
	write(t, path, []byte(fixtureBytes+"  "))
	h.subscribed = false
	if h.tick(t, m, 1500*time.Millisecond) != nil || m.revision != revision {
		t.Fatal("sin suscripción no lee")
	}
	// Al volver a mirar se manda de inmediato.
	h.subscribed = true
	if h.tick(t, m, 1501*time.Millisecond) == nil {
		t.Fatal("al volver")
	}
}

func TestGeometryCanvasAndDropRequireRightsAndNotLive(t *testing.T) {
	bytes := `{"version":1,"instances":[{"id":"widget-1","x":48.5,"y":62,"settings":{"kind":"delta"}}]}`
	m, path := studioAt(t, bytes)
	move := map[string]any{"id": "widget-1", "change": map[string]any{"kind": "move", "x": 100, "y": 200}, "baseRevision": hash(bytes)}
	requests := []struct {
		method string
		params map[string]any
	}{
		{"studio.geometry", move},
		{"studio.canvas", map[string]any{"resolution": map[string]any{"kind": "custom", "width": 2560, "height": 1440}, "baseRevision": hash(bytes)}},
		{"studio.add", map[string]any{"kind": "delta", "at": map[string]any{"x": 400, "y": 300}, "baseRevision": hash(bytes)}},
	}
	for _, current := range []bool{true, false} {
		h := newHost(pro)
		h.live, h.verified = current, current
		for _, r := range requests {
			_, err := ask(t, m, h, r.method, r.params)
			failed(t, err, "denied")
			unchanged(t, path, bytes)
		}
	}
	h := newHost(pro)
	reply, err := ask(t, m, h, "studio.geometry", move)
	if err != nil || reply.(module.Value[View]).Value.Instances[0].X != 100 {
		t.Fatal(err)
	}
	saved := contents(t, path)
	if saved == bytes {
		t.Fatal("sin escribir")
	}
	for range 2 {
		_, err := ask(t, m, h, "studio.geometry", move)
		failed(t, err, "studioConflict")
		unchanged(t, path, saved)
		if len(m.undo) != 1 {
			t.Fatal(len(m.undo))
		}
	}
}

func TestDuplicateRequestReturnsTheNewIDAndView(t *testing.T) {
	bytes := `{"version":1,"instances":[{"id":"widget-1","x":48,"y":62,"settings":{"kind":"delta"}}]}`
	m, path := studioAt(t, bytes)
	reply, err := ask(t, m, newHost(pro), "studio.duplicate", map[string]any{"id": "widget-1", "baseRevision": hash(bytes)})
	if err != nil {
		t.Fatal(err)
	}
	added := reply.(addedReply)
	if added.Added != "widget-2" || len(added.Value.Instances) != 2 || added.Value.Instances[1].ID != added.Added ||
		added.Value.Revision != hash(contents(t, path)) {
		t.Fatal(added.Added)
	}
}

// Lo que Rust no sabe leer no es un fallo de la orden: cierra la sesión.
func TestUnreadableRequestsCloseTheSession(t *testing.T) {
	m, path := fixture(t)
	zero := `"baseRevision":"` + strings.Repeat("0", 64) + `"`
	for method, params := range map[string][]string{
		"studio.get":      {`{"method":"studio.get","x":1}`},
		"studio.add":      {`{"method":"studio.add","kind":"unknown",` + zero + `}`, `{"method":"studio.add","kind":"delta","at":null,` + zero + `}`, `{"method":"studio.add","kind":"delta","at":{"x":1e39,"y":0},` + zero + `}`},
		"studio.track":    {`{"method":"studio.track"}`, `{"method":"studio.track","show":1}`},
		"studio.undo":     {`{"method":"studio.undo"}`},
		"studio.instance": {`{"method":"studio.instance","id":"a","patch":{"field":"x","value":1},` + zero + `}`, `{"method":"studio.instance","id":"a","patch":{"field":"geometry","value":1},` + zero + `}`, `{"method":"studio.instance","id":"a","patch":{"field":"executable","value":1},` + zero + `}`},
		"studio.geometry": {
			`{"method":"studio.geometry","id":"a","change":{"kind":"move","x":"bad","y":1},` + zero + `}`,
			`{"method":"studio.geometry","id":"a","change":{"kind":"move","x":1,"y":1,"command":"never"},` + zero + `}`,
			`{"method":"studio.geometry","id":"a","change":{"kind":"move","x":1},` + zero + `}`,
			`{"method":"studio.geometry","id":"a","change":{"kind":"unknown"},` + zero + `}`,
			`{"method":"studio.geometry","id":"a","change":{"kind":"autoSize","x":1},` + zero + `}`,
		},
		"studio.canvas": {`{"method":"studio.canvas","resolution":{"kind":"monitor","width":1},` + zero + `}`},
	} {
		for _, body := range params {
			_, err := m.Request(newHost(pro), 1, method, json.RawMessage(body))
			var failure *module.Error
			if err == nil || errors.As(err, &failure) {
				t.Error(body, err)
			}
		}
	}
	unchanged(t, path, fixtureBytes)
}

func TestPreviewReadsTheCheckedSettingsWithoutWriting(t *testing.T) {
	m, path := fixture(t)
	view := m.view(pro)
	kind, data, err := m.PreviewSettings(newHost(pro), "widget-1", view.Revision)
	if err != nil || kind != Standings || at(tree(t, string(data)), "private", "a") != 1.0 {
		t.Fatal(kind, err)
	}
	unchanged(t, path, fixtureBytes)
	if m.view(pro).Revision != view.Revision || len(m.undo) != 0 {
		t.Fatal("cambió")
	}
	preview := func(h *host, id, revision, kind string) {
		t.Helper()
		_, _, err := m.PreviewSettings(h, id, revision)
		failed(t, err, kind)
	}
	preview(newHost(pro), "missing", view.Revision, "denied")
	preview(newHost(nil), "widget-1", view.Revision, "denied")
	write(t, path, []byte("broken"))
	preview(newHost(pro), "widget-1", view.Revision, "studioConflict")
	preview(newHost(pro), "widget-1", hash("broken"), "protected")
	unchanged(t, path, "broken")
}
