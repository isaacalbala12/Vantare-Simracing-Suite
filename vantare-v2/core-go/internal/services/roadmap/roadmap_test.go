package roadmap

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"

	"vantare/core/internal/hubhost/strict"
	"vantare/core/internal/ipc"
	"vantare/core/internal/services"
	. "vantare/core/internal/services/servicestest"
)

const id = "550e8400-e29b-41d4-a716-446655440000"

func TestSharedDocumentCorpus(t *testing.T) {
	data, err := os.ReadFile("../../../../fixtures/roadmap/cases.json")
	if err != nil {
		t.Skip("sin corpus", err)
	}
	var corpus struct {
		Base  json.RawMessage
		Cases []struct {
			Name         string
			ItemsCount   *int `json:"items_count"`
			DuplicateIDs bool `json:"duplicate_ids"`
			Path         []any
			Value        json.RawMessage
			Expected     bool
		}
	}
	if err := json.Unmarshal(data, &corpus); err != nil {
		t.Fatal(err)
	}
	for _, c := range corpus.Cases {
		var doc map[string]any
		json.Unmarshal(corpus.Base, &doc)
		if c.ItemsCount != nil {
			items := []any{}
			for i := 1; i <= *c.ItemsCount; i++ {
				var item map[string]any
				one, _ := json.Marshal(doc["items"].([]any)[0])
				json.Unmarshal(one, &item)
				if !c.DuplicateIDs {
					item["id"] = fmt.Sprintf("550e8400-e29b-41d4-a716-%012x", i)
				}
				items = append(items, item)
			}
			doc["items"] = items
		}
		var target any = doc
		for i, key := range c.Path {
			last := i == len(c.Path)-1
			if n, ok := key.(float64); ok {
				if list := target.([]any); last {
					list[int(n)] = c.Value
				} else {
					target = list[int(n)]
				}
			} else if object := target.(map[string]any); last {
				object[key.(string)] = c.Value
			} else {
				target = object[key.(string)]
			}
		}
		wire, _ := json.Marshal(map[string]any{"id": id, "published_at": "2026-10-13T00:00:00Z", "document": doc})
		var publication ipc.RoadmapPublication
		accepted := strict.Unmarshal(wire, &publication) == nil && validate(&publication) == nil
		if accepted != c.Expected {
			t.Error(c.Name, accepted)
		}
	}
}

func publication(version int, items string) string {
	return fmt.Sprintf(`{"id":%q,"published_at":"2026-09-30T10:00:00Z","document":{"schemaVersion":%d,"items":[%s]}}`, id, version, items)
}

func TestLongFractionIsCapped(t *testing.T) {
	p := ipc.RoadmapPublication{ID: id, PublishedAt: "2026-09-30T10:00:00." + strings.Repeat("0", 25_000) + "Z",
		Document: ipc.RoadmapDocument{SchemaVersion: 1}}
	if validate(&p) == nil {
		t.Fatal("marco desbordable")
	}
}

func TestLastValidPublicationSurvives(t *testing.T) {
	s := Start(t, Reply{200, "[" + publication(1, "") + "]"}, Reply{503, "{}"},
		Reply{200, "[" + publication(3, "") + "]"}, Reply{200, "[]"}, Reply{200, "null"})
	store := NewStore()
	r, err := Restore(store, 1)
	if err != nil || r.Publication() != nil {
		t.Fatal(err)
	}
	h := HTTP(t)
	refresh := func(now uint64) error { return r.Refresh(h, s.Base, "public-fixture", now, store) }
	if err := refresh(100); err != nil || len(r.Publication().Document.Items) != 0 {
		t.Fatal(err)
	}
	for _, want := range []error{services.ErrOffline, services.ErrVersion, services.ErrNotFound, services.ErrProtocol} {
		IsErr(t, refresh(101), want)
		if *r.FetchedAt() != 100 {
			t.Fatal("conservada")
		}
	}
	restarted, err := Restore(store, 1)
	if err != nil || *restarted.FetchedAt() != 100 || s.Requests()[0].URI != "/rest/v1/rpc/visual_roadmap_current_v2" {
		t.Fatal(err)
	}
	store.Docs["roadmap"] = []byte(`{"version":1,"fetched_at":1,"publication":{"id":"no-es-un-uuid","published_at":"2026-09-30T10:00:00Z","document":{"schemaVersion":1,"items":[]}}}`)
	restarted, err = Restore(store, 1)
	if err != nil || restarted.Publication() != nil || store.Docs["roadmap"] != nil || len(store.Aside) != 1 {
		t.Fatal("cuarentena", err)
	}
}
