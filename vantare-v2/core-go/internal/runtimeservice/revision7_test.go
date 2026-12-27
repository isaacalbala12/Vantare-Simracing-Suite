package runtimeservice

import (
	"fmt"
	"testing"
	"time"
)

// Una grabación que no se puede borrar (abierta en Análisis o de solo lectura)
// supera ella sola la cuota: borrar las demás no la cumple y las pierde todas.
func TestRevision7AHugeRecordingInUseDoesNotCostTheRest(t *testing.T) {
	s := newScratch(t)
	held := s.file("series-1-1.duckdb", 60, 1)
	defer hold(t, held, 1)() // como quien la lee
	for i := range 5 {
		s.file(fmt.Sprintf("series-%d-1.duckdb", i+2), 1, i+2)
	}
	r := pruned(t, s.dir, time.Now(), maxRecordings, 50)
	left := 0
	for i := range 5 {
		if exists(s.path(fmt.Sprintf("series-%d-1.duckdb", i+2))) {
			left++
		}
	}
	if left == 0 {
		t.Fatalf("la cuota sigue sin cumplirse (%v) y se han borrado las otras 5 grabaciones", r.quotaUnmet)
	}
}
