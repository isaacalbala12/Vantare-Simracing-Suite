package analysis

import (
	"testing"

	"vantare/core/internal/hubhost/corpustest"
)

func TestCorpus(t *testing.T) {
	for _, m := range corpustest.Messages(t, "analysis") {
		var target any
		switch {
		case m.Where == "failure":
			continue
		case m.Where == "request" && (m.Name == "analysis.inspect" || m.Name == "analysis.open"):
			target = &struct {
				ID string `json:"id"`
			}{}
		case m.Where == "request" && m.Name == "analysis.close":
			target = &struct {
				Session string `json:"session"`
			}{}
		case m.Where == "request" && m.Name == "analysis.compare":
			target = &struct {
				Session string `json:"session"`
				A       uint32 `json:"a"`
				B       uint32 `json:"b"`
			}{}
		case m.Where == "request":
			target = &struct{}{}
		case m.Name == "analysis.status":
			target = &statusReply{}
		case m.Name == "analysis.catalog":
			target = &catalogReply{}
		case m.Name == "analysis.inspect":
			target = &inspectReply{}
		case m.Name == "analysis.open":
			target = &openReply{}
		case m.Name == "analysis.compare":
			target = &Compare{}
		case m.Name == "analysis.close":
			target = &closeReply{}
		case m.Name == "analysis.cancel":
			target = &cancelReply{}
		default:
			t.Errorf("sin tipo Go: %s %s", m.Where, m.Name)
			continue
		}
		corpustest.Roundtrip(t, m.Where+" "+m.Name, m.Body, target)
	}
}
