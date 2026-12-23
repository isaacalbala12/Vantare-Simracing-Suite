package roadmap

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"vantare/core/internal/hubhost/corelink"
	"vantare/core/internal/hubhost/corpustest"
	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/ipc"
	"vantare/core/internal/jsonx"
	"vantare/core/internal/services"
	"vantare/core/internal/services/config"
)

func sample(t *testing.T) ipc.RoadmapPublication {
	t.Helper()
	data, err := os.ReadFile("../../../../hub-web/fixtures/roadmap-publication.json")
	if err != nil {
		t.Fatal(err)
	}
	var p ipc.RoadmapPublication
	if err := module.Decode(data, &p); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestCorpus(t *testing.T) {
	p := sample(t)
	view, ok := Project(&p, false)
	if !ok {
		t.Fatal("rechazada")
	}
	got, err := jsonx.Marshal(reply{view})
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range corpustest.Messages(t, "roadmap") {
		switch m.Where {
		case "request":
			corpustest.Roundtrip(t, m.Name, m.Body, &struct{}{})
		case "response":
			var body reply
			corpustest.Roundtrip(t, m.Name, m.Body, &body)
			// La proyección de la publicación de ejemplo es la que Rust deja en el corpus.
			if body.Value.Publication != nil {
				corpustest.Equal(t, "proyección", m.Body, got)
			}
		default:
			t.Errorf("sin tipo Go: %s %s", m.Where, m.Name)
		}
	}
}

func TestProjectLimits(t *testing.T) {
	for name, c := range map[string]struct {
		change func(*ipc.RoadmapPublication)
		ok     bool
	}{
		"vacía":          {func(p *ipc.RoadmapPublication) { p.Document.Items = []ipc.RoadmapItem{} }, true},
		"sección ajena":  {func(p *ipc.RoadmapPublication) { p.Document.Items[0].Section = "private" }, false},
		"demasiado":      {func(p *ipc.RoadmapPublication) { p.Document.Items[0].Body.Es = strings.Repeat("x", MaxDocumentBytes) }, false},
		"esquema ajeno":  {func(p *ipc.RoadmapPublication) { p.Document.SchemaVersion = 3 }, false},
		"carril antiguo": {func(p *ipc.RoadmapPublication) { p.Document.Items[0].Section = "later" }, true},
	} {
		p := sample(t)
		c.change(&p)
		if _, ok := Project(&p, false); ok != c.ok {
			t.Errorf("%s: %v", name, ok)
		}
	}
}

func TestBudget(t *testing.T) {
	var b Budget
	now := time.Now()
	for i, c := range []struct {
		at time.Duration
		ok bool
	}{{0, true}, {time.Millisecond, false}, {(RefreshMs - 1) * time.Millisecond, false}, {RefreshMs * time.Millisecond, true}, {RefreshMs * time.Millisecond, false}} {
		if b.Reserve(now.Add(c.at)) != c.ok {
			t.Errorf("caso %d", i)
		}
	}
}

// La caché es la que dejaba el servicio: mismo contexto, carpeta y formato.
func TestTheCacheStaysWhereTheServiceLeftIt(t *testing.T) {
	t.Setenv("VANTARE_NATIVE_DATA_ROOT", t.TempDir())
	p := sample(t)
	body, err := jsonx.Marshal([]ipc.RoadmapPublication{p})
	if err != nil {
		t.Fatal(err)
	}
	online := true
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if !online {
			w.WriteHeader(503)
			return
		}
		w.Write(body)
	}))
	defer server.Close()
	base, err := services.ParseURL(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	module := func() *Module {
		h := services.NewHTTP()
		h.EnableLoopbackForTest()
		return &Module{build: config.BuildConfig{Supabase: base, AnonKey: "anon", Channel: "nightly"}, http: h}
	}
	read := func(m *Module, refresh bool) published {
		t.Helper()
		value, err := m.fetch(refresh)(nil)
		got, ok := value.(published)
		if err != nil || !ok {
			t.Fatal(value, err)
		}
		return got
	}
	first := module()
	if got := read(first, false); got.publication != nil || !got.stale {
		t.Fatal("sin caché", got)
	}
	if got := read(first, true); got.publication == nil || got.publication.ID != p.ID || got.stale {
		t.Fatal("refresco", got)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	// Otro Hub la recupera y un fallo de red la conserva.
	online = false
	second := module()
	defer second.Close()
	for _, refresh := range []bool{false, true} {
		if got := read(second, refresh); got.publication == nil || got.publication.ID != p.ID || !got.stale {
			t.Fatal("caché", refresh, got)
		}
	}
	store, err := corelink.OpenStore("roadmap-v1|" + base.String() + "|nightly")
	if err == nil {
		store.Close()
		t.Fatal("dos escritores a la vez")
	}
}
