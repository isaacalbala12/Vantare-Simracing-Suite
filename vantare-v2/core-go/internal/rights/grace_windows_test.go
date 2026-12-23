package rights

import (
	"testing"

	"vantare/core/internal/domain"
	"vantare/core/internal/ipc"
	"vantare/core/internal/license"
)

const start = int64(1_790_800_000)

const marker = "fixture-session-start-1"

// savedGrace leaves a durable game grace earned by an identified session.
func savedGrace(t *testing.T, root string) string {
	t.Helper()
	credential, keys := ownerKeys(t, start+20, start-10)
	o := open(t, root, keys, wall(start))
	must(t, o.Install(credential, wall(start), 0))
	see(t, o, identified(), marker, start+5, start+25, 25)
	must(t, o.Close())
	return keys
}

func TestRestartKeepsTheSameAbsoluteDeadlineAcrossLocalIDs(t *testing.T) {
	root, end := t.TempDir(), start+20+3600
	keys := savedGrace(t, root)
	for epoch, now := range []int64{start + 100, end - 1} {
		o := open(t, root, keys, wall(now))
		if o.Policy().Engineer || advance(t, o, new(domain.DefaultSnapshot()), now, 0).Engineer {
			t.Fatal("grace before the first live snapshot")
		}
		snapshot := identified()
		snapshot.State.Session.ID = domain.SessionID(epoch + 2)
		p := see(t, o, snapshot, marker, now, now, 0)
		if !p.Engineer || !p.State.PermitsAccess() || !is(p.EffectiveUntilMS(), end) {
			t.Fatalf("same stable session: %+v", p)
		}
		if now == end-1 {
			p = see(t, o, snapshot, marker, now, end, 1)
			if p.Engineer || !p.State.PermitsAccess() {
				t.Fatalf("exact end: %+v", p)
			}
		}
		must(t, o.Close())
	}
}

func TestFirstLiveMismatchDiscardsSavedGracePermanently(t *testing.T) {
	for name, change := range map[string]func(*domain.Snapshot, *string){
		"otra salida":    func(_ *domain.Snapshot, m *string) { *m = "fixture-session-start-2" },
		"otro simulador": func(s *domain.Snapshot, _ *string) { s.Origin.Source.Simulator = "acc" },
		"otro circuito":  func(s *domain.Snapshot, _ *string) { s.State.Session.TrackName = domain.Reliable("Spa") },
		"otro tipo": func(s *domain.Snapshot, _ *string) {
			s.State.Session.Kind = domain.Reliable(domain.SessionKind{Tag: domain.SessionKindPractice})
		},
		"sin marca":       func(_ *domain.Snapshot, m *string) { *m = "" },
		"circuito rancio": func(s *domain.Snapshot, _ *string) { s.State.Session.TrackName = domain.Stale("Monza") },
		"repetición":      func(s *domain.Snapshot, _ *string) { s.Origin.Source.Kind = domain.SourceKindReplay },
		"repetición rancia": func(s *domain.Snapshot, _ *string) {
			s.Origin.Source.Kind = domain.SourceKindReplay
			s.State.SourceState = domain.SourceStateStale
		},
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			keys := savedGrace(t, root)
			snapshot, started := identified(), marker
			change(snapshot, &started)
			o := open(t, root, keys, wall(start+100))
			if p := see(t, o, snapshot, started, start+100, start+100, 0); p.Engineer || !p.State.PermitsAccess() {
				t.Fatalf("first session does not match: %+v", p)
			}
			must(t, o.Close())
			o = open(t, root, keys, wall(start+101))
			if see(t, o, identified(), marker, start+101, start+101, 0).Engineer {
				t.Fatal("the original identity recovered the margin")
			}
		})
	}
}

func TestRestartAfterDeadlineOrClockRollbackCannotRestoreGrace(t *testing.T) {
	for _, elapsed := range []int64{24, 3620} {
		root := t.TempDir()
		keys := savedGrace(t, root)
		now := start + elapsed
		o := open(t, root, keys, wall(now))
		if quarantined := o.boundSubject == ""; quarantined != (elapsed == 24) {
			t.Fatalf("elapsed %d: binding quarantined %v", elapsed, quarantined)
		}
		p := see(t, o, identified(), marker, now, now, 0)
		if p.Engineer || elapsed == 24 && p.State.PermitsAccess() {
			t.Fatalf("elapsed %d restored grace: %+v", elapsed, p)
		}
	}
}

