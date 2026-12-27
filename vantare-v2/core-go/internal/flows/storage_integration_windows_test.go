package flows

import (
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func TestStorageExecutablePreservesAllSamplesAfterKill(t *testing.T) {
	executable := os.Getenv("VANTARE_STORAGE_TEST_EXE")
	if executable == "" {
		t.Skip("configurar VANTARE_STORAGE_TEST_EXE")
	}
	for _, name := range []string{"normal", "corte"} {
		t.Run(name, func(t *testing.T) {
			const total, halfway, batchSize, pageSize = 8, 4, 16, 4
			emit := func(f *feed, from, to int) {
				for batch := from; batch < to; batch++ {
					for sample := range batchSize {
						f.photo(batch*batchSize+sample, 0)
					}
					f.series.Flush()
				}
			}
			live, want := newFeed(t, 1, total), newFeed(t, 1, total)
			emit(want, 0, total)
			w, err := StartSeriesWorker(executable, filepath.Join(t.TempDir(), "series.duckdb"),
				live.queue, live.series.Losses())
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(w.Abort)
			emit(live, 0, halfway)
			waitForStorage(t, w, halfway)
			var relaunches uint64
			if name == "corte" {
				relaunches = 1
				process := w.current()
				child, err := os.FindProcess(process.cmd.Process.Pid)
				if err != nil {
					t.Fatal(err)
				}
				defer child.Release()
				if err := child.Kill(); err != nil {
					t.Fatal(err)
				}
				<-process.exited
			}
			emit(live, halfway, total)
			waitForStorage(t, w, total)
			closed := w.Close(total, ProductCloseLimits, func(SeriesStorageState) {})
			if state := closed.Closed.State; closed.Closed.Kind != CloseClean ||
				state != (SeriesStorageState{Watermark: total, Finished: true, Attempted: total}) {
				t.Fatal(closed)
			}
			if w.Relaunches() != relaunches {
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
			for after := 0; after <= total; after += pageSize {
				expected := make([]any, 0, pageSize)
				for slot := range min(pageSize, total-after) {
					chunk := want.chunk()
					if chunk.Index != uint64(after+slot+1) || len(chunk.Block.Samples) != batchSize {
						t.Fatalf("bloque de referencia incompleto: índice %d, muestras %d", chunk.Index, len(chunk.Block.Samples))
					}
					for i, sample := range chunk.Block.Samples {
						if expected := uint64((after+slot)*batchSize + i + 1); sample.Sequence != expected {
							t.Fatalf("muestra %d, se esperaba %d", sample.Sequence, expected)
						}
					}
					value, ok := parseJSON([]byte(wire(t, chunk)))
					if !ok {
						t.Fatal("chunk de referencia inválido")
					}
					expected = append(expected, value)
				}
				if err := pipe.send([]any{"page", after, pageSize}); err != nil {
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

func waitForStorage(t *testing.T, w *SeriesWorker, watermark uint64) {
	t.Helper()
	deadline := time.Now().Add(time.Minute)
	for w.Watermark() < watermark {
		if w.Failed() {
			t.Fatal(w.resultErr)
		}
		if time.Now().After(deadline) {
			t.Fatalf("storage confirmó %d de %d bloques", w.Watermark(), watermark)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
