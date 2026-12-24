package flows

import (
	"testing"

	"vantare/core/internal/domain"
)

// A 60 Hz sin eventos no se despierta al dueño; con un evento nuevo, sí.
func TestPublishWakesTheOwnerOnlyForNewEvents(t *testing.T) {
	h := &EventHost{wake: make(chan struct{}, 1)}
	journal := NewJournal(Cursor{Epoch: 1})
	h.cut.tail = journal.Tail()
	photo := domain.DefaultSnapshot()
	photo.Epoch = 1
	for range 3 {
		photo.Sequence++
		h.Publish(&photo, journal)
	}
	if len(h.wake) != 0 {
		t.Fatal("una foto sin eventos despertó al dueño")
	}
	if h.cut.photo.Sequence != photo.Sequence {
		t.Fatal("el corte no tiene la última foto")
	}
	next := photo
	next.Sequence++
	next.State.SourceState = domain.SourceStateLost
	journal.Observe(&photo, &next)
	h.Publish(&next, journal)
	if len(h.wake) != 1 {
		t.Fatal("un evento nuevo no despertó al dueño")
	}
}
