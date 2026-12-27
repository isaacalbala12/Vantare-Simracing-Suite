package launcherresident

import (
	"encoding/json"
	"os"
	"testing"

	"vantare/core/internal/hubhost/corpustest"
	"vantare/core/internal/hubhost/launcher"
	"vantare/core/internal/hubhost/module"
)

func TestCorpus(t *testing.T) {
	type targetOf[T any] struct {
		Target T `json:"target"`
	}
	requests := map[string]func() any{
		"launcher.resident.get":          func() any { return &struct{}{} },
		"launcher.resident.answer":       func() any { return &targetOf[AnswerTarget]{} },
		"launcher.resident.cancel":       func() any { return &targetOf[CancelTarget]{} },
		"launcher.resident.rehearse":     func() any { return &targetOf[ProfileTarget]{} },
		"launcher.resident.retry":        func() any { return &targetOf[RetryTarget]{} },
		"launcher.profile.removeChecked": func() any { return &targetOf[ProfileTarget]{} },
		"launcher.resident.reviewOpen":   func() any { return &targetOf[ReviewTarget]{} },
	}
	view := func() any { return &module.Value[View]{} }
	queued := func() any { return &module.Value[launcher.Queued]{} }
	kinds := map[string]func() any{
		"reviewContentRequest": func() any { return &ticketReply{} }, "reviewDecision": func() any { return &reviewDecision{} },
		"reviewContent": func() any { return &reviewContent{} }, "reviewFailure": func() any { return &reason[reviewFailure]{} },
	}
	responses := map[string]func() any{
		"launcher.resident.get": view, "launcher.resident.answer": queued, "launcher.resident.cancel": queued,
		"launcher.resident.rehearse": queued, "launcher.resident.retry": queued, "launcher.profile.removeChecked": queued,
		"launcher.resident.reviewOpen": func() any { return &module.Value[ticketReply]{} },
	}
	seen := 0
	for _, m := range corpustest.Messages(t, "launcher_resident") {
		var kind func() any
		switch m.Where {
		case "request":
			kind = requests[m.Name]
		case "response":
			kind = responses[m.Name]
		case "event":
			kind = view
		case "failure":
			kind = func() any { return &reason[string]{} }
		}
		if kind == nil {
			t.Errorf("sin tipo: %s %s", m.Where, m.Name)
			continue
		}
		seen++
		corpustest.Roundtrip(t, m.Where+" "+m.Name, m.Body, kind())
	}
	// corpustest no recorre los mensajes del proceso principal.
	data, err := os.ReadFile("../../../../hub-web/src/contract/generated/corpus/launcher_resident.json")
	if err != nil {
		t.Fatal(err)
	}
	var file struct{ Host, UI []map[string]json.RawMessage }
	if err := json.Unmarshal(data, &file); err != nil {
		t.Fatal(err)
	}
	for _, m := range append(file.Host, file.UI...) {
		var name string
		if err := json.Unmarshal(m["kind"], &name); err != nil {
			t.Fatal(err)
		}
		if kind := kinds[name]; kind != nil {
			seen++
			delete(m, "kind")
			body, err := json.Marshal(m)
			if err != nil {
				t.Fatal(err)
			}
			corpustest.Roundtrip(t, name, body, kind())
			delete(kinds, name)
		}
	}
	if seen == 0 || len(kinds) != 0 {
		t.Fatalf("sin muestra de %v", kinds)
	}
}
