package rights

import (
	"encoding/json"
	"math"
	"slices"
	"testing"
	"time"

	"vantare/core/internal/ipc"
	"vantare/core/internal/license"
	"vantare/core/internal/services"
)

// proof verifies a credential signed for this test, as the Owner would.
type proof struct {
	signer
	verifier *Verifier
}

func newProof(t *testing.T) proof {
	t.Helper()
	s := newSigner(t, "test")
	verifier, err := PublicKeys(s.public)
	must(t, err)
	return proof{s, verifier}
}

func (p proof) of(t *testing.T, text string) *Verified {
	t.Helper()
	credential, err := p.verifier.DecodeCached(text)
	must(t, err)
	verified, err := p.verifier.V1(&credential, subject, device)
	must(t, err)
	return verified
}

func (p proof) pro(t *testing.T, issued, expiry time.Time) *Verified {
	t.Helper()
	return p.of(t, p.credential(t, issued.Unix(), []license.Capability{{Key: "vantare.plan.pro", PaidThrough: expiry.Format(time.RFC3339Nano)}}))
}

func at(t *testing.T, text string) time.Time {
	t.Helper()
	value, err := date(text)
	must(t, err)
	return value
}

func newStore(t *testing.T) *license.Store {
	t.Helper()
	store, err := license.OpenStore(t.TempDir(), "authority-test")
	must(t, err)
	t.Cleanup(func() { _ = store.Close() })
	return store
}

func restored(t *testing.T, store *license.Store) *Authority {
	t.Helper()
	a, err := Restore(store, 1_700_000_000_123)
	must(t, err)
	return a
}

// count returns how many rights are current, failing on any error.
func count(t *testing.T, a *Authority, wall time.Time, tick time.Duration) int {
	t.Helper()
	rights, err := a.Rights(wall, tick)
	must(t, err)
	return len(rights)
}

func enter(t *testing.T, a *Authority, session uint64, identity *SessionIdentity, when time.Time, tick time.Duration) {
	t.Helper()
	must(t, a.EnterGameIdentified(session, identity, when, when, tick))
}

func TestExactHourOnlyForAnExistingGameAcrossRestartAndLogout(t *testing.T) {
	p, store := newProof(t), newStore(t)
	issued, expiry := at(t, "2026-09-30T10:00:00Z"), at(t, "2026-09-30T11:00:00Z")
	entered, last := at(t, "2026-09-30T10:30:00Z"), at(t, "2026-09-30T11:59:59Z")
	identity := &SessionIdentity{"test-simulator", "test-track", "race", "test-session-start"}
	a := restored(t, store)
	must(t, a.Install(p.pro(t, issued, expiry), issued, 0))
	enter(t, a, 7, identity, entered, 30*time.Minute)
	if count(t, a, last, ticks(7199)) != 1 {
		t.Fatal("grace hour")
	}
	must(t, a.Persist(store))
	a = restored(t, store)
	must(t, a.Install(p.pro(t, issued, expiry), last, 0))
	if count(t, a, last, 0) != 0 {
		t.Fatal("grace without a confirmed game")
	}
	enter(t, a, 1, identity, last, 0)
	if count(t, a, last, 0) != 1 || count(t, a, last.Add(time.Second), ticks(1)) != 0 {
		t.Fatal("exact end")
	}
	if count(t, a, last, ticks(2)) != 0 {
		t.Fatal("a clock step back revived the grace")
	}
	a.Invalidate(last.Add(time.Second), ticks(1))
	must(t, a.Persist(store))
	a = restored(t, store)
	rejected(t, a.Install(p.pro(t, issued, expiry), last.Add(time.Second), 0), services.ErrDenied)
}

func TestNoGraceOutsideAGameOrForAnExpiredEntry(t *testing.T) {
	p, store := newProof(t), newStore(t)
	expiry := at(t, "2026-09-30T11:00:00Z")
	a := restored(t, store)
	must(t, a.Install(p.pro(t, expiry.Add(-time.Hour), expiry), expiry, 0))
	if count(t, a, expiry, 0) != 0 {
		t.Fatal("outside a game")
	}
	enter(t, a, 2, nil, expiry, 0)
	if count(t, a, expiry, 0) != 0 {
		t.Fatal("expired at entry")
	}
}

