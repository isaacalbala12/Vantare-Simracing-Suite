package license

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
	"vantare/core/internal/services"
)

func readJSON(store *Store, name string, into any) (Read, error) {
	return store.ReadWith(name, func(data []byte) error { return json.Unmarshal(data, into) })
}

func testStore(t *testing.T) *Store {
	t.Helper()
	store, err := OpenStore(t.TempDir(), "storage-test")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func docPath(t *testing.T, store *Store, name string) string {
	t.Helper()
	path, err := store.path(name)
	must(t, err)
	return path
}

func fileBytes(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	must(t, err)
	return data
}

// hold opens path with the given share mode, as another process would.
func hold(t *testing.T, path string, share uint32) func() {
	t.Helper()
	name, err := privateName(path)
	must(t, err)
	handle, err := windows.CreateFile(name, windows.GENERIC_READ, share, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	must(t, err)
	return func() { must(t, windows.CloseHandle(handle)) }
}

func archives(t *testing.T, store *Store, name string) [][]byte {
	t.Helper()
	entries, err := os.ReadDir(store.root)
	must(t, err)
	var found [][]byte
	for _, entry := range entries {
		if _, ok := quarantineTime(name, entry.Name()); ok {
			found = append(found, fileBytes(t, filepath.Join(store.root, entry.Name())))
		}
	}
	return found
}

func TestDPAPIWrongContextAndDamageFailClosed(t *testing.T) {
	value := []byte("protected-fixture-value")
	encrypted, err := protect(value, "test-A")
	must(t, err)
	if bytes.Contains(encrypted, value) {
		t.Fatal("plaintext in the blob")
	}
	if plain, err := unprotect(encrypted, "test-A"); err != nil || !bytes.Equal(plain, value) {
		t.Fatal("round trip", err)
	}
	if _, err := unprotect(encrypted, "test-B"); err != services.ErrCorrupt {
		t.Fatal("other context", err)
	}
	encrypted[0] ^= 1
	if _, err := unprotect(encrypted, "test-A"); err != services.ErrCorrupt {
		t.Fatal("damaged blob", err)
	}
}

func TestStoreRejectsPlaintextEscapesAndOversize(t *testing.T) {
	store := testStore(t)
	must(t, store.Save("session", "value"))
	must(t, store.Save("session", "value"))
	must(t, os.WriteFile(docPath(t, store, "session"), []byte(`{"plain":true}`), 0600))
	if _, err := store.Load("session"); err != services.ErrCorrupt {
		t.Fatal("plaintext accepted", err)
	}
	must(t, store.Remove("session"))
	must(t, store.Remove("session"))
	if _, err := store.Load("session"); err != services.ErrNotFound {
		t.Fatal(err)
	}
	for _, name := range []string{"", "../escape", "Upper", "digit1", strings.Repeat("a", 41)} {
		if store.Save(name, true) != services.ErrStorage || store.Remove(name) != services.ErrStorage {
			t.Errorf("name %q accepted", name)
		}
	}
	for name, limit := range map[string]int{"binding": maxBlob / 2, "report-images": maxBlob - 64*1024, "report-attempt": maxBlob - 64*1024} {
		must(t, store.Save(name, strings.Repeat("a", limit-2)))
		if err := store.Save(name, strings.Repeat("a", limit-1)); err != services.ErrTooLarge {
			t.Errorf("%s over its limit: %v", name, err)
		}
	}
	must(t, os.WriteFile(docPath(t, store, "session"), make([]byte, maxBlob+1), 0600))
	if _, err := store.Load("session"); err != services.ErrTooLarge {
		t.Fatal("oversize blob", err)
	}
	for _, context := range []string{"", strings.Repeat("c", 2049)} {
		if _, err := OpenStore(t.TempDir(), context); err != services.ErrStorage {
			t.Errorf("context of %d bytes: %v", len(context), err)
		}
	}
}

// Rust remove_file never deletes a directory standing where a document should be.
func TestRemoveLeavesDirectoriesAlone(t *testing.T) {
	store := testStore(t)
	path := docPath(t, store, "binding")
	must(t, os.Mkdir(path, 0700))
	if err := store.Remove("binding"); err != services.ErrStorage {
		t.Fatal(err)
	}
	if info, err := os.Stat(path); err != nil || !info.IsDir() {
		t.Fatal("directory removed", err)
	}
}

func TestQuarantinesKeepThreeRecentCopiesPerDocument(t *testing.T) {
	store := testStore(t)
	for _, name := range []string{"account", "oauth-metadata"} {
		legacy := []string{name + ".corrupto", name + "-" + strings.Repeat("a", 64) + ".corrupto"}
		for _, file := range legacy {
			must(t, os.WriteFile(filepath.Join(store.root, file), []byte("legacy"), 0600))
		}
		path := docPath(t, store, name)
		for at := range byte(4) {
			must(t, os.WriteFile(path, bytes.Repeat([]byte{at + 1}, 16), 0600))
			must(t, store.QuarantineDated(name, uint64(at+1)))
		}
		kept := archives(t, store, name)
		if len(kept) != 3 {
			t.Fatalf("%s: %d copies", name, len(kept))
		}
		for at := byte(2); at <= 4; at++ {
			if !slices.ContainsFunc(kept, func(b []byte) bool { return bytes.Equal(b, bytes.Repeat([]byte{at}, 16)) }) {
				t.Errorf("%s: copy %d lost", name, at)
			}
		}
	}
	if len(archives(t, store, "account")) != 3 {
		t.Fatal("another document trimmed this one")
	}
}

func TestIOIsNeverCorruptionAndAFailedMovePreservesTheOriginal(t *testing.T) {
	store := testStore(t)
	must(t, store.Save("oauth-metadata", 1))
	path := docPath(t, store, "oauth-metadata")
	original := fileBytes(t, path)

	release := hold(t, path, 0)
	var value int
	if state, err := readJSON(store, "oauth-metadata", &value); err != services.ErrStorage || state == Value {
		t.Fatal("blocked read", state, err)
	}
	release()
	release = hold(t, path, windows.FILE_SHARE_READ)
	if err := store.QuarantineDated("oauth-metadata", 0); err != services.ErrStorage {
		t.Fatal("blocked rename", err)
	}
	release()
	if !bytes.Equal(fileBytes(t, path), original) || len(archives(t, store, "oauth-metadata")) != 0 {
		t.Fatal("original disturbed")
	}
	must(t, store.QuarantineDated("oauth-metadata", 0))
	must(t, store.Save("oauth-metadata", 2))
	must(t, store.QuarantineDated("oauth-metadata", 0))
	kept := archives(t, store, "oauth-metadata")
	if len(kept) != 2 || !slices.ContainsFunc(kept, func(b []byte) bool { return bytes.Equal(b, original) }) {
		t.Fatal("copies with the same date overwritten")
	}
}

func TestCleanupFailureDoesNotUndoTheMove(t *testing.T) {
	store := testStore(t)
	for at := uint64(1); at <= 3; at++ {
		must(t, store.Save("binding", at))
		must(t, store.QuarantineDated("binding", at))
	}
	oldest, err := filepath.Glob(filepath.Join(store.root, "binding-1-*"))
	must(t, err)
	release := hold(t, oldest[0], windows.FILE_SHARE_READ)
	must(t, store.Save("binding", 4))
	must(t, store.QuarantineDated("binding", 4))
	if len(archives(t, store, "binding")) != 4 {
		t.Fatal("expected the locked copy to survive")
	}
	release()
	must(t, store.Save("binding", 5))
	must(t, store.QuarantineDated("binding", 5))
	if len(archives(t, store, "binding")) != 3 {
		t.Fatal("cleanup not retried")
	}
}

func TestRetireCacheAndSessionOnlyAfterRevocation(t *testing.T) {
	store := testStore(t)
	for _, name := range []string{"account", "binding", "roadmap"} {
		must(t, store.Save(name, "old-"+name))
		must(t, store.QuarantineDated(name, 1))
		must(t, store.Save(name, "new-"+name))
	}
	for _, name := range []string{"account", "binding", "authority", "report-draft", "unknown"} {
		if err := store.RetireCache(name); err != services.ErrStorage {
			t.Errorf("%s purged as cache: %v", name, err)
		}
	}
	must(t, store.RetireCache("roadmap"))
	if _, err := store.Load("roadmap"); err != services.ErrNotFound || len(archives(t, store, "roadmap")) != 0 {
		t.Fatal("cache not purged", err)
	}

	denied := func([]byte) error { return services.ErrOffline }
	if err := store.RetireSession(denied); err != services.ErrOffline || len(archives(t, store, "account")) != 1 {
		t.Fatal("session deleted without ACK", err)
	}
	var seen []string
	must(t, store.RetireSession(func(raw []byte) error {
		seen = append(seen, string(raw))
		return nil
	}))
	slices.Sort(seen)
	if !slices.Equal(seen, []string{`"new-account"`, `"old-account"`}) || len(archives(t, store, "account")) != 0 {
		t.Fatal("copies retired", seen)
	}
	must(t, os.WriteFile(docPath(t, store, "account"), []byte("damaged"), 0600))
	if store.RetireSession(func([]byte) error { return nil }) == nil {
		t.Fatal("damaged session retired without revocation")
	}
	if !bytes.Equal(fileBytes(t, docPath(t, store, "account")), []byte("damaged")) {
		t.Fatal("damaged session lost")
	}
	if len(archives(t, store, "binding")) != 1 {
		t.Fatal("durable copy touched")
	}
}

// The installed beta keeps its data under paths longer than MAX_PATH.
func TestStoreSupportsLongPaths(t *testing.T) {
	root := filepath.Join(t.TempDir(), "generations", strings.Repeat("g", 120), strings.Repeat("h", 120))
	store, err := OpenStore(root, "beta-long-path")
	must(t, err)
	must(t, store.Save("session", "fixture"))
	must(t, store.Save("session", "updated"))
	must(t, store.Close())
	store, err = OpenStore(root, "beta-long-path")
	must(t, err)
	defer store.Close()
	var value string
	if state, err := readJSON(store, "session", &value); state != Value || err != nil || value != "updated" {
		t.Fatal(state, err, value)
	}
	// The namespace is the SHA-256 of the context, as Rust names it.
	if filepath.Base(store.root) != fmt.Sprintf("%x", sha256.Sum256([]byte("beta-long-path"))) {
		t.Fatal(store.root)
	}
}
