package strategy

// Ocupado no es dañado (#3049): un borrador que no se deja leer se deja donde
// está y vuelve en cuanto se puede.

import (
	"bytes"
	"os"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// hold coge path en exclusiva, como un antivirus, y da cómo soltarlo.
func hold(t *testing.T, path string) func() {
	t.Helper()
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	handle, err := windows.CreateFile(name, windows.GENERIC_READ, 0, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	released := false
	release := func() {
		if !released {
			released = true
			_ = windows.CloseHandle(handle)
		}
	}
	t.Cleanup(release)
	return release
}

// left deja un borrador sin guardar de Ana y da su archivo y sus bytes.
func left(t *testing.T, r root) (string, []byte) {
	t.Helper()
	r.write(primaryName, document(t, "2.1.0", "event-1"))
	b := startHub(t, r, "ana")
	b.edit("Lo de antes")
	b.close()
	path := draftFiles(t, r)[0]
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return path, data
}

func (b *hub) tick() {
	b.t.Helper()
	b.m.state.draft.tried = time.Time{}
	if err := b.m.Tick(b.h); err != nil {
		b.t.Fatal(err)
	}
}

func TestABrieflyHeldDraftIsReadAfterRetrying(t *testing.T) {
	r := newRoot(t)
	path, _ := left(t, r)
	release := hold(t, path)
	timer := time.AfterFunc(300*time.Millisecond, release)
	defer timer.Stop()
	if got := startHub(t, r, "ana").must("strategy.open", nil); !got.Dirty || !bytes.Contains([]byte(names(got)), []byte("Lo de antes")) {
		t.Fatal(names(got), got.Dirty)
	}
}

func TestAHeldDraftIsLeftAloneAndComesBack(t *testing.T) {
	r := newRoot(t)
	path, data := left(t, r)
	release := hold(t, path)
	b := startHub(t, r, "ana")
	if got := b.must("strategy.open", nil); got.Dirty {
		t.Fatal("abre algo sin guardar", names(got))
	}
	b.tick()
	release()
	b.tick()
	got := b.must("strategy.view", nil)
	if !got.Dirty || !bytes.Contains([]byte(names(got)), []byte("Lo de antes")) {
		t.Fatal("no vuelve", names(got))
	}
	if now, err := os.ReadFile(path); err != nil || !bytes.Equal(now, data) {
		t.Fatal("se tocó el borrador", err)
	}
	if kept := draftFiles(t, r); len(kept) != 1 {
		t.Fatal(kept)
	}
}

func TestWithAHeldDraftNeitherIsLost(t *testing.T) {
	r := newRoot(t)
	path, data := left(t, r)
	release := hold(t, path)
	b := startHub(t, r, "ana")
	edited := b.edit("Lo nuevo")
	waitFor(t, "borrador nuevo", func() bool { return len(draftFiles(t, r)) == 2 })
	release()
	b.tick()
	if got := b.must("strategy.view", nil); got.Revision != edited.Revision {
		t.Fatal("se cambió lo que se estaba editando", names(got))
	}
	if now, err := os.ReadFile(path); err != nil || !bytes.Equal(now, data) {
		t.Fatal("se pisó el borrador viejo", err)
	}
	b.close()
	// Primero vuelve lo último; al descartarlo, lo de antes.
	after := startHub(t, r, "ana")
	got := after.must("strategy.open", nil)
	if !bytes.Contains([]byte(names(got)), []byte("Lo nuevo")) {
		t.Fatal(names(got))
	}
	after.must("strategy.discard", &revisionParams{Revision: got.Revision})
	after.close()
	if got := startHub(t, r, "ana").must("strategy.open", nil); !bytes.Contains([]byte(names(got)), []byte("Lo de antes")) {
		t.Fatal("lo de antes se perdió", names(got))
	}
}
