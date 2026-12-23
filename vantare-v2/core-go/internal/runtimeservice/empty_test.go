package runtimeservice

import (
	"fmt"
	"testing"
	"time"

	"vantare/core/internal/flows"
)

func TestEmptyRecordingsNeitherCountNorPileUp(t *testing.T) {
	s := newScratch(t)
	s.file("series-1-1.duckdb", 10, 1) // sin nota: de antes, no se presume vacía
	for i := range 3 {
		path := s.file(fmt.Sprintf("series-%d-1.duckdb", i+2), 10, i+2)
		mark(path, flows.RecordingEmpty)
		s.file(fmt.Sprintf("series-%d-1.duckdb.wal", i+2), 5, i+2)
	}
	driven := s.file("series-9-1.duckdb", 10, 9)
	mark(driven, flows.RecordingHasData)
	open := s.file("series-10-1.duckdb", 10, 10)
	mark(open, flows.RecordingEmpty)
	defer hold(t, open, 0)()
	r := pruned(t, s.dir, time.Now(), 200, maxBytes)
	if r.counts.Recordings != 3 || len(r.Items) != 3 || exists(s.path("series-2-1.duckdb")) || exists(s.path("series-2-1.duckdb.info")) ||
		!exists(s.path("series-1-1.duckdb")) || !exists(driven) || !exists(open) {
		t.Fatalf("%+v", r)
	}
}
