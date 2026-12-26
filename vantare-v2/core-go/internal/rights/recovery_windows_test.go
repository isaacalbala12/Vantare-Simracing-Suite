package rights

import (
	"encoding/base64"
	"os"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
	"vantare/core/internal/ipc"
	"vantare/core/internal/license"
	"vantare/core/internal/services"
)

func ownerGrant(until int64) []license.Capability {
	return []license.Capability{paid("vantare.operational.owner", until)}
}

func TestRetiredFormatsNeverReplaceTheVerifiedBinding(t *testing.T) {
	s := newSigner(t, "test")
	credential := s.credential(t, 100, nil)
	root := t.TempDir()
	o := open(t, root, s.public, wall(110))
	must(t, o.Install(credential, wall(110), 0))
	part := base64.RawURLEncoding.EncodeToString
	retired := part([]byte(`{"alg":"Ed25519"}`)) + "." + part([]byte(`{"version":2}`)) + "." + part([]byte("signature"))
	for _, text := range []string{retired, strings.Replace(credential, `"version":1`, `"version":2`, 1)} {
		rejected(t, o.InstallOnline(text, wall(110), 0), services.ErrInvalidCredential)
		if !permits(t, o, 110, 0) {
			t.Fatal("rejected input disturbed v1")
		}
	}
	saveBinding(t, o, 1, retired)
	must(t, o.Close())
	o = open(t, root, s.public, wall(110))
	if o.boundSubject != "" || permits(t, o, 110, 0) || len(archived(t, root, "binding-")) != 1 {
		t.Fatal("retired cache trusted")
	}
	must(t, o.Install(credential, wall(110), 0))
	if !permits(t, o, 110, 0) {
		t.Fatal("v1 after quarantine")
	}
}

func TestRetiredKeyCacheIsPreservedAndRecoversOnlyWithAFreshSignature(t *testing.T) {
	old, current, older := newSigner(t, "retired"), newSigner(t, "current"), newSigner(t, "older-current")
	root := t.TempDir()
	o := open(t, root, old.public, wall(110))
	stale := old.credential(t, 100, nil)
	must(t, o.Install(stale, wall(110), 0))
	must(t, o.Close())
	before := contents(t, document(root, "binding"))
	o = open(t, root, registry(current, older), wall(111))
	copies := archived(t, root, "binding-111000-")
	if o.boundSubject != "" || len(copies) != 1 || string(contents(t, copies[0])) != string(before) || permits(t, o, 111, 0) {
		t.Fatal("retired cache not preserved or trusted", copies)
	}
	rejected(t, o.Install(stale, wall(112), ticks(1)), services.ErrInvalidCredential)
	rejected(t, o.Install(older.credential(t, 99, nil), wall(112), ticks(1)), services.ErrClock)
	if _, err := os.Stat(document(root, "binding")); err == nil {
		t.Fatal("rejected input replaced the cache")
	}
	must(t, o.Install(current.credential(t, 112, nil), wall(112), ticks(1)))
	if !permits(t, o, 112, 1) || string(contents(t, copies[0])) != string(before) {
		t.Fatal("fresh signature")
	}
}

func TestUnverifiedCacheIsQuarantinedWithoutRights(t *testing.T) {
	for _, version := range []uint8{0, 1} {
		s := newSigner(t, "test")
		credential := s.credential(t, 100, nil)
		if version == 1 {
			head, _, _ := strings.Cut(credential, `"signature":"`)
			credential = head + `"signature":"` + strings.Repeat("A", 86) + `"}`
		}
		root := t.TempDir()
		o := open(t, root, s.public, wall(110))
		saveBinding(t, o, version, credential)
		must(t, o.Close())
		o = open(t, root, s.public, wall(110))
		if o.boundSubject != "" || permits(t, o, 110, 0) || len(archived(t, root, "binding-")) != 1 {
			t.Fatalf("version %d: cache trusted", version)
		}
	}
}