func TestRecycledSessionIDCannotConfirmGraceAfterRestart(t *testing.T) {
	p, store := newProof(t), newStore(t)
	expiry := at(t, "2026-09-30T11:00:00Z")
	entered, resumed := expiry.Add(-30*time.Minute), expiry.Add(30*time.Minute)
	a := restored(t, store)
	must(t, a.Install(p.pro(t, expiry.Add(-time.Hour), expiry), entered, 0))
	enter(t, a, 7, nil, entered, 0)
	_, err := a.Rights(resumed, time.Hour)
	must(t, a.Persist(store))
	must(t, err)
	a = restored(t, store)
	must(t, a.Install(p.pro(t, expiry.Add(-time.Hour), expiry), resumed, 0))
	enter(t, a, 7, nil, resumed, 0)
	if count(t, a, resumed, 0) != 0 {
		t.Fatal("recycled ID restored grace")
	}
}

func TestEnterGameRejections(t *testing.T) {
	p := newProof(t)
	issued := at(t, "2026-09-30T10:00:00Z")
	fresh := func() *Authority {
		a := restored(t, newStore(t))
		must(t, a.Install(p.pro(t, issued, issued.Add(time.Hour)), issued, 0))
		return a
	}
	good := SessionIdentity{"lmu", "Spa", "race", "start"}
	for name, identity := range map[string]SessionIdentity{
		"sin simulador": {" ", "Spa", "race", "start"}, "sin circuito": {"lmu", "", "race", "start"},
		"sin tipo": {"lmu", "Spa", "\t", "start"}, "sin marca": {"lmu", "Spa", "race", ""},
		"marca enorme": {"lmu", "Spa", "race", string(make([]byte, 513))},
	} {
		if err := fresh().EnterGameIdentified(1, &identity, issued, issued, 0); err != services.ErrProtocol {
			t.Errorf("%s: %v", name, err)
		}
	}
	rejected(t, fresh().EnterGameIdentified(1, &good, issued.Add(time.Second), issued, 0), services.ErrClock)
	a := fresh()
	enter(t, a, 1, &good, issued, 0)
	rejected(t, a.EnterGameIdentified(2, &good, issued, issued, 0), services.ErrConflict)
	rejected(t, a.EnterGameIdentified(1, nil, issued, issued, 0), services.ErrConflict)
	a.Invalidate(issued, 0)
	rejected(t, a.EnterGameIdentified(1, &good, issued, issued, 0), services.ErrDenied)
	// A first start has nothing to trust: invalidated until a signed install.
	empty := restored(t, newStore(t))
	if count(t, empty, issued, 0) != 0 || empty.CredentialCurrent() {
		t.Fatal("rights without any credential")
	}
	rejected(t, empty.EnterGameIdentified(1, &good, issued, issued, 0), services.ErrDenied)
}

func TestPaidPeriodSurvivesSeventeenOfflineDaysUntilItsExactEnd(t *testing.T) {
	p, store := newProof(t), newStore(t)
	cancelled := at(t, "2026-09-30T10:00:00Z")
	expiry := at(t, "2026-10-17T10:00:00Z")
	a := restored(t, store)
	must(t, a.Install(p.pro(t, cancelled, expiry), cancelled, 0))
	must(t, a.Persist(store))
	a = restored(t, store)
	must(t, a.Install(p.pro(t, cancelled, expiry), cancelled, 0))
	for _, step := range []struct {
		seconds int64
		rights  int
	}{{3 * 3600, 1}, {3 * 86400, 1}, {17*86400 - 1, 1}, {17 * 86400, 0}, {17*86400 + 1, 0}} {
		if count(t, a, cancelled.Add(ticks(step.seconds)), ticks(step.seconds)) != step.rights || !a.CredentialCurrent() {
			t.Fatalf("offline %d", step.seconds)
		}
	}
}

