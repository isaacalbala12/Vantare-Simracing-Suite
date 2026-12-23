package rights

import (
	"testing"
	"time"

	"vantare/core/internal/domain"
	"vantare/core/internal/ipc"
	"vantare/core/internal/license"
)

func paidHost(t *testing.T) *Host {
	t.Helper()
	now := time.Now().Unix()
	text, keys := ownerKeys(t, now+86400, now-10)
	o := open(t, t.TempDir(), keys, WallNow())
	t.Cleanup(func() { _ = o.Close() })
	must(t, o.Install(text, WallNow(), 0))
	d := domain.DefaultSnapshot()
	h := &Host{owner: o, latest: observed{view: viewOf(&d)}, start: time.Now()}
	must(t, h.advance(time.Since(h.start), true))
	if h.policy.State.Kind != ipc.AccessStateActive {
		t.Fatal(h.policy.State)
	}
	return h
}

func stillActive(t *testing.T, h *Host, err error) {
	t.Helper()
	if err != nil || h.policy.State.Kind != ipc.AccessStateActive || !h.policy.Live {
		t.Fatal(h.policy.State, h.policy.Live, err)
	}
}

// Publish can finish while advance is under way: the entry it stamps must not
// look like one from the future.
func TestASessionStartingDuringAnAdvanceKeepsTheAccess(t *testing.T) {
	h := paidHost(t)
	h.latestMu.Lock() // a Publish in progress
	done := make(chan error, 1)
	go func() { done <- h.advance(time.Since(h.start), true) }()
	time.Sleep(50 * time.Millisecond) // advance has done all it can without the lock
	seen := viewOf(photo(true))
	h.latest = observed{seen, sessionEntryTime(h.latest, seen, WallNow())}
	h.latestMu.Unlock()
	stillActive(t, h, <-done)
}

// The wall clock can step back a little between the publication and the
// advance. That is not a reason to deny until the core restarts.
func TestAnEntryAheadOfTheClockIsNotADeadEnd(t *testing.T) {
	for _, ahead := range []time.Duration{time.Millisecond, time.Second, time.Hour} {
		h := paidHost(t)
		h.latest = observed{viewOf(photo(true)), WallNow().Add(ahead)}
		stillActive(t, h, h.advance(time.Since(h.start), true))
		stillActive(t, h, h.advance(time.Since(h.start), true))
	}
}

// La hora de gracia de un derecho hasta el 31-12-9999 no cabe en JSON.
func TestARightUntilTheEndOfYear9999SurvivesEnteringTheTrack(t *testing.T) {
	now := time.Now().Unix()
	s := newSigner(t, "test")
	for _, until := range []string{"9999-12-31T23:59:59Z", "9999-12-31T23:30:00-02:00"} {
		text := s.credential(t, now-10, []license.Capability{{Key: "vantare.plan.pro", PaidThrough: until}})
		o := open(t, t.TempDir(), s.public, wall(now))
		must(t, o.Install(text, wall(now), 0))
		p, err := o.AdvanceObservedSession(photo(true), "", wall(now+2), wall(now+2), ticks(2))
		if err != nil || p.State.Kind != ipc.AccessStateActive || p.Catalog != ipc.CatalogAccessPro {
			t.Fatal(until, p.State, p.Catalog, err)
		}
		must(t, o.Close())
	}
}