func TestUnreadableDPAPIIsPreservedButIOIsNeverQuarantined(t *testing.T) {
	for _, locked := range []bool{false, true} {
		s := newSigner(t, "test")
		root := t.TempDir()
		must(t, open(t, root, s.public, wall(110)).Close())
		data := damage(t, root, "binding")
		if locked {
			release := hold(t, document(root, "binding"), 0)
			_, err := OpenOwner(root, s.public, Devices{device}, 1, wall(110))
			release()
			rejected(t, err, services.ErrStorage)
			if string(contents(t, document(root, "binding"))) != string(data) || len(archived(t, root, "binding-")) != 0 {
				t.Fatal("an I/O failure moved the cache")
			}
			continue
		}
		o := open(t, root, s.public, wall(110))
		copies := archived(t, root, "binding-")
		if permits(t, o, 110, 0) || len(copies) != 1 || string(contents(t, copies[0])) != string(data) {
			t.Fatal("corrupt DPAPI")
		}
	}
}

func TestQuarantinePreservesTheDurableLogoutTombstone(t *testing.T) {
	retired, late, fresh := newSigner(t, "retired"), newSigner(t, "late"), newSigner(t, "fresh")
	root := t.TempDir()
	o := open(t, root, retired.public, wall(105))
	old := retired.credential(t, 100, nil)
	must(t, o.Install(old, wall(105), 0))
	must(t, o.Invalidate(wall(110), ticks(5)))
	saveBinding(t, o, 1, old)
	must(t, o.Close())
	o = open(t, root, registry(late, fresh), wall(111))
	rejected(t, o.Install(late.credential(t, 109, nil), wall(112), 0), services.ErrDenied)
	must(t, o.Install(fresh.credential(t, 112, nil), wall(112), 0))
}

func TestAuthorityRejectedBindingIsPreservedAndAFreshGrantRecovers(t *testing.T) {
	for _, tombstone := range []bool{false, true} {
		s := newSigner(t, "test")
		old, latest, fresh := s.credential(t, 100, nil), s.credential(t, 105, nil), s.credential(t, 120, nil)
		root := t.TempDir()
		o := open(t, root, s.public, wall(105))
		must(t, o.Install(latest, wall(105), 0))
		if tombstone {
			must(t, o.Invalidate(wall(110), ticks(5)))
		}
		saveBinding(t, o, 1, old)
		before := storedText(t, o.store, "authority")
		must(t, o.Close())
		o = open(t, root, s.public, wall(111))
		if o.boundSubject != "" || permits(t, o, 111, 0) || storedText(t, o.store, "authority") != before ||
			len(archived(t, root, "binding-")) != 1 {
			t.Fatal("rejected cache", tombstone)
		}
		want := services.ErrClock
		if tombstone {
			want = services.ErrDenied
		}
		rejected(t, o.Install(old, wall(112), ticks(1)), want)
		must(t, o.Install(fresh, wall(120), ticks(9)))
		if !permits(t, o, 120, 9) {
			t.Fatal("new signed grant")
		}
	}
}

func TestAuthorityPersistFailureAtOpenDeniesRightsButKeepsInstall(t *testing.T) {
	s := newSigner(t, "test")
	root := t.TempDir()
	o := open(t, root, s.public, wall(105))
	must(t, o.Install(s.credential(t, 100, nil), wall(105), 0))
	must(t, o.Close())
	before := contents(t, document(root, "authority"))
	release := hold(t, document(root, "authority"), windows.FILE_SHARE_READ)
	o = open(t, root, s.public, wall(110))
	if permits(t, o, 110, 0) || o.Policy().State.Kind != ipc.AccessStateUnavailable {
		t.Fatalf("unacknowledged rights: %+v", o.Policy())
	}
	if string(contents(t, document(root, "authority"))) != string(before) {
		t.Fatal("original changed")
	}
	release()
	must(t, o.Install(s.credential(t, 111, nil), wall(111), ticks(1)))
	if !permits(t, o, 111, 1) {
		t.Fatal("storage writable again")
	}
}