func TestForwardDriftIsAcceptedAndRollbackIsNot(t *testing.T) {
	p, store := newProof(t), newStore(t)
	begin, expiry := at(t, "2026-09-30T10:30:00Z"), at(t, "2026-09-30T11:00:00Z")
	a := restored(t, store)
	must(t, a.Install(p.pro(t, at(t, "2026-09-30T10:00:00Z"), expiry), begin, 0))
	wall := begin.Add(999 * time.Millisecond)
	enter(t, a, 7, nil, wall, ticks(1))
	if count(t, a, wall, ticks(1)) != 1 || count(t, a, wall.Add(time.Microsecond), ticks(1)+time.Microsecond) != 1 {
		t.Fatal("same or later observation")
	}
	if count(t, a, wall.Add(-time.Microsecond), ticks(1)+2*time.Microsecond) != 1 {
		t.Fatal("a clock step back ended access")
	}
	anchored := restored(t, newStore(t))
	must(t, anchored.Install(p.pro(t, at(t, "2026-09-30T10:00:00Z"), expiry), begin, ticks(5)))
	_, err := anchored.Rights(wall, ticks(4))
	rejected(t, err, services.ErrClock) // the monotonic tick cannot go back either
	a.LeaveGame()
	if count(t, a, begin.Add(ticks(1799)), 30*time.Minute) != 0 {
		t.Fatal("drift extended the deadline")
	}
	must(t, a.Persist(store))
	rejected(t, restored(t, store).Install(p.pro(t, at(t, "2026-09-30T10:00:00Z"), expiry), begin, 0), services.ErrClock)
}

// Go compares monotonic readings when both times have one: a wall clock set back
// while the core runs would go unnoticed if any of them kept it.
func TestObservedWallTimeCarriesNoMonotonicReading(t *testing.T) {
	if now := WallNow(); now != now.Round(0) {
		t.Fatal("WallNow keeps the monotonic reading")
	}
	a := restored(t, newStore(t))
	_, _ = a.Rights(time.Now(), 0)
	for _, mark := range []*time.Time{a.clock.LastWall, a.clock.LastSeen} {
		if mark == nil || *mark != mark.Round(0) {
			t.Fatal("authority kept the monotonic reading")
		}
	}
}

func TestSignedFutureIssuanceIsBoundedAndNeverExtendsThePaidDeadline(t *testing.T) {
	p := newProof(t)
	issued, expiry := at(t, "2026-09-30T10:00:00Z"), at(t, "2026-09-30T10:01:00Z")
	for _, skew := range []int64{32, 300, 301} {
		store, wall := newStore(t), issued.Add(-ticks(skew))
		a := restored(t, store)
		err := a.Install(p.pro(t, issued, expiry), wall, 0)
		if skew == 301 {
			rejected(t, err, services.ErrClock)
			if a.CredentialCurrent() {
				t.Fatal("rejected issuance installed")
			}
			continue
		}
		must(t, err)
		if end := a.NextDeadline([]string{"vantare.plan.pro"}); end == nil || !end.Equal(wall.Add(time.Minute)) {
			t.Fatal("deadline", end)
		}
		must(t, a.Persist(store))
		a = restored(t, store)
		must(t, a.Install(p.pro(t, issued, expiry), wall.Add(time.Second), 0))
		if count(t, a, wall.Add(ticks(59)), ticks(58)) != 1 || count(t, a, wall.Add(ticks(60)), ticks(59)) != 0 {
			t.Fatal("real expiry", skew)
		}
		if count(t, a, wall.Add(ticks(59)), time.Minute) != 0 {
			t.Fatal("a clock step back revived the right", skew)
		}
	}
}

func TestSuccessiveIssuancesCannotExceedTheAccumulatedClockLimit(t *testing.T) {
	p := newProof(t)
	issued, expiry := at(t, "2026-09-30T10:00:00Z"), at(t, "2026-09-30T11:00:00Z")
	wall := issued.Add(-ticks(200))
	for _, additional := range []int64{100, 101} {
		a := restored(t, newStore(t))
		must(t, a.Install(p.pro(t, issued, expiry), wall, 0))
		before := *a.NextDeadline([]string{"vantare.plan.pro"})
		err := a.Install(p.pro(t, issued.Add(ticks(additional)), expiry), wall, 0)
		if additional == 100 {
			must(t, err)
		} else {
			rejected(t, err, services.ErrClock)
		}
		if a.NextDeadline([]string{"vantare.plan.pro"}).After(before) {
			t.Fatal("the paid deadline grew", additional)
		}
	}
}