func TestMissingCorruptOrLegacyStateCannotRestoreGrace(t *testing.T) {
	for _, corruption := range []string{"missing", "corrupt", "legacy"} {
		t.Run(corruption, func(t *testing.T) {
			root := t.TempDir()
			keys := savedGrace(t, root)
			switch corruption {
			case "missing":
				must(t, removeDocument(root, "authority"))
			case "corrupt":
				damage(t, root, "authority")
			default:
				store, err := license.OpenStore(root, "core-rights-v1")
				must(t, err)
				saved := stored(t, store, "authority")
				game := saved["game"].(map[string]any)
				delete(game, "identity")
				delete(game, "deadlines")
				must(t, store.Save("authority", saved))
				must(t, store.Close())
			}
			o := open(t, root, keys, wall(start+100))
			if see(t, o, identified(), marker, start+100, start+100, 0).Engineer {
				t.Fatal("unverifiable margin restored")
			}
		})
	}
}

func TestExactHourLiveOnlyNeverResets(t *testing.T) {
	begin, expiry := int64(1_790_770_000), int64(1_790_770_020)
	credential, keys := ownerKeys(t, expiry, begin-10)
	root := t.TempDir()
	o := open(t, root, keys, wall(begin))
	must(t, o.Install(credential, wall(begin), 0))
	p := advance(t, o, photo(true), begin+5, 5)
	if !p.Engineer || !p.State.PermitsAccess() || !is(p.EffectiveUntilMS(), expiry+3600) {
		t.Fatalf("entry: %+v", p)
	}
	if !advance(t, o, photo(true), expiry+3599, 3619).Engineer ||
		advance(t, o, photo(true), expiry+3600, 3620).Engineer ||
		advance(t, o, photo(false), expiry+3601, 3621).Engineer ||
		advance(t, o, photo(true), expiry+3602, 3622).Engineer {
		t.Fatal("the hour is not exact or renews on reconnect")
	}
	must(t, o.Close())
	o = open(t, root, keys, wall(expiry+3603))
	if advance(t, o, photo(true), expiry+3603, 0).Engineer {
		t.Fatal("recycled ID confirmed the previous race")
	}
	must(t, o.Invalidate(wall(expiry+3603), 0))
	must(t, o.Close())
	o = open(t, root, keys, wall(expiry+3604))
	if o.Install(credential, wall(expiry+3604), 0) == nil || advance(t, o, photo(true), expiry+3604, 0).Engineer {
		t.Fatal("logout undone")
	}
}

func TestExpiredCredentialCannotRestoreGraceWithARecycledID(t *testing.T) {
	credential, keys := ownerKeys(t, start+20, start-10)
	root := t.TempDir()
	o := open(t, root, keys, wall(start))
	must(t, o.Install(credential, wall(start), 0))
	if !see(t, o, photo(true), "", start+5, start+25, 25).Engineer {
		t.Fatal("observed entry lost")
	}
	must(t, o.Close())
	o = open(t, root, keys, wall(start+30))
	if advance(t, o, photo(true), start+30, 0).Engineer {
		t.Fatal("recycled local ID restored grace")
	}
}

func TestLateTransferUsesEntryTimeAndNeverGracesNewerRights(t *testing.T) {
	for _, test := range []struct {
		issued int64
		grace  bool
	}{{start - 10, true}, {start + 6, false}} {
		credential, keys := ownerKeys(t, start+60, test.issued)
		o := open(t, t.TempDir(), keys, wall(start))
		if advance(t, o, photo(true), start+5, 5).Engineer {
			t.Fatal("rights without transfer")
		}
		must(t, o.Install(credential, wall(start+10), ticks(10)))
		if got := see(t, o, photo(true), "", start+5, start+61, 61).Engineer; got != test.grace {
			t.Fatalf("issued %d: grace %v", test.issued, got)
		}
	}
}

func TestNoGraceForExpiredEntryCorruptInputRollbackOrAnotherDevice(t *testing.T) {
	credential, keys := ownerKeys(t, start+20, start-10)
	o := open(t, t.TempDir(), keys, wall(start))
	must(t, o.Install(credential, wall(start), 0))
	if advance(t, o, photo(false), start+20, 20).Engineer || advance(t, o, photo(true), start+21, 21).Engineer {
		t.Fatal("expired entry granted")
	}
	if _, err := o.AdvanceObservedSession(photo(true), "", wall(start+19), wall(start+19), ticks(22)); err == nil {
		t.Fatal("clock rollback accepted")
	}
	if o.Install(credential+"corrupt", wall(start+22), ticks(22)) == nil || o.Policy().Engineer {
		t.Fatal("corrupt credential accepted")
	}
	other := openFixtureOwner(t, t.TempDir(), keys, "wrong-legacy", wall(start))
	if other.Install(credential, wall(start), 0) == nil {
		t.Fatal("credential of another device accepted")
	}
}

