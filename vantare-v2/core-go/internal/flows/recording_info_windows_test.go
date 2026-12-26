package flows

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func eventuallyTrue(t *testing.T, what string, condition func() bool) {
	t.Helper()
	for deadline := time.Now().Add(time.Minute); !condition(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("no llegó:", what)
		}
	}
}

// Con vantare-storage real, se corta en cada punto (Abort mata a storage) y se
// mira si la base se puede demostrar vacía. Solo lo es la que no recibió nada.
func TestOnlyAnUntouchedRecordingIsProvablyEmpty(t *testing.T) {
	executable := os.Getenv("VANTARE_STORAGE_TEST_EXE")
	if executable == "" {
		t.Skip("configurar VANTARE_STORAGE_TEST_EXE")
	}
	photos := func(f *feed) {
		for i := range 16 {
			f.photo(i, 0)
		}
		f.series.Flush()
	}
	start := func(t *testing.T, database string) (*feed, *SeriesWorker) {
		live := newFeed(t, 1, 8)
		w, err := StartSeriesWorker(executable, database, live.queue, live.series.Losses())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(w.Abort)
		return live, w
	}
	database := func(t *testing.T) string { return filepath.Join(t.TempDir(), "series-1-1.duckdb") }
	noted := func(db string) func() bool { return func() bool { return NotedEmpty(db) } }

	t.Run("sin nada escrito", func(t *testing.T) {
		db := database(t)
		_, w := start(t, db)
		eventuallyTrue(t, "nota", noted(db))
		if !NeverSampled(db) {
			t.Error("recién creada, con storage abierto")
		}
		w.Abort()
		if !NeverSampled(db) {
			t.Error("storage muerto sin escribir: tiene que poder borrarse")
		}
		// Muerte antes de la nota: sin ella no se presume nada.
		os.Remove(db + RecordingInfoSuffix)
		if NeverSampled(db) {
			t.Error("sin nota")
		}
	})
	for _, broken := range []bool{false, true} {
		t.Run(map[bool]string{false: "con un bloque", true: "con un bloque y la nota sin cambiar"}[broken], func(t *testing.T) {
			db := database(t)
			live, w := start(t, db)
			eventuallyTrue(t, "nota", noted(db))
			if broken {
				if err := os.Chmod(db+RecordingInfoSuffix, 0o444); err != nil {
					t.Fatal(err)
				}
				defer os.Chmod(db+RecordingInfoSuffix, 0o666)
			}
			photos(live)
			waitForStorage(t, w, 1)
			if NeverSampled(db) {
				t.Error("con storage abierto y un bloque confirmado")
			}
			w.Abort()
			note, err := os.ReadFile(db + RecordingInfoSuffix)
			if err != nil || strings.HasPrefix(string(note), "empty") != broken {
				t.Fatalf("nota %q %v", note, err)
			}
			if NeverSampled(db) {
				t.Error("un bloque confirmado y storage muerto: no se borra")
			}
		})
	}
	t.Run("nota imposible de escribir", func(t *testing.T) {
		db := database(t)
		if err := os.Mkdir(db+RecordingInfoSuffix, 0o777); err != nil {
			t.Fatal(err)
		}
		live, w := start(t, db)
		photos(live)
		waitForStorage(t, w, 1)
		w.Abort()
		if NeverSampled(db) || NotedEmpty(db) {
			t.Error("sin nota no hay prueba")
		}
	})
	t.Run("el núcleo muere y storage cierra solo", func(t *testing.T) {
		db := database(t)
		_, w := start(t, db)
		eventuallyTrue(t, "nota", noted(db))
		process := w.current()
		w.cancelOnce.Do(func() { close(w.cancel) }) // el pump no relanza
		<-w.done
		process.closePipes()
		<-process.exited
		t.Logf("vacía demostrable tras cerrar storage por su cuenta: %v", NeverSampled(db))
	})
}
