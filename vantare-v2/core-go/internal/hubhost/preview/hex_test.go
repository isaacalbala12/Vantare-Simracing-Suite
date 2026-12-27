package preview

import (
	"strings"
	"testing"
)

func TestARevisionIs64LowerHex(t *testing.T) {
	id := "widget-1"
	for _, c := range []struct {
		revision string
		ok       bool
	}{{strings.Repeat("a", 64), true}, {strings.Repeat("a", 63), false}, {strings.Repeat("a", 65), false},
		{strings.Repeat("A", 64), false}, {strings.Repeat("g", 64), false}} {
		target := Target{Kind: "instance", ID: &id, BaseRevision: &c.revision}
		if target.valid() != c.ok {
			t.Error(c.revision)
		}
	}
}
