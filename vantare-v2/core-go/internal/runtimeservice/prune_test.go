package runtimeservice

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

type scratch struct {
	t   *testing.T
	dir string
}

func newScratch(t *testing.T) scratch { return scratch{t, t.TempDir()} }

func (s scratch) path(name string) string { return filepath.Join(s.dir, name) }

// file crea name con size bytes y fecha age segundos desde 1970.
func (s scratch) file(name string, size int64, age int) string {
	s.t.Helper()
	path := s.path(name)
	if err := os.WriteFile(path, make([]byte, size), 0o666); err != nil {
		s.t.Fatal(err)
	}
	at := time.Unix(int64(age), 0)
	if err := os.Chtimes(path, at, at); err != nil {
		s.t.Fatal(err)
	}
	return path
}

func exists(path string) bool { _, err := os.Lstat(path); return err == nil }

func pruned(t *testing.T, dir string, now time.Time, n, bytes uint64) pruneReport {
	t.Helper()
	report, err := prune(dir, now, n, bytes)
	if err != nil {
		t.Fatal(err)
	}
	return report
}

var at2000 = time.Unix(2000, 0)

func TestPruneReservesTheNewRecordingAndRemovesOldestFirst(t *testing.T) {
	s := newScratch(t)
	for i := range maxRecordings + 1 {
		s.file(fmt.Sprintf("series-%03d-1.duckdb", i), 1, i)
	}
	r := pruned(t, s.dir, at2000, maxRecordings, maxBytes)
	if r.counts.Recordings != maxRecordings-1 || len(r.Items) != 2 || r.Items[0].Name != "series-000-1.duckdb" ||
		r.Items[1].Name != "series-001-1.duckdb" || r.Items[0].Reason != "cuota de nº" {
		t.Fatalf("%+v", r)
	}
}

func TestByteQuotaCountsWalAndOrdersEqualDatesByName(t *testing.T) {
	s := newScratch(t)
	s.file("series-2-1.duckdb", 10, 1)
	s.file("series-1-1.duckdb", 10, 1)
	s.file("series-1-1.duckdb.wal", 25, 2)
	r := pruned(t, s.dir, time.Now(), 200, 20)
	if exists(s.path("series-1-1.duckdb")) || exists(s.path("series-1-1.duckdb.wal")) || !exists(s.path("series-2-1.duckdb")) {
		t.Fatal("borrado equivocado")
	}
	if r.counts.Bytes != 10 || r.Items[0].SizeBytes != 35 || r.Items[0].Reason != "cuota de bytes" {
		t.Fatalf("%+v", r)
	}
}

func TestOnlyProductNamesAreCandidates(t *testing.T) {
	s := newScratch(t)
	names := []string{
		"notas.creating-1.txt", "series-usuario.duckdb.creating-x", "series-usuario.duckdb",
		"series-1.duckdb", "series-usuario.duckdb.wal", "series-1.duckdb.wal",
		"notas.txt", "recording-status.json", "other.duckdb", "series-x.duckdb.bak",
	}
	for _, name := range names {
		s.file(name, 10, 1)
	}
	os.Mkdir(s.path("carpeta.creating-1"), 0o777)
	os.WriteFile(s.path("carpeta.creating-1/notas.txt"), []byte("privado"), 0o666)
	s.file("series-12-34.duckdb.creating-56-0", 10, 1)
	r := pruned(t, s.dir, time.Now().Add(11*time.Minute), 0, 0)
	if len(r.Items) != 1 || r.Items[0].Name != "series-12-34.duckdb.creating-56-0" || r.Items[0].Reason != "huérfano" {
		t.Fatalf("%+v", r)
	}
	for _, name := range names {
		if !exists(s.path(name)) {
			t.Fatal("borrado", name)
		}
	}
}

