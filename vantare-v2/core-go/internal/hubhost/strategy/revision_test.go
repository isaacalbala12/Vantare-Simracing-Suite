package strategy

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"vantare/core/internal/hubhost/module"
)

func TestAMalformedRevisionIsRejectedNotAConflict(t *testing.T) {
	s := &state{opened: true, revision: strings.Repeat("a", 64)}
	for _, bad := range []string{"", strings.Repeat("a", 63), strings.Repeat("a", 65), strings.Repeat("A", 64), strings.Repeat("g", 64)} {
		if err := s.requireRevision(bad); !errors.Is(err, module.ErrRejected) {
			t.Error(bad, err)
		}
	}
	if err := s.requireRevision(s.revision); err != nil {
		t.Fatal(err)
	}
}

func TestCanonicalResolvesALongPath(t *testing.T) {
	folder := filepath.Join(t.TempDir(), strings.Repeat("d", 120), strings.Repeat("e", 120))
	if err := os.MkdirAll(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(folder, "plan.json")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if real, err := canonical(file); err != nil || !strings.EqualFold(filepath.Base(real), "plan.json") {
		t.Fatal(real, err)
	}
}
