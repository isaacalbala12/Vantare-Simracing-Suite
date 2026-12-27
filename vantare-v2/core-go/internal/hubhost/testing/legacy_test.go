package testing

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"vantare/core/internal/ipc"
)

func fields(title string) ipc.ReportFields { return ipc.ReportFields{Module: "hub", ActionText: title} }

func write(t *testing.T, path string, v any, unix int64) string {
	t.Helper()
	data, ok := v.([]byte)
	if !ok {
		data, _ = json.Marshal(v)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, time.Unix(unix, 0), time.Unix(unix, 0)); err != nil {
		t.Fatal(err)
	}
	return path
}

func editor(t *testing.T, root, title string, at int64) string {
	return write(t, filepath.Join(root, "testing-center", "editor-draft.json"), map[string]any{"version": 1, "fields": fields(title)}, at)
}

func local(t *testing.T, root, title string, at int64) string {
	return write(t, filepath.Join(root, "testing-center", "report-draft.json"),
		map[string]any{"schemaVersion": 1, "module": "workshop", "fields": []string{title, "", "", ""}}, at)
}

func draftReply(f *ipc.ReportFields) *ipc.ServicesReply {
	r := &ipc.ServicesReply{Result: ipc.ServicesReplyDraft, Message: "Guardado"}
	if f != nil {
		r.Draft = &ipc.ReportDraft{SchemaVersion: 1, IdempotencyKey: "private-core-key", Fields: *f}
	}
	return r
}

func load(t *testing.T, root string) legacy {
	l := newLegacy(root)
	l.begin("draft.load")
	return l
}

func step(t *testing.T, l *legacy, method string, f *ipc.ReportFields) *ipc.ReportFields {
	t.Helper()
	next, err := l.complete(method, draftReply(f))
	if err != nil {
		t.Fatal(err)
	}
	return next
}

func importing(t *testing.T, l *legacy) ipc.ReportFields {
	t.Helper()
	next := step(t, l, "draft.load", nil)
	if next == nil {
		t.Fatal("se esperaba la importación protegida")
	}
	return *next
}

func exists(path string) bool { _, err := os.Lstat(path); return err == nil }

func archived(path string) string { return strings.TrimSuffix(path, ".json") + ".json.imported" }

func content(path string) string { b, _ := os.ReadFile(path); return string(b) }

func TestImportWaitsForConfirmationAndKeepsBytes(t *testing.T) {
	root := t.TempDir()
	first, second := editor(t, root, "editor private", 100), local(t, root, "local private", 101)
	original := []string{content(first), content(second)}
	l := load(t, root)
	selected := importing(t, &l)
	if selected.ActionText != "local private" || selected.Module != "unknown" || !exists(first) || !exists(second) {
		t.Fatal(selected)
	}
	step(t, &l, "draft.load", &selected)
	if l.state != legacyImported || exists(first) || exists(second) || content(archived(first)) != original[0] || content(archived(second)) != original[1] {
		t.Fatal(l.state)
	}
	l.begin("draft.load")
	if step(t, &l, "draft.load", nil) != nil {
		t.Fatal("reimporta")
	}
}

func TestProtectedDraftWins(t *testing.T) {
	root := t.TempDir()
	path := editor(t, root, "old", 100)
	l := load(t, root)
	protected := fields("protected newer value")
	if step(t, &l, "draft.load", &protected) != nil || exists(path) || !exists(archived(path)) || l.state != legacyArchived {
		t.Fatal(l.state)
	}
}

func TestUnconfirmedImportNeverArchives(t *testing.T) {
	root := t.TempDir()
	path := editor(t, root, "preserve", 100)
	l := load(t, root)
	importing(t, &l)
	if _, err := l.complete("draft.load", &ipc.ServicesReply{Result: ipc.ServicesReplyError}); err != nil || !exists(path) {
		t.Fatal(err)
	}
	other := fields("other result")
	for _, f := range []*ipc.ReportFields{nil, &other} {
		l.begin("draft.load")
		importing(t, &l)
		if _, err := l.complete("draft.load", draftReply(f)); err != errRejected {
			t.Fatal(err)
		}
		if !exists(path) || exists(archived(path)) {
			t.Fatal("archivado sin confirmación")
		}
	}
}

