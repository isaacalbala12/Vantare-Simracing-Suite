package window

import (
	"testing"

	"vantare/core/internal/hubhost/corpustest"
	"vantare/core/internal/hubhost/module"
)

func TestCorpus(t *testing.T) {
	for _, m := range corpustest.Messages(t, "window") {
		switch {
		case m.Where == "request":
			corpustest.Roundtrip(t, m.Name, m.Body, &struct{}{})
			_, err := Module{}.Request(nil, 1, m.Name, []byte(`{"method":"`+m.Name+`"}`))
			if err != module.ErrUnsupported {
				t.Errorf("%s: %v", m.Name, err)
			}
		case m.Where == "response":
			corpustest.Roundtrip(t, m.Name, m.Body, &Accepted{})
		case m.Name == "windowState":
			corpustest.Roundtrip(t, m.Name, m.Body, &State{})
		default:
			t.Errorf("sin tipo Go: %s %s", m.Where, m.Name)
		}
	}
}