func TestOutOfRangeSavedClockIsQuarantinedAndAllowsAFreshLogin(t *testing.T) {
	p := newProof(t)
	issued, expiry := at(t, "2026-09-30T10:00:00Z"), at(t, "2026-09-30T11:00:00Z")
	for _, forward := range []int64{-1, 300_001, math.MinInt64, math.MaxInt64} {
		root := t.TempDir()
		store, err := license.OpenStore(root, "core-rights-v1")
		must(t, err)
		must(t, store.Save("authority", map[string]any{"version": 1, "clock": map[string]any{
			"last_seen": nil, "latest_issued": nil, "invalidated_after": nil, "last_wall": nil, "forward_millis": forward},
			"game": nil, "invalidated": false}))
		a := restored(t, store)
		if a.CredentialCurrent() || count(t, a, issued, 0) != 0 {
			t.Fatal("invalid clock accepted", forward)
		}
		if stored(t, store, "authority")["invalidated"] != true || storedText(t, store, "authority-recovery") != "true" ||
			len(archived(t, root, "authority-1700000000123-")) != 1 {
			t.Fatal("denied state not durable", forward)
		}
		a = restored(t, store)
		rejected(t, a.Install(p.pro(t, issued, expiry), issued, 0), services.ErrDenied)
		must(t, a.InstallOnline(p.pro(t, issued, expiry), issued, 0))
		if !a.CredentialCurrent() {
			t.Fatal("fresh login", forward)
		}
		must(t, store.Close())
	}
}