func TestOldTemporariesAndWalsAreOrphansRecentOnesStay(t *testing.T) {
	s := newScratch(t)
	s.file("series-1-2.duckdb.creating-10-1", 12, 1)
	s.file("series-2-2.duckdb.creating-10-2", 13, 1900)
	nested := s.path("series-3-2.duckdb.creating-10-3")
	os.Mkdir(nested, 0o777)
	os.WriteFile(filepath.Join(nested, "recording.duckdb"), []byte("orphan"), 0o666)
	os.Chtimes(nested, time.Unix(1, 0), time.Unix(1, 0))
	s.file("series-1-1.duckdb.wal", 20, 1)
	s.file("series-2-1.duckdb.wal", 30, 1900)
	r := pruned(t, s.dir, at2000, 200, maxBytes)
	for _, gone := range []string{"series-1-2.duckdb.creating-10-1", "series-3-2.duckdb.creating-10-3", "series-1-1.duckdb.wal"} {
		if exists(s.path(gone)) {
			t.Fatal("sigue", gone)
		}
	}
	if !exists(s.path("series-2-2.duckdb.creating-10-2")) || !exists(s.path("series-2-1.duckdb.wal")) || r.counts.Bytes != 43 {
		t.Fatalf("%+v", r.counts)
	}
	// Lo reciente cuenta para la cuota pero nunca se borra por ella.
	r = pruned(t, s.dir, at2000, 200, 20)
	if !r.quotaUnmet || len(r.Items) != 0 {
		t.Fatalf("%+v", r)
	}
}

func TestPruneHistoryKeepsTheLastFifty(t *testing.T) {
	s := newScratch(t)
	for i := range 60 {
		s.file(fmt.Sprintf("series-%02d-1.duckdb.creating-10-1", i), 1, i)
	}
	r := pruned(t, s.dir, at2000, 200, maxBytes)
	if len(r.Items) != 50 || r.Items[0].Name != "series-10-1.duckdb.creating-10-1" ||
		r.Items[49].Name != "series-59-1.duckdb.creating-10-1" || r.counts.Bytes != 0 {
		t.Fatalf("%+v", r)
	}
}