func TestCorruptAuthorityRequiresOnlineRecoveryAndSurvivesRestart(t *testing.T) {
	s := newSigner(t, "test")
	old, fresh := s.credential(t, 100, nil), s.credential(t, 120, nil)
	root := t.TempDir()
	o := open(t, root, s.public, wall(100))
	must(t, o.Install(old, wall(100), 0))
	must(t, o.Close())
	data := damage(t, root, "authority")
	for range 2 {
		o = open(t, root, s.public, wall(120))
		rejected(t, o.Install(old, wall(120), 0), services.ErrDenied)
		if o.boundSubject != "" || permits(t, o, 120, 0) {
			t.Fatal("rights after corrupt authority")
		}
		must(t, o.Close())
	}
	copies := archived(t, root, "authority-120000-")
	if len(copies) != 1 || string(contents(t, copies[0])) != string(data) {
		t.Fatal("evidence", copies)
	}
	o = open(t, root, s.public, wall(120))
	must(t, o.InstallOnline(fresh, wall(120), 0))
	if !permits(t, o, 120, 0) {
		t.Fatal("authenticated recovery")
	}
	must(t, o.Close())
	o = open(t, root, s.public, wall(121))
	if !permits(t, o, 121, 0) {
		t.Fatal("durable ACK")
	}
	rejected(t, o.Install(old, wall(121), 0), services.ErrClock)
}

func TestAuthorityIOErrorIsNeitherQuarantinedNorDefaulted(t *testing.T) {
	s := newSigner(t, "test")
	root := t.TempDir()
	must(t, open(t, root, s.public, wall(100)).Close())
	path := document(root, "authority")
	_ = os.Remove(path)
	must(t, os.Mkdir(path, 0700))
	_, err := OpenOwner(root, s.public, Devices{device}, 2, wall(100))
	rejected(t, err, services.ErrStorage)
	if info, err := os.Stat(path); err != nil || !info.IsDir() {
		t.Fatal("blocked path moved", err)
	}
}

func TestBlockedAuthorityKeepsItsBytesAndInvalidSchemaIsQuarantinedAfterUnlock(t *testing.T) {
	root := t.TempDir()
	store, err := license.OpenStore(root, "core-rights-v1")
	must(t, err)
	defer store.Close()
	must(t, store.Save("authority", map[string]any{"version": 2}))
	original := contents(t, document(root, "authority"))
	release := hold(t, document(root, "authority"), 0)
	_, err = Restore(store, 1_700_000_000_123)
	release()
	rejected(t, err, services.ErrStorage)
	if _, err := store.Load("authority-recovery"); err != services.ErrNotFound || string(contents(t, document(root, "authority"))) != string(original) {
		t.Fatal("an I/O failure changed state", err)
	}
	for range 2 {
		authority, err := Restore(store, 1_700_000_000_123)
		must(t, err)
		if !authority.invalidated || !authority.recoveryRequired {
			t.Fatal("default is not conservative")
		}
	}
	copies := archived(t, root, "authority-1700000000123-")
	if len(copies) != 1 || string(contents(t, copies[0])) != string(original) || storedText(t, store, "authority-recovery") != "true" {
		t.Fatal("evidence or durable guard", copies)
	}
}

func TestOnlineRecoveryReanchorsButDiskReplayAndExpiryStayDenied(t *testing.T) {
	for _, drift := range []int64{301, 86_400} {
		s := newSigner(t, "test")
		old := s.credential(t, 100, nil)
		fresh := s.credential(t, 120, []license.Capability{paid("vantare.plan.pro", 130)})
		root := t.TempDir()
		o := open(t, root, s.public, wall(100))
		must(t, o.Install(old, wall(100), 0))
		advance(t, o, photo(false), 120+drift, 20+drift)
		must(t, o.Close())
		o = open(t, root, s.public, wall(120))
		if o.boundSubject != "" {
			t.Fatal("rollback cache trusted")
		}
		rejected(t, o.Install(old, wall(120), 0), services.ErrClock)
		must(t, o.InstallOnline(fresh, wall(120), 0))
		if advance(t, o, photo(false), 120, 0).Catalog != ipc.CatalogAccessPro {
			t.Fatal("online recovery")
		}
		must(t, o.Close())
		o = open(t, root, s.public, wall(130))
		if advance(t, o, photo(false), 130, 0).Catalog != ipc.CatalogAccessFree {
			t.Fatal("expiry")
		}
		// Atrasar el reloj con el tiempo ya anclado no devuelve lo caducado.
		must(t, o.Install(fresh, wall(120), 0))
		if advance(t, o, photo(false), 120, 0).Catalog != ipc.CatalogAccessFree {
			t.Fatal("expiry undone")
		}
	}
}

