package rights

import (
	"sync"
	"testing"

	"vantare/core/internal/domain"
)

// The core publishes one buffer that it rewrites on every cycle. Nothing the
// host reads later may come from that memory.
func TestPublishKeepsNothingFromTheCoreBuffer(t *testing.T) {
	h := new(Host)
	buffer := *identified()
	h.Publish(&buffer)
	first := h.observation()
	if first.entry.IsZero() {
		t.Fatal("live entry not recorded")
	}
	buffer.State.Session.ID = 48 // the core is writing the next session
	if got := h.observation().session; got != 47 {
		t.Fatalf("observation changed under the reader: session %d", got)
	}
	time0 := first.entry
	for WallNow().Equal(time0) {
	}
	h.Publish(&buffer)
	if next := h.observation(); next.session != 48 || !next.entry.After(time0) {
		t.Fatalf("new session kept the previous entry: %v then %v", time0, next.entry)
	}
}

func TestPublishWhileTheHostReads(t *testing.T) {
	h := new(Host)
	buffer := *identified()
	buffer.State.Session.ID = 46
	h.Publish(&buffer)
	var publisher sync.WaitGroup
	stop := make(chan struct{})
	publisher.Go(func() {
		for id := domain.SessionID(48); ; id++ {
			select {
			case <-stop:
				return
			default:
			}
			// Even sessions are live on lmu, odd ones are a replay of nothing.
			buffer.State.Session.ID = id
			buffer.Origin.Source.Kind = domain.SourceKindLive
			if id%2 == 1 {
				buffer.Origin.Source.Kind = domain.SourceKindReplay
			}
			h.Publish(&buffer)
		}
	})
	defer publisher.Wait()
	defer close(stop)
	for range 200_000 {
		seen := h.observation()
		replay := seen.source == domain.SourceKindReplay
		if replay != (seen.session%2 == 1) || replay != seen.entry.IsZero() {
			t.Fatalf("torn observation: session %d source %v entry %v", seen.session, seen.source, seen.entry)
		}
	}
}

func TestPublishDoesNotAllocate(t *testing.T) {
	h := new(Host)
	buffer := *identified()
	if allocations := testing.AllocsPerRun(100, func() { h.Publish(&buffer) }); allocations != 0 {
		t.Fatalf("%v allocations per publication", allocations)
	}
}