// Anything serde rejects in the saved authority leaves recovery, never rights.
func TestMalformedSavedAuthorityIsNeverTrusted(t *testing.T) {
	const clock = `"clock":{"last_seen":null,"latest_issued":null,"invalidated_after":null}`
	const game = `"session":1,"identity":null,"subject":"s","device":"d","eligible":[],"entered_at":"2026-09-30T10:00:00Z"`
	for name, text := range map[string]string{
		"campo desconocido":    `{"version":1,` + clock + `,"game":null,"invalidated":false,"extra":1}`,
		"campo repetido":       `{"version":1,"version":1,` + clock + `,"game":null,"invalidated":false}`,
		"sin invalidated":      `{"version":1,` + clock + `,"game":null}`,
		"sin reloj":            `{"version":1,"game":null,"invalidated":false}`,
		"version nueva":        `{"version":2,` + clock + `,"game":null,"invalidated":false}`,
		"fecha mala":           `{"version":1,"clock":{"last_seen":"ayer","latest_issued":null,"invalidated_after":null},"game":null,"invalidated":false}`,
		"margen de tres datos": `{"version":1,` + clock + `,"game":{` + game + `,"deadlines":[["k","2026-09-30T10:00:00Z",1]]},"invalidated":false}`,
		"margen de un dato":    `{"version":1,` + clock + `,"game":{` + game + `,"deadlines":[["k"]]},"invalidated":false}`,
		"clave de margen nula": `{"version":1,` + clock + `,"game":{` + game + `,"deadlines":[[null,"2026-09-30T10:00:00Z"]]},"invalidated":false}`,
		"partida sin derechos": `{"version":1,` + clock + `,"game":{"session":1},"invalidated":false}`,
	} {
		store := newStore(t)
		must(t, store.Save("authority", json.RawMessage(text)))
		a := restored(t, store)
		if !a.invalidated || !a.recoveryRequired || a.game != nil {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestLogoutTombstoneSurvivesForwardAdjustmentAndColdRestore(t *testing.T) {
	p, store := newProof(t), newStore(t)
	issued, expiry := at(t, "2026-09-30T10:00:00Z"), at(t, "2026-09-30T11:00:00Z")
	wall := issued.Add(-ticks(32))
	a := restored(t, store)
	must(t, a.Install(p.pro(t, issued, expiry), wall, 0))
	a.Invalidate(wall.Add(time.Second), ticks(1))
	must(t, a.Persist(store))
	a = restored(t, store)
	rejected(t, a.Install(p.pro(t, issued, expiry), wall.Add(ticks(2)), 0), services.ErrDenied)
	if a.CredentialCurrent() || count(t, a, wall.Add(ticks(2)), 0) != 0 {
		t.Fatal("rights after logout")
	}
	must(t, a.Install(p.pro(t, issued.Add(ticks(3)), expiry), wall.Add(ticks(3)), ticks(1)))
	if !a.CredentialCurrent() {
		t.Fatal("new issuance after logout")
	}
}

func TestFoundersAndModuleGrantShapes(t *testing.T) {
	founder := perpetual("vantare.plan.founders")
	for _, test := range []struct {
		grant license.Capability
		valid bool
	}{
		{founder, true},
		{license.Capability{Key: founder.Key, PaidThrough: "2027-09-30T11:00:00Z"}, false},
		{license.Capability{Key: founder.Key, Perpetual: true, ScopeVersion: "launch_v1"}, false},
		{license.Capability{Key: founder.Key, Perpetual: true, PaidThrough: "2027-09-30T11:00:00Z"}, false},
	} {
		got, err := grants([]license.Capability{test.grant})
		if (err == nil) != test.valid || test.valid && (len(got) != 1 || got[0].ExpiresAt != nil) {
			t.Errorf("%+v: %v", test.grant, err)
		}
	}
	nightly := perpetual("vantare.channel.nightly")
	if _, err := grants([]license.Capability{nightly}); err == nil {
		t.Error("perpetual nightly without Founder")
	}
	if got, err := grants([]license.Capability{nightly, founder}); err != nil || len(got) != 2 {
		t.Error("Founder nightly", err)
	}
	for _, key := range []string{"vantare.module.analysis", "vantare.module.calendar", "vantare.module.engineer", "vantare.module.strategy"} {
		good := perpetual(key)
		if _, err := grants([]license.Capability{good}); err != nil {
			t.Error(key, err)
		}
		temporary, dated, scoped := good, good, good
		temporary.Perpetual = false
		dated.PaidThrough = "2026-10-05T00:00:00Z"
		scoped.ScopeVersion = "launch_v1"
		for _, bad := range []license.Capability{temporary, dated, scoped} {
			if _, err := grants([]license.Capability{bad}); err == nil {
				t.Errorf("%+v accepted", bad)
			}
		}
	}
}

func TestCatalogFromVerifiedRights(t *testing.T) {
	founders := Access([]string{"vantare.plan.founders"})
	if founders != ipc.CatalogAccessFounders || !founders.AllowsWidget("widget-not-yet-published") || !founders.AllowsModule("vantare.module.future") {
		t.Fatal("Founders")
	}
	for _, test := range []struct {
		keys []string
		want ipc.CatalogAccess
	}{
		{nil, ipc.CatalogAccessFree},
		{[]string{"vantare.channel.testers"}, ipc.CatalogAccessFree},
		{[]string{"vantare.edition.launch_v1"}, ipc.CatalogAccessLaunchV1},
		{[]string{"vantare.edition.launch_v1", "vantare.operational.tester"}, ipc.CatalogAccessLaunchV1},
		{[]string{"vantare.edition.launch_v1", "vantare.operational.nightly_tester"}, ipc.CatalogAccessLaunchV1},
		{[]string{"vantare.edition.launch_v1", "vantare.channel.nightly"}, ipc.CatalogAccessLaunchV1},
		{[]string{"vantare.edition.launch_v1", "vantare.plan.pro"}, ipc.CatalogAccessPro},
		{[]string{"vantare.edition.launch_v1", "vantare.operational.owner"}, ipc.CatalogAccessPro},
		{[]string{"vantare.operational.tester"}, ipc.CatalogAccessPro},
	} {
		if got := Access(slices.Clone(test.keys)); got != test.want {
			t.Errorf("%v: %s", test.keys, got)
		}
	}
}
