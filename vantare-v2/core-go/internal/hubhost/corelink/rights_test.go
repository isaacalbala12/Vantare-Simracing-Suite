package corelink

import (
	"errors"
	"io"
	"os"
	"testing"

	"vantare/core/internal/ipc"
)

func observed(kind string, revision uint64) ipc.Policy {
	return ipc.Policy{Version: ipc.ControlVersion, Epoch: 1, Revision: revision, CheckedAtMs: 1000, State: ipc.AccessState{Kind: kind}}
}

func TestTheFeedPublishesDenialsAndKeepsThemOnlyForTheirOwnTime(t *testing.T) {
	for _, kind := range []string{ipc.AccessStateRevoked, ipc.AccessStateExpired, ipc.AccessStateUnavailable,
		ipc.AccessStateUnconfigured, ipc.AccessStateRecoveryRequired, ipc.AccessStateClockBehind} {
		c := cursor{1, 1}
		got := c.observe(observed(kind, 2), nil, nil, 1000)
		if got == nil || got.State.Kind != kind {
			t.Fatal(kind, "denial not published")
		}
		held := c.observe(ipc.Policy{}, os.ErrDeadlineExceeded, got, 2999)
		if held == nil || held.CheckedAtMs != 1000 {
			t.Fatal(kind, "original time to live")
		}
		if c.observe(ipc.Policy{}, os.ErrDeadlineExceeded, held, 3000) != nil {
			t.Fatal(kind, "it expires")
		}
		if c.observe(observed(kind, 1), nil, got, 1000) != nil {
			t.Fatal(kind, "an older revision")
		}
	}
	c := cursor{}
	update := c.observe(ipc.Policy{}, ipc.VersionMismatch{}, nil, 1000)
	if update == nil || update.State.Kind != ipc.AccessStateUpdateRequired {
		t.Fatal("generation")
	}
	previous := observed(ipc.AccessStateRevoked, 1)
	if c.observe(ipc.Policy{}, ipc.ErrInvalidData, &previous, 1000) != nil {
		t.Fatal("a broken peer is not trusted")
	}
}

func TestAnOldAuthorityStopsBeingAskedForTheAccount(t *testing.T) {
	var a accountProbe
	calls := 0
	hang := func() (*ipc.AccountObservation, error) { calls++; return nil, io.EOF }
	now := func() uint64 { return 1000 }
	for range 5 {
		a.observe(1, nil, hang, now)
	}
	if calls != 3 {
		t.Fatal(calls)
	}
	a.observe(2, nil, hang, now)
	if calls != 4 || a.observe(0, nil, hang, now) != nil || calls != 4 {
		t.Fatal("a new epoch asks again; none does not", calls)
	}
	// Un plazo vencido conserva la observación vigente; otro fallo, no.
	kept := &ipc.AccountObservation{Policy: observed(ipc.AccessStateRevoked, 1)}
	late := func() (*ipc.AccountObservation, error) { return nil, os.ErrDeadlineExceeded }
	if a.observe(1, kept, late, now) != kept {
		t.Fatal("kept")
	}
	if a.observe(1, kept, func() (*ipc.AccountObservation, error) { return nil, errors.New("denied") }, now) != nil {
		t.Fatal("dropped")
	}
}
