package runtimeservice

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"vantare/core/internal/flows"
)

func TestEmptyRecordingsNeitherCountNorPileUp(t *testing.T) {
	s := newScratch(t)
	s.file("series-1-1.duckdb", 10, 1) // sin nota: de antes, no se presume vacía
	for i := range 3 {
		path := s.file(fmt.Sprintf("series-%d-1.duckdb", i+2), 10, i+2)
		s.file(fmt.Sprintf("series-%d-1.duckdb.wal", i+2), 5, i+2)
		flows.NoteNewRecording(path)
	}
	driven := s.file("series-9-1.duckdb", 10, 9)
	flows.NoteNewRecording(driven)
	s.file("series-9-1.duckdb.wal", 7, 9) // escrita después de la nota
	open := s.file("series-10-1.duckdb", 10, 10)
	flows.NoteNewRecording(open)
	defer hold(t, open, 0)()
	r := pruned(t, s.dir, time.Now(), 200, maxBytes)
	if r.counts.Recordings != 3 || len(r.Items) != 3 || exists(s.path("series-2-1.duckdb")) || exists(s.path("series-2-1.duckdb.info")) ||
		!exists(s.path("series-1-1.duckdb")) || !exists(driven) || !exists(open) {
		t.Fatalf("%+v", r)
	}
}

// Por el camino del producto y con vantare-storage real.
func TestOnlyARecordingWithSamplesSurvivesFinish(t *testing.T) {
	executable := os.Getenv("VANTARE_STORAGE_TEST_EXE")
	if executable == "" {
		t.Skip("configurar VANTARE_STORAGE_TEST_EXE")
	}
	helper := func() (string, error) { return executable, nil }
	for _, photos := range []uint64{0, 200} {
		dir := t.TempDir()
		r := StartSeriesRecording(dir, 5, helper)
		if photos > 0 {
			r.acquire(1, photos)
		}
		r.Finish()
		left, err := filepath.Glob(filepath.Join(dir, "series-*"))
		if err != nil || (len(left) > 0) != (photos > 0) {
			t.Fatalf("%d fotos: quedan %v %v", photos, left, err)
		}
	}
}