func TestNewSignatureBeyondAFutureTombstoneRecoversWithinSkew(t *testing.T) {
	s := newSigner(t, "test")
	old, next, equal := s.credential(t, 100, ownerGrant(300)), s.credential(t, 201, ownerGrant(300)), s.credential(t, 200, ownerGrant(300))
	root := t.TempDir()
	o := open(t, root, s.public, wall(100))
	must(t, o.Install(old, wall(100), 0))
	advance(t, o, photo(false), 200, 100)
	must(t, o.Invalidate(wall(120), ticks(100)))
	if state, ok := o.authority.RecoveryState(wall(120)); !ok || state.Kind != ipc.AccessStateClockBehind || state.UntilMs != 200_000 {
		t.Fatal("boundary", state)
	}
	must(t, o.InstallOnline(next, wall(120), ticks(100)))
	p := advance(t, o, photo(false), 120, 102)
	if p.State.Kind != ipc.AccessStateActive || !p.Engineer {
		t.Fatalf("recovered: %+v", p)
	}
	if got := stored(t, o.store, "authority")["clock"].(map[string]any)["invalidated_after"]; got != rfc(200) {
		t.Fatal("durable boundary", got)
	}
	rejected(t, o.InstallOnline(equal, wall(120), ticks(100)), services.ErrClock)
	if o.Policy().State.Kind != ipc.AccessStateActive {
		t.Fatal("rejected candidate revoked")
	}
	must(t, o.store.Remove("binding"))
	must(t, o.Close())
	o = open(t, root, s.public, wall(120))
	missing := advance(t, o, photo(false), 120, 0)
	if missing.State.Kind != ipc.AccessStateNoCredential || missing.State.PermitsAccess() {
		t.Fatalf("without proof: %+v", missing)
	}
}

func TestServerAheadTombstoneIsPublishedInWallTime(t *testing.T) {
	s := newSigner(t, "test")
	old, next := s.credential(t, 200, nil), s.credential(t, 211, nil)
	o := open(t, t.TempDir(), s.public, wall(100))
	must(t, o.Install(old, wall(100), 0))
	must(t, o.Invalidate(wall(110), ticks(10)))
	waiting := advance(t, o, photo(false), 105, 10)
	if waiting.State.Kind != ipc.AccessStateClockBehind || waiting.State.UntilMs != 110_000 || waiting.State.PermitsAccess() {
		t.Fatalf("waiting: %+v", waiting)
	}
	if advance(t, o, photo(false), 111, 11).State.Kind == ipc.AccessStateClockBehind {
		t.Fatal("still waiting past the boundary")
	}
	must(t, o.InstallOnline(next, wall(111), ticks(11)))
	if advance(t, o, photo(false), 111, 11).State.Kind != ipc.AccessStateActive {
		t.Fatal("not recovered")
	}
	if got := stored(t, o.store, "authority")["clock"].(map[string]any)["invalidated_after"]; got != rfc(210) {
		t.Fatal("effective tombstone", got)
	}
}

func TestLogoutDuringCorrectionKeepsTheFutureTombstone(t *testing.T) {
	s := newSigner(t, "test")
	old, early, next := s.credential(t, 100, nil), s.credential(t, 120, nil), s.credential(t, 201, nil)
	root := t.TempDir()
	o := open(t, root, s.public, wall(100))
	must(t, o.Install(old, wall(100), 0))
	advance(t, o, photo(false), 200, 100)
	must(t, o.Invalidate(wall(120), ticks(100)))
	must(t, o.Close())
	o = open(t, root, s.public, wall(120))
	rejected(t, o.installUnordered(early, wall(120), 0), services.ErrDenied)
	blocked := advance(t, o, photo(false), 120, 0)
	if blocked.State.Kind != ipc.AccessStateClockBehind || blocked.State.UntilMs != 200_000 || blocked.State.PermitsAccess() ||
		!strings.Contains(blocked.State.Message(), "va atrasada") {
		t.Fatalf("diagnostic: %+v", blocked)
	}
	must(t, o.InstallOnline(next, wall(201), 0))
	rejected(t, o.Install(old, wall(201), 0), services.ErrDenied)
}

