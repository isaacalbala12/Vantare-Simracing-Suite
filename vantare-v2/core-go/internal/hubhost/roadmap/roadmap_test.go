package roadmap

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"vantare/core/internal/hubhost/corpustest"
	"vantare/core/internal/hubhost/strict"
)

func sample(t *testing.T) Publication {
	t.Helper()
	data, err := os.ReadFile("../../../../hub-web/fixtures/roadmap-publication.json")
	if err != nil {
		t.Fatal(err)
	}
	var p Publication
	if err := strict.Unmarshal(data, &p); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestCorpus(t *testing.T) {
	for _, m := range corpustest.Messages(t, "roadmap") {
		if m.Where != "response" {
			continue
		}
		var body struct {
			Value View `json:"value"`
		}
		corpustest.Roundtrip(t, m.Name, m.Body, &body)
		if body.Value.Publication == nil {
			continue
		}
		p := sample(t)
		view, ok := Project(&p, false)
		if !ok {
			t.Fatal("rechazada")
		}
		got, err := json.Marshal(struct {
			Value View `json:"value"`
		}{view})
		if err != nil {
			t.Fatal(err)
		}
		corpustest.Equal(t, "proyección", m.Body, got)
	}
}

func TestProjectLimits(t *testing.T) {
	for name, c := range map[string]struct {
		change func(*Publication)
		ok     bool
	}{
		"vacía":          {func(p *Publication) { p.Document.Items = []Item{} }, true},
		"sección ajena":  {func(p *Publication) { p.Document.Items[0].Section = "private" }, false},
		"demasiado":      {func(p *Publication) { p.Document.Items[0].Body.ES = strings.Repeat("x", MaxDocumentBytes) }, false},
		"esquema ajeno":  {func(p *Publication) { p.Document.SchemaVersion = 3 }, false},
		"carril antiguo": {func(p *Publication) { p.Document.Items[0].Section = "later" }, true},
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
