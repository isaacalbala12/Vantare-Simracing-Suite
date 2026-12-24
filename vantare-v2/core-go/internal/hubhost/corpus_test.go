package hubhost

import (
	"encoding/json"
	"os"
	"testing"

	"vantare/core/internal/hubhost/corpustest"
	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/hubhost/transport"
)

func TestTransportCorpus(t *testing.T) {
	for _, m := range corpustest.Messages(t, "transport") {
		switch {
		case m.Where == "request":
			corpustest.Roundtrip(t, m.Name, m.Body, &struct{}{})
		case m.Where == "response" && m.Name == "core.get":
			corpustest.Roundtrip(t, m.Name, m.Body, &module.Value[module.CoreStatus]{})
		case m.Where == "event" && m.Name == "core":
			corpustest.Roundtrip(t, m.Name, m.Body, &module.Value[module.CoreStatus]{})
		case m.Where == "event" && m.Name == "simStatus":
			corpustest.Roundtrip(t, m.Name, m.Body, &transport.SimStatus{})
		case m.Where == "failure" && m.Name == "incompatible":
			corpustest.Roundtrip(t, m.Name, m.Body, &struct {
				Expected uint32 `json:"expected"`
				Found    uint32 `json:"found"`
			}{})
		case m.Where == "failure":
			corpustest.Roundtrip(t, m.Name, m.Body, &struct{}{})
		default:
			t.Errorf("sin tipo Go: %s %s", m.Where, m.Name)
		}
	}
}

// Los mensajes que no son petición, respuesta, evento ni fallo.
func TestTransportEnvelopes(t *testing.T) {
	data, err := os.ReadFile("../../../hub-web/src/contract/generated/corpus/transport.json")
	if err != nil {
		t.Fatal(err)
	}
	var file struct{ Host, UI []json.RawMessage }
	if err := json.Unmarshal(data, &file); err != nil {
		t.Fatal(err)
	}
	seen := map[string]int{}
	for _, message := range append(file.Host, file.UI...) {
		var head struct {
			Kind  string
			Theme json.RawMessage
		}
		if err := json.Unmarshal(message, &head); err != nil {
			t.Fatal(err)
		}
		var body any
		switch {
		case head.Kind == "hello" && head.Theme != nil:
			body = &Hello{}
		case head.Kind == "hello":
			body = &struct {
				Version uint32 `json:"version"`
			}{}
		case head.Kind == "closeRequested":
			body = &struct {
				Reason module.CloseReason `json:"reason"`
			}{}
		case head.Kind == "closeAnswer":
			body = &struct {
				Allow bool `json:"allow"`
			}{}
		case head.Kind == "ready":
			body = &struct{}{}
		default:
			continue
		}
		seen[head.Kind]++
		if err := module.Decode(message, body, "kind"); err != nil {
			t.Errorf("%s: %v", message, err)
			continue
		}
		again, err := module.Tagged("kind", head.Kind, body)
		if err != nil {
			t.Fatal(err)
		}
		corpustest.Equal(t, head.Kind, message, again)
	}
	if len(seen) != 4 {
		t.Errorf("faltan clases: %v", seen)
	}
}