func TestOnlineRecoveryChecksSkewSignatureDeviceAndSubject(t *testing.T) {
	for _, skew := range []int64{-301, -300, 0, 300, 301} {
		s := newSigner(t, "test")
		o := open(t, t.TempDir(), s.public, wall(1000))
		err := o.InstallOnline(s.credential(t, 1000+skew, nil), wall(1000), 0)
		if (err == nil) != (skew >= -300 && skew <= 300) {
			t.Fatalf("skew %d: %v", skew, err)
		}
		if err == nil && !permits(t, o, 1000, 0) {
			t.Fatalf("skew %d: no access", skew)
		}
	}
	s := newSigner(t, "test")
	o := open(t, t.TempDir(), s.public, wall(1000))
	credential := s.credential(t, 1000, nil)
	rejected(t, o.InstallOnline(strings.Replace(credential, rfc(1000), rfc(999), 1), wall(1000), 0), services.ErrInvalidCredential)
	must(t, o.InstallOnline(credential, wall(1000), 0))
	wrong := s.credential(t, 1001, nil, func(c *license.ClaimsV1) { c.DeviceFingerprint = "wrong-device" })
	rejected(t, o.InstallOnline(wrong, wall(1001), ticks(1)), services.ErrInvalidCredential)
	other := s.credential(t, 1001, nil, func(c *license.ClaimsV1) { c.Subject = otherSubject })
	rejected(t, o.InstallOnline(other, wall(1001), ticks(1)), services.ErrDenied)
}

func TestRecoveryMarkerBlocksReplayIfRepairWasInterruptedAndCapsCopies(t *testing.T) {
	s := newSigner(t, "test")
	old := s.credential(t, 100, nil)
	root := t.TempDir()
	o := open(t, root, s.public, wall(100))
	must(t, o.Install(old, wall(100), 0))
	must(t, o.Close())
	for range 5 {
		damage(t, root, "authority")
		o = open(t, root, s.public, wall(110))
		rejected(t, o.Install(old, wall(110), 0), services.ErrDenied)
		must(t, o.store.Remove("authority"))
		must(t, o.Close())
	}
	if copies := archived(t, root, "authority-110000-"); len(copies) != 3 {
		t.Fatal("copies", copies)
	}
	o = open(t, root, s.public, wall(110))
	rejected(t, o.Install(old, wall(110), 0), services.ErrDenied)
}

func TestMissingAuthorityOrCorruptMarkerCannotRestoreTheBinding(t *testing.T) {
	for _, test := range []struct{ missing, corrupt, marker bool }{
		{true, false, false}, {false, false, true}, {false, true, true}, {true, false, true},
	} {
		s := newSigner(t, "test")
		old := s.credential(t, 100, nil)
		root := t.TempDir()
		o := open(t, root, s.public, wall(100))
		must(t, o.Install(old, wall(100), 0))
		must(t, o.Close())
		if test.missing {
			must(t, removeDocument(root, "authority"))
		}
		if test.corrupt {
			damage(t, root, "authority")
		}
		var guard, healthy []byte
		if test.marker {
			guard = damage(t, root, "authority-recovery")
		}
		if !test.missing && !test.corrupt {
			healthy = contents(t, document(root, "authority"))
		}
		for range 2 {
			o = open(t, root, s.public, wall(110))
			rejected(t, o.Install(old, wall(110), 0), services.ErrDenied)
			if o.boundSubject != "" || !advance(t, o, photo(false), 110, 0).State.NeedsRecovery() {
				t.Fatalf("%+v: restored", test)
			}
			if healthy != nil && string(contents(t, document(root, "authority"))) != string(healthy) {
				t.Fatalf("%+v: healthy authority rewritten", test)
			}
			if guard != nil && string(contents(t, document(root, "authority-recovery"))) != string(guard) {
				t.Fatalf("%+v: the only guard moved", test)
			}
			must(t, o.Close())
		}
	}
}

