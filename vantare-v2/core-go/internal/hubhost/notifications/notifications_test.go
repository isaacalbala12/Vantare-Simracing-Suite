package notifications

import (
	"testing"

	"vantare/core/internal/hubhost/corpustest"
	"vantare/core/internal/hubhost/module"
)

func TestCorpus(t *testing.T) {
	for _, m := range corpustest.Messages(t, "notifications") {
		switch m.Where {
		case "request":
			corpustest.Roundtrip(t, m.Name, m.Body, &struct{}{})
			if _, err := (Module{}).Request(nil, 1, m.Name, []byte(`{"method":"`+m.Name+`"}`)); err != module.ErrUnsupported {
				t.Error(err)
			}
		case "response":
			corpustest.Roundtrip(t, m.Name, m.Body, &Accepted{})
		default:
			t.Errorf("sin tipo Go: %s %s", m.Where, m.Name)
		}
	}
}