func TestBadSourcesStayInPlace(t *testing.T) {
	for _, c := range []struct {
		local bool
		data  []byte
	}{
		{false, []byte("malformed")}, {false, []byte(`{"version":2,"fields":{"actionText":"","expectedText":"","observedText":"","contextText":"","module":"hub"}}`)},
		{false, []byte(strings.Repeat("x", editorLimit+1))}, {true, []byte("broken")}, {true, []byte(strings.Repeat("x", localLimit+1))},
		{true, []byte(`{"schemaVersion":1,"module":"other","fields":["","","",""]}`)},
		{true, []byte(`{"schemaVersion":1,"module":"hub","fields":["","",""]}`)},
	} {
		root := t.TempDir()
		name := "editor-draft.json"
		if c.local {
			name = "report-draft.json"
		}
		path := write(t, filepath.Join(root, "testing-center", name), c.data, 100)
		l := load(t, root)
		reply := draftReply(nil)
		next, err := l.complete("draft.load", reply)
		if err != nil || next != nil || l.state != legacyPreserved || !strings.Contains(reply.Message, "se conserva") || content(path) != string(c.data) {
			t.Fatal(len(c.data), l.state, reply.Message)
		}
		// El recorrido se hace una sola vez.
		local(t, root, "now valid but not reread", 101)
		l.begin("draft.load")
		if step(t, &l, "draft.load", nil) != nil {
			t.Fatal("releído")
		}
	}
}

func TestChangedSourcesAndConflictingArchives(t *testing.T) {
	root := t.TempDir()
	path := editor(t, root, "first", 100)
	l := load(t, root)
	selected := importing(t, &l)
	os.WriteFile(path, []byte("changed by another Hub"), 0o600)
	step(t, &l, "draft.load", &selected)
	if content(path) != "changed by another Hub" || exists(archived(path)) {
		t.Fatal("tocado")
	}
	editor(t, root, "second", 101)
	os.WriteFile(archived(path), []byte("older archive"), 0o600)
	l = load(t, root)
	selected = importing(t, &l)
	step(t, &l, "draft.load", &selected)
	if !exists(path) || content(archived(path)) != "older archive" {
		t.Fatal("archivo pisado")
	}
}

func TestEqualTimesPreferEditorAndDiscardKeepsSources(t *testing.T) {
	root := t.TempDir()
	first, second := editor(t, root, "editor wins", 100), local(t, root, "local", 100)
	l := load(t, root)
	if importing(t, &l).ActionText != "editor wins" {
		t.Fatal("elegido")
	}
	l.begin("draft.discard")
	step(t, &l, "draft.discard", nil)
	if !exists(first) || !exists(second) || exists(archived(first)) || exists(archived(second)) {
		t.Fatal("retirado sin ver")
	}
}

func TestSaveAndDiscardNeverRetireUnseenSources(t *testing.T) {
	for _, failedLoad := range []bool{false, true} {
		for _, method := range []string{"draft.save", "draft.discard"} {
			root := t.TempDir()
			path := editor(t, root, "unseen", 100)
			l := newLegacy(root)
			if failedLoad {
				l.begin("draft.load")
				importing(t, &l)
				l.complete("draft.load", &ipc.ServicesReply{Result: ipc.ServicesReplyError})
			}
			l.begin(method)
			var f *ipc.ReportFields
			if method == "draft.save" {
				v := fields("new editor")
				f = &v
			}
			step(t, &l, method, f)
			if !exists(path) || exists(archived(path)) {
				t.Fatal(method, failedLoad)
			}
		}
	}
}