func TestOnlineSkewAlsoBoundsTheReanchorBranch(t *testing.T) {
	for _, skew := range []int64{-301, -300, 0, 300, 301} {
		s := newSigner(t, "test")
		root := t.TempDir()
		o := open(t, root, s.public, wall(100))
		must(t, o.Install(s.credential(t, 100, nil), wall(100), 0))
		advance(t, o, photo(false), 2000, 1900)
		must(t, o.Close())
		o = open(t, root, s.public, wall(1000))
		if !o.Policy().State.NeedsRecovery() || o.boundSubject != "" {
			t.Fatal("recovery expected")
		}
		err := o.InstallOnline(s.credential(t, 1000+skew, nil), wall(1000), 0)
		if skew >= -300 && skew <= 300 {
			must(t, err)
			p := advance(t, o, photo(false), 1000, 0)
			if !p.State.PermitsAccess() || p.State.NeedsRecovery() {
				t.Fatalf("skew %d: %+v", skew, p)
			}
		} else {
			rejected(t, err, services.ErrClock)
			if !o.Policy().State.NeedsRecovery() {
				t.Fatalf("skew %d left recovery", skew)
			}
		}
	}
}

func TestOnlineRenewalKeepsTheGameGraceWithOrWithoutAClockCorrection(t *testing.T) {
	for _, reanchor := range []bool{false, true} {
		s := newSigner(t, "test")
		old, next := s.credential(t, 100, ownerGrant(130)), s.credential(t, 120, ownerGrant(130))
		o := open(t, t.TempDir(), s.public, wall(100))
		must(t, o.Install(old, wall(100), 0))
		if !advance(t, o, photo(true), 110, 10).Engineer {
			t.Fatal("eligible game")
		}
		if reanchor {
			// Lo efectivo va 80 s por delante de la hora del servidor.
			see(t, o, photo(true), "", 110, 110, 90)
		}
		must(t, o.InstallOnline(next, wall(120), ticks(100)))
		if !see(t, o, photo(true), "", 110, 131, 111).Engineer {
			t.Fatalf("reanchor %v: la renovación en carrera quitó la gracia", reanchor)
		}
		if see(t, o, photo(true), "", 110, 3730, 3710).Engineer {
			t.Fatal("renewal extended the race grace")
		}
	}
}

func TestCachedClockRejectionDoesNotRevokeTheVerifiedBinding(t *testing.T) {
	s := newSigner(t, "test")
	current, older, fresh := s.credential(t, 105, nil), s.credential(t, 100, nil), s.credential(t, 220, nil)
	root := t.TempDir()
	o := open(t, root, s.public, wall(105))
	must(t, o.Install(current, wall(105), 0))
	before := storedText(t, o.store, "authority")
	err := o.Install(older, wall(201), ticks(96))
	rejected(t, err, services.ErrClock)
	if responseError(err, true) != ipc.Rejected || responseError(err, false) != ipc.Unavailable {
		t.Fatal("wire classification")
	}
	if storedText(t, o.store, "authority") != before {
		t.Fatal("authority disturbed")
	}
	p := advance(t, o, photo(false), 201, 96)
	if !p.State.PermitsAccess() || p.State.NeedsRecovery() || o.boundSubject != subject {
		t.Fatalf("binding lost: %+v", p)
	}
	must(t, o.Close())
	o = open(t, root, s.public, wall(202))
	if !permits(t, o, 202, 0) {
		t.Fatal("restart")
	}
	must(t, o.InstallOnline(fresh, wall(220), ticks(18)))
	if !permits(t, o, 220, 18) {
		t.Fatal("new authenticated grant")
	}
}

