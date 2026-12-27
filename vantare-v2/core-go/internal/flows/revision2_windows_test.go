package flows

import (
	"testing"
	"time"
)

// Storage se queda colgado, vivo y sin contestar (disco atascado).
func TestRevision2AHungStorageIsReplaced(t *testing.T) {
	p, w := startFake(t, "hang", "series-1-1.duckdb", 32)
	child := w.current()
	const wait = 25 * time.Second // más que el margen de 10 s que se le da al cerrar
	for end := time.Now().Add(wait); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
		p.emit(1)
		if w.current() != child || w.Down() || w.Failed() {
			return
		}
	}
	status, _ := p.series.Status()
	t.Errorf("%v colgado: sigue el mismo proceso, guardados %d bloques, perdidos %d de %d", wait, w.Watermark(), status.Dropped, status.Attempted)
}
