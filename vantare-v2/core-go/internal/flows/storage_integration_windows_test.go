package flows

import (
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
)

func TestStorageExecutablePreservesAllSamplesAfterKill(t *testing.T) {
	executable := os.Getenv("VANTARE_STORAGE_TEST_EXE")
	if executable == "" {
		t.Skip("configurar VANTARE_STORAGE_TEST_EXE")
	}
	for _, name := range []string{"normal", "corte"} {
		t.Run(name, func(t *testing.T) {
			const total, halfway = 48, 24
			live := &producer{feed: newFeed(t, 1, total)}
			want := &producer{feed: newFeed(t, 1, total)}
			want.emit(total)
			w, err := StartSeriesWorker(executable, filepath.Join(t.TempDir(), "series.duckdb"),
				live.queue, live.series.Losses())
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(w.Abort)
			live.emit(halfway)
			waitFor(t, func() bool { return w.Watermark() == halfway || w.Failed() })
			if w.Failed() {
				t.Fatal(w.resultErr)
			}
			if name == "corte" {
				child, err := os.FindProcess(w.current().cmd.Process.Pid)
				if err != nil {
					t.Fatal(err)
				}
				defer child.Release()
				if err := child.Kill(); err != nil {
					t.Fatal(err)
				}
			}
			live.emit(total - halfway)
			closed := w.Close(total, ProductCloseLimits, func(SeriesStorageState) {})
			if state := closed.Closed.State; closed.Closed.Kind != CloseClean ||
				state != (SeriesStorageState{Watermark: total, Finished: true, Attempted: total}) {
				t.Fatal(closed)
			}
			if (w.Relaunches() == 1) != (name == "corte") {
				t.Fatal("relanzamientos:", w.Relaunches())
			}
			reader, err := spawnStorage(executable, w.Database(), "--read-only")
			if err != nil {
				t.Fatal(err)
			}
			defer reader.closePipes()
			defer reader.abort()
			pipe := reader.pipe(new(atomic.Uint64))
			if state, err := pipe.state("ready"); err != nil || state != closed.Closed.State {
				t.Fatal(state, err)
			}
			for after := 0; after <= total; after += 16 {
				expected := make([]any, 0, 16)
				for range min(16, total-after) {
					chunk := want.chunk()
					value, ok := parseJSON([]byte(wire(t, chunk)))
					if !ok {
						t.Fatal("chunk de referencia inválido")
					}
					expected = append(expected, value)
				}
				if err := pipe.send([]any{"page", after, 16}); err != nil {
					t.Fatal(err)
				}
				page, err := pipe.response()
				if err != nil || !sameJSON(page, []any{"page", expected}) {
					t.Fatalf("página tras %d: contenido distinto o error %v", after, err)
				}
			}
			if err := pipe.send([]any{"stop"}); err != nil {
				t.Fatal(err)
			}
			if _, err := pipe.response(); !errors.Is(err, ErrBrokenPipe) {
				t.Fatal("respuesta inesperada tras stop:", err)
			}
			<-reader.exited
			if reader.exitErr != nil {
				t.Fatal(reader.exitErr)
			}
		})
	}
}