func TestFutureLogoutCandidateStaysRejectedUntilANewIssuance(t *testing.T) {
	s := newSigner(t, "test")
	old, fresh := s.credential(t, 100, nil), s.credential(t, 220, nil)
	root := t.TempDir()
	o := open(t, root, s.public, wall(100))
	must(t, o.Install(old, wall(100), 0))
	advance(t, o, photo(false), 200, 1)
	must(t, o.Invalidate(wall(110), ticks(2)))
	must(t, o.Close())
	o = open(t, root, s.public, wall(201))
	before := storedText(t, o.store, "authority")
	err := o.Install(old, wall(201), 0)
	rejected(t, err, services.ErrDenied)
	if responseError(err, true) != ipc.Rejected || storedText(t, o.store, "authority") != before {
		t.Fatal("tombstone")
	}
	denied := advance(t, o, photo(false), 201, 0)
	if denied.State.PermitsAccess() || denied.State.NeedsRecovery() {
		t.Fatalf("admission read: %+v", denied)
	}
	must(t, o.InstallOnline(fresh, wall(220), ticks(19)))
	if !permits(t, o, 220, 19) {
		t.Fatal("strictly newer issuance")
	}
	rejected(t, o.Install(old, wall(220), ticks(19)), services.ErrDenied)
}

func TestAccountGenerationSurvivesRenewalButNotLogoutSwitchOrRestart(t *testing.T) {
	s := newSigner(t, "test")
	a, a2 := s.credential(t, 100, nil), s.credential(t, 114, nil)
	b := s.credential(t, 112, nil, func(c *license.ClaimsV1) { c.Subject = otherSubject })
	root := t.TempDir()
	o := open(t, root, s.public, wall(110))
	generation := func() string {
		value, ok := o.AccountGeneration()
		if ok != (value != "") {
			t.Fatal("generation presence")
		}
		return string(value)
	}
	if generation() != "" {
		t.Fatal("scope without binding")
	}
	must(t, o.Install(a, wall(110), 0))
	first := generation()
	advance(t, o, photo(false), 110, 0)
	must(t, o.InstallOnline(a, wall(110), 0))
	rejected(t, o.InstallOnline(b, wall(113), ticks(3)), services.ErrDenied)
	if first == "" || generation() != first {
		t.Fatal("renewal or rejected switch changed the scope")
	}
	must(t, o.Invalidate(wall(111), ticks(1)))
	if generation() != "" {
		t.Fatal("scope after logout")
	}
	must(t, o.InstallOnline(b, wall(113), ticks(3)))
	second := generation()
	must(t, o.Invalidate(wall(113), ticks(3)))
	must(t, o.InstallOnline(a2, wall(115), ticks(5)))
	third := generation()
	if second == first || third == first || third == second || third == "" {
		t.Fatal("scope reused")
	}
	must(t, o.Close())
	o = open(t, root, s.public, wall(115))
	if generation() == third {
		t.Fatal("scope survived restart")
	}
}

func TestFailedDurableLogoutRemovesTheScopeAndReinstallGetsANewOne(t *testing.T) {
	s := newSigner(t, "test")
	root := t.TempDir()
	o := open(t, root, s.public, wall(110))
	must(t, o.Install(s.credential(t, 100, nil), wall(110), 0))
	first, _ := o.AccountGeneration()
	release := hold(t, document(root, "authority"), windows.FILE_SHARE_READ)
	rejected(t, o.Invalidate(wall(111), ticks(1)), services.ErrStorage)
	release()
	if _, ok := o.AccountGeneration(); ok || o.boundSubject != "" || o.Policy().State.PermitsAccess() {
		t.Fatal("failed ACK must deny and drop the account")
	}
	must(t, o.InstallOnline(s.credential(t, 112, nil), wall(113), ticks(3)))
	if next, ok := o.AccountGeneration(); !ok || next == first {
		t.Fatal("same scope after failed logout")
	}
}

func TestEntropyFailureAtOpenOnlyDisablesAccountObservation(t *testing.T) {
	s := newSigner(t, "test")
	root := t.TempDir()
	o := open(t, root, s.public, wall(110))
	must(t, o.Install(s.credential(t, 100, nil), wall(110), 0))
	must(t, o.Close())
	o, err := openWithGeneration(root, s.public, Devices{device}, 2, wall(110), func() (ipc.AccountGeneration, error) {
		return "", services.ErrStorage
	})
	must(t, err)
	defer o.Close()
	if _, ok := o.AccountGeneration(); ok || !permits(t, o, 110, 0) {
		t.Fatal("rights must remain without account observation")
	}
}