func hold(t *testing.T, path string, share uint32) func() {
	t.Helper()
	name, _ := syscall.UTF16PtrFromString(path)
	h, err := syscall.CreateFile(name, syscall.GENERIC_READ, share, nil, syscall.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	return func() { syscall.CloseHandle(h) }
}

func TestFilesInUseAndDeleteErrorsDoNotAbortPruning(t *testing.T) {
	s := newScratch(t)
	held := s.file("series-1-1.duckdb", 10, 1)
	defer hold(t, held, 0)()
	readonly := s.file("series-2-1.duckdb", 10, 2)
	os.Chmod(readonly, 0o444)
	defer os.Chmod(readonly, 0o666)
	s.file("series-3-1.duckdb", 10, 3)
	// Con las dos que no se dejan, caben 2 y la nueva: con menos no se toca nada.
	r := pruned(t, s.dir, time.Now(), 2, maxBytes)
	if len(r.Items) != 2 || !r.quotaUnmet || !exists(s.path("series-3-1.duckdb")) {
		t.Fatalf("cuota imposible: %+v", r)
	}
	r = pruned(t, s.dir, time.Now(), 3, maxBytes)
	if len(r.Items) != 3 || r.Items[0].Result != "omitida en uso" || r.Items[1].Result != "error" ||
		r.Items[2].Result != "borrada" || r.quotaUnmet {
		t.Fatalf("%+v", r)
	}
}

func TestALockedWalKeepsDatabaseAndWal(t *testing.T) {
	s := newScratch(t)
	db := s.file("series-90-1.duckdb", 4, 1)
	w := s.file("series-90-1.duckdb.wal", 7, 2)
	defer hold(t, w, 0)()
	r := pruned(t, s.dir, time.Now(), 1, maxBytes)
	if !exists(db) || !exists(w) || r.counts.Bytes != 11 || r.Items[0].Result != "omitida en uso" {
		t.Fatalf("%+v", r)
	}
}

// La cuota de bytes no se alcanza y la de número sí: solo cae lo que la cumple.
func TestAnUnreachableByteQuotaStillKeepsTheCount(t *testing.T) {
	s := newScratch(t)
	held := s.file("series-1-1.duckdb", 60, 1)
	defer hold(t, held, 1)()
	for i := range 3 {
		s.file(fmt.Sprintf("series-%d-1.duckdb", i+2), 1, i+2)
	}
	r := pruned(t, s.dir, time.Now(), 4, 50)
	if exists(s.path("series-2-1.duckdb")) || !exists(s.path("series-3-1.duckdb")) || !exists(s.path("series-4-1.duckdb")) || !r.quotaUnmet {
		t.Fatalf("%+v", r)
	}
}

// symlink crea un enlace o salta la prueba si no hay privilegio (nunca en CI).
func symlink(t *testing.T, target, link string) {
	t.Helper()
	err := os.Symlink(target, link)
	if errors.Is(err, syscall.Errno(1314)) && os.Getenv("CI") == "" {
		t.Skip("crear enlaces requiere privilegios")
	}
	if err != nil {
		t.Fatal(err)
	}
}

// ADR 0111 T2b: solo la poda impide que un enlace la saque de la carpeta.
func TestPruningNeverDeletesOrFollowsWhatIsBehindALink(t *testing.T) {
	s, outside := newScratch(t), newScratch(t)
	mine := outside.file("mio.txt", 7, 1)
	folder := outside.path("carpeta")
	os.Mkdir(folder, 0o777)
	os.WriteFile(filepath.Join(folder, "dentro.txt"), []byte("mine"), 0o666)
	db := s.file("series-1-1.duckdb", 1, 1)
	symlink(t, mine, s.path("series-1-1.duckdb.wal"))
	symlink(t, mine, s.path("series-2-1.duckdb"))
	creating := s.path("series-3-1.duckdb.creating-10-3")
	os.Mkdir(creating, 0o777)
	symlink(t, folder, filepath.Join(creating, "enlace"))
	r := pruned(t, s.dir, time.Now().Add(601*time.Second), 1, maxBytes)
	if b, err := os.ReadFile(mine); err != nil || len(b) != 7 {
		t.Fatal("tocó el destino")
	}
	if !exists(filepath.Join(folder, "dentro.txt")) || !exists(db) || !exists(s.path("series-1-1.duckdb.wal")) ||
		!exists(filepath.Join(creating, "enlace")) {
		t.Fatal("borrado")
	}
	if len(r.Items) != 1 || r.Items[0].Name != "series-1-1.duckdb" || r.Items[0].Result != "error" {
		t.Fatalf("%+v", r.Items)
	}
}

func TestDeletingThroughExclusiveRemovesTheLinkAndNeverItsTarget(t *testing.T) {
	s, outside := newScratch(t), newScratch(t)
	mine := outside.file("mio.txt", 7, 1)
	link := s.path("series-1-1.duckdb.wal")
	symlink(t, mine, link)
	if err := deleteExclusive(link); err != nil {
		t.Fatal(err)
	}
	if exists(link) || !exists(mine) {
		t.Fatal("se borra el enlace y solo el enlace")
	}
}

func TestTheGameNoteGoesWithItsRecording(t *testing.T) {
	s := newScratch(t)
	s.file("series-1-1.duckdb", 1, 1)
	s.file("series-2-1.duckdb", 1, 2)
	kept := s.file("series-2-1.game", 3, 2)
	gone := s.file("series-1-1.game", 3, 1)
	stray := s.file("series-9-1.game", 3, 1)
	pruned(t, s.dir, at2000, 2, maxBytes)
	if exists(s.path("series-1-1.duckdb")) || exists(gone) || exists(stray) || !exists(kept) {
		t.Fatal(exists(s.path("series-1-1.duckdb")), exists(gone), exists(stray), exists(kept))
	}
}