func pausedOwner(t *testing.T, begin int64) *Owner {
	t.Helper()
	credential, keys := ownerKeys(t, begin+20, begin-10)
	o := open(t, t.TempDir(), keys, wall(begin))
	must(t, o.Install(credential, wall(begin), 0))
	advance(t, o, photo(true), begin+5, 5)
	return o
}

func TestLongPauseAndResumeKeepTheOriginalHour(t *testing.T) {
	o := pausedOwner(t, start)
	for _, step := range []struct {
		elapsed int64
		state   domain.SourceState
		allowed bool
	}{
		{10, domain.SourceStatePaused, true},
		{1800, domain.SourceStatePaused, true},
		{1801, domain.SourceStateLive, true},
		{2000, domain.SourceStatePaused, true},
		{3619, domain.SourceStatePaused, true},
		{3620, domain.SourceStatePaused, false},
		{3621, domain.SourceStateLive, false},
	} {
		snapshot := photo(true)
		snapshot.State.SourceState = step.state
		p := advance(t, o, snapshot, start+step.elapsed, step.elapsed)
		kind := ipc.AccessStateActive
		if step.allowed && step.elapsed >= 20 {
			kind = ipc.AccessStateGrace
		}
		deadlines := p.SignedUntilMs == nil && p.GraceUntilMs == nil && p.EffectiveUntilMS() == nil
		if step.allowed {
			deadlines = is(p.SignedUntilMs, start+20) && is(p.GraceUntilMs, start+3620) && is(p.EffectiveUntilMS(), start+3620)
		}
		if p.Engineer != step.allowed || !p.State.PermitsAccess() || p.State.Kind != kind || !deadlines ||
			p.Live != (step.state == domain.SourceStateLive) {
			t.Fatalf("elapsed %d: %+v", step.elapsed, p)
		}
	}
}

func TestLeavingOrChangingAPausedSessionDiscardsGrace(t *testing.T) {
	for exit := range 4 {
		o := pausedOwner(t, start)
		snapshot := photo(true)
		snapshot.State.SourceState = domain.SourceStatePaused
		if !advance(t, o, snapshot, start+21, 21).Engineer {
			t.Fatal("paused grace")
		}
		switch exit {
		case 0:
			snapshot.State.SourceState = domain.SourceStateWaiting
		case 1:
			snapshot.State.Session.ID++
		case 2:
			snapshot.Origin.Source.Kind = domain.SourceKindReplay
		default:
			must(t, o.Invalidate(wall(start+21), ticks(21)))
		}
		if advance(t, o, snapshot, start+22, 22).Engineer || advance(t, o, photo(true), start+23, 23).Engineer {
			t.Fatalf("exit %d renewed grace", exit)
		}
	}
}

func TestPausedWithoutALiveEntryDoesNotCreateGrace(t *testing.T) {
	credential, keys := ownerKeys(t, start+20, start-10)
	o := open(t, t.TempDir(), keys, wall(start))
	must(t, o.Install(credential, wall(start), 0))
	snapshot := photo(true)
	snapshot.State.SourceState = domain.SourceStatePaused
	advance(t, o, snapshot, start+5, 5)
	if advance(t, o, snapshot, start+21, 21).Engineer || advance(t, o, photo(true), start+22, 22).Engineer {
		t.Fatal("grace created without an entry")
	}
}

func TestChannelOnlyGraceDoesNotChangeThePublishedState(t *testing.T) {
	s := newSigner(t, "test")
	credential := s.credential(t, start-10, []license.Capability{paid("vantare.channel.testers", start+20), perpetual("vantare.plan.founders")})
	o := open(t, t.TempDir(), s.public, wall(start))
	must(t, o.Install(credential, wall(start), 0))
	advance(t, o, photo(true), start+5, 5)
	p := advance(t, o, photo(true), start+21, 21)
	if p.State.Kind != ipc.AccessStateActive || p.Catalog != ipc.CatalogAccessFounders ||
		p.SignedUntilMs != nil || p.GraceUntilMs != nil || !p.Engineer {
		t.Fatalf("channel grace leaked into the policy: %+v", p)
	}
}