func TestCleaningAndOriginalBytes(t *testing.T) {
	root := t.TempDir()
	path := editor(t, root, "a\r\u202eb\n\t"+strings.Repeat("é", 3000), 100)
	original := content(path)
	l := load(t, root)
	selected := importing(t, &l)
	if !strings.HasPrefix(selected.ActionText, "a b\n\t") || len(selected.ActionText) > FieldLimits[0] || !ValidFields(selected) {
		t.Fatal(selected.ActionText[:10])
	}
	step(t, &l, "draft.load", &selected)
	if l.state != legacyImportedTrimmed || content(archived(path)) != original {
		t.Fatal(l.state)
	}
	for _, limit := range FieldLimits {
		c := cleanField(strings.Repeat("é", limit), limit)
		if len(c) > limit || len(c)+2 <= limit || cleanField(c, limit) != c {
			t.Error(limit, len(c))
		}
	}
	if got := cleanField("a\x00b\r\nc\td\u200be", 4096); got != "a b \nc\tde" {
		t.Errorf("%q", got)
	}
}

func TestProtectedFieldsAreNotRevalidated(t *testing.T) {
	l := load(t, t.TempDir())
	f := fields("already saved\r")
	step(t, &l, "draft.load", &f)
}

func TestPartialArchiveRecovers(t *testing.T) {
	root := t.TempDir()
	first, second := editor(t, root, "selected", 101), local(t, root, "other", 100)
	l := load(t, root)
	selected := importing(t, &l)
	if err := os.Link(first, archived(first)); err != nil {
		t.Fatal(err)
	}
	// Abierto sin compartir el borrado: Windows no deja retirarlo.
	held, err := os.Open(first)
	if err != nil {
		t.Fatal(err)
	}
	step(t, &l, "draft.load", &selected)
	held.Close()
	if !exists(first) || exists(second) || !exists(archived(second)) {
		t.Fatal("retirada parcial")
	}
	l = load(t, root)
	selected = importing(t, &l)
	step(t, &l, "draft.load", &selected)
	if exists(first) || !exists(archived(first)) {
		t.Fatal("no recupera")
	}
}

func TestLinksAreNeverFollowed(t *testing.T) {
	root := t.TempDir()
	target := write(t, filepath.Join(root, "private.json"), []byte("private untouched"), 100)
	path := filepath.Join(root, "testing-center", "editor-draft.json")
	os.MkdirAll(filepath.Dir(path), 0o700)
	if err := os.Symlink(target, path); err != nil {
		t.Skip("sin privilegio de enlaces")
	}
	l := load(t, root)
	step(t, &l, "draft.load", nil)
	if l.state != legacyPreserved || content(target) != "private untouched" || !exists(path) {
		t.Fatal(l.state)
	}
}

func TestFailedArchiveWaitsForLoad(t *testing.T) {
	root := t.TempDir()
	path := editor(t, root, "old", 100)
	os.WriteFile(archived(path), []byte("conflicting old archive"), 0o600)
	l := load(t, root)
	protected := fields("protected")
	step(t, &l, "draft.load", &protected)
	os.Remove(archived(path))
	for _, method := range []string{"draft.save", "draft.save", "draft.discard"} {
		l.begin(method)
		f := &protected
		if method == "draft.discard" {
			f = nil
		}
		step(t, &l, method, f)
		if !exists(path) || exists(archived(path)) {
			t.Fatal("reintenta sin cargar")
		}
	}
	l.begin("draft.load")
	step(t, &l, "draft.load", &protected)
	if exists(path) || !exists(archived(path)) || l.warning != "" || l.state != legacyArchived {
		t.Fatal(l.state, l.warning)
	}
}

func TestConflictedImportReleases(t *testing.T) {
	root := t.TempDir()
	path := editor(t, root, "local loser", 100)
	original := content(path)
	l := load(t, root)
	importing(t, &l)
	if _, err := l.complete("draft.load", &ipc.ServicesReply{Result: ipc.ServicesReplyDraftConflict}); err != nil {
		t.Fatal(err)
	}
	if l.importing || content(path) != original {
		t.Fatal("tocado")
	}
	importing(t, &l)
}
