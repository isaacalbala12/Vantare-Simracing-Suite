package rights

import (
	"os"
	"strings"
	"testing"

	"vantare/core/internal/domain"
	"vantare/core/internal/ipc"
	"vantare/core/internal/license"
	"vantare/core/internal/services"
)

func removeDocument(root, name string) error { return os.Remove(document(root, name)) }

func grantsFor(key string, begin int64) []license.Capability {
	switch {
	case key == "":
		return nil
	case key == "vantare.plan.pro":
		return []license.Capability{paid(key, begin+3)}
	case key == "vantare.operational.owner", key == "vantare.operational.tester", key == "vantare.operational.nightly_tester":
		return []license.Capability{paid(key, begin+10)}
	default:
		return []license.Capability{perpetual(key)}
	}
}

func TestSignedCredentialMatrixOfRightsAndModules(t *testing.T) {
	all := []bool{true, true, true, true}
	// Calendario es de toda cuenta comprobada.
	free := []bool{false, false, false, true}
	for _, test := range []struct {
		key      string
		expected []bool
		until    int64
		tester   bool
		cut      bool // the modules vanish with the paid period
	}{
		{"", free, 0, false, true},
		{"vantare.module.engineer", []bool{true, false, false, true}, 0, false, false},
		{"vantare.module.strategy", []bool{false, true, false, true}, 0, false, false},
		{"vantare.module.analysis", []bool{false, false, true, true}, 0, false, false},
		{"vantare.module.calendar", free, 0, false, false},
		{"vantare.operational.owner", all, start + 10, true, true},
		{"vantare.operational.tester", all, start + 10, true, true},
		{"vantare.operational.nightly_tester", all, start + 10, true, true},
		{"vantare.plan.pro", free, start + 3, false, true},
		{"vantare.edition.launch_v1", free, 0, false, true},
	} {
		t.Run(test.key, func(t *testing.T) {
			s := newSigner(t, "test")
			credential := s.credential(t, start-1, grantsFor(test.key, start))
			root := t.TempDir()
			o := open(t, root, s.public, wall(start))
			if advance(t, o, new(domain.DefaultSnapshot()), start, 0).State.PermitsAccess() {
				t.Fatal("access without session")
			}
			must(t, o.Install(credential, wall(start), 0))
			p := advance(t, o, photo(false), start, 0)
			if !p.State.PermitsAccess() || p.Tester != test.tester {
				t.Fatalf("current: %+v", p)
			}
			equalModules(t, p, test.expected...)
			if until := p.EffectiveUntilMS(); test.until == 0 && until != nil || test.until != 0 && !is(until, test.until) {
				t.Fatalf("deadline: %v", until)
			}
			must(t, o.Close())
			o = open(t, root, s.public, wall(start+1))
			if !permits(t, o, start+1, 0) {
				t.Fatal("cache lost")
			}
			expired := advance(t, o, photo(false), start+10, 9)
			if !expired.State.PermitsAccess() {
				t.Fatal("v1 has no envelope expiry")
			}
			want := test.expected
			if test.cut {
				want = free
			}
			equalModules(t, expired, want...)
			if o.Install(credential+"corrupt", wall(start+11), ticks(10)) == nil {
				t.Fatal("corrupt credential accepted")
			}
			kept := o.Policy()
			if !kept.State.PermitsAccess() {
				t.Fatal("a rejected input revoked access")
			}
			equalModules(t, kept, modules(expired)...)
		})
	}
}

func TestFoundersAloneEnablesEveryModuleOfflineUntilRevoked(t *testing.T) {
	s := newSigner(t, "test")
	root := t.TempDir()
	o := open(t, root, s.public, wall(start))
	must(t, o.Install(s.credential(t, start-1, grantsFor("vantare.plan.founders", start)), wall(start), 0))
	must(t, o.Close())
	o = open(t, root, s.public, wall(start+86400))
	p := advance(t, o, photo(false), start+86400, 0)
	if p.Catalog != ipc.CatalogAccessFounders || !p.Catalog.AllowsWidget("future-widget") || p.Tester {
		t.Fatalf("Founders: %+v", p)
	}
	equalModules(t, p, true, true, true, true)
	must(t, o.Invalidate(wall(start+86401), ticks(1)))
	p = advance(t, o, photo(false), start+86401, 1)
	if p.Catalog != ipc.CatalogAccessFree {
		t.Fatalf("revoked: %+v", p)
	}
	equalModules(t, p, false, false, false, false)
}

func TestLaunchV1KeepsItsCutOfflineAndAtProExpiry(t *testing.T) {
	s := newSigner(t, "test")
	var caps []license.Capability
	for _, key := range []string{"vantare.edition.launch_v1", "vantare.module.calendar", "vantare.module.engineer",
		"vantare.module.strategy", "vantare.operational.tester", "vantare.plan.pro"} {
		caps = append(caps, grantsFor(key, start)...)
	}
	root := t.TempDir()
	o := open(t, root, s.public, wall(start))
	must(t, o.Install(s.credential(t, start-1, caps), wall(start), 0))
	pro := advance(t, o, photo(false), start, 0)
	if pro.Catalog != ipc.CatalogAccessPro || !pro.Engineer || !pro.Strategy || !is(pro.EffectiveUntilMS(), start+3) {
		t.Fatalf("Pro: %+v", pro)
	}
	must(t, o.Close())
	o = open(t, root, s.public, wall(start+3))
	launch := advance(t, o, photo(false), start+3, 0)
	if !launch.State.PermitsAccess() || !launch.Tester || !launch.Calendar || launch.Engineer || launch.Strategy ||
		launch.Catalog != ipc.CatalogAccessLaunchV1 ||
		!launch.Catalog.AllowsWidget("relative") || launch.Catalog.AllowsWidget("radar") {
		t.Fatalf("Launch: %+v", launch)
	}
	later := advance(t, o, photo(false), start+10, 7)
	if later.Tester || later.Catalog != ipc.CatalogAccessLaunchV1 {
		t.Fatalf("tester expired: %+v", later)
	}
	must(t, o.Invalidate(wall(start+11), ticks(8)))
	if permits(t, o, start+11, 8) {
		t.Fatal("revoked access survived")
	}
}

func TestCachedCredentialKeepsAccessForDaysWithoutServer(t *testing.T) {
	for _, key := range []string{"", "vantare.module.strategy"} {
		s := newSigner(t, "test")
		root := t.TempDir()
		o := open(t, root, s.public, wall(start))
		must(t, o.Install(s.credential(t, start-1, grantsFor(key, start)), wall(start), 0))
		must(t, o.Close())
		o = open(t, root, s.public, wall(start))
		for _, seconds := range []int64{2 * 3600, 3 * 3600, 3*86400 - 1, 3 * 86400} {
			p := advance(t, o, photo(false), start+seconds, seconds)
			if !p.State.PermitsAccess() {
				t.Fatalf("offline %d: %+v", seconds, p)
			}
			equalModules(t, p, false, key != "", false, true)
		}
	}
}

func TestLocalDeviceIgnoresACorruptRetiredInstallationStore(t *testing.T) {
	expected, err := license.LegacyFingerprint()
	must(t, err)
	root := t.TempDir()
	retired, err := license.OpenStore(root, "core-installation-v1")
	must(t, err)
	must(t, retired.Save("installation", "retired"))
	must(t, retired.Close())
	s := newSigner(t, "test")
	o := openFixtureOwner(t, root, s.public, expected, wall(110))
	credential := s.credential(t, 100, nil, func(c *license.ClaimsV1) { c.DeviceFingerprint = expected })
	must(t, o.Install(credential, wall(110), 0))
	if !permits(t, o, 110, 0) {
		t.Fatal("v1 depends on the retired store")
	}
}

// Every restart shares one root; each row states what one event leaves behind.
func TestStateEventPolicyMatrix(t *testing.T) {
	const (
		free = ipc.CatalogAccessFree
		pro  = ipc.CatalogAccessPro
	)
	for _, test := range []struct {
		name              string
		err               error
		overlays, modules bool
		catalog           ipc.CatalogAccess
		recovery          bool
		deadline          int64
	}{
		{"missing", nil, false, false, free, false, 0},
		{"install", nil, true, true, pro, false, 20},
		{"expiry", nil, true, false, free, false, 0},
		{"grace", nil, true, true, pro, false, 3620},
		{"grace end", nil, true, false, free, false, 0},
		{"pause", nil, true, true, pro, false, 3620},
		{"stale", nil, true, true, pro, false, 3620},
		{"leave", nil, true, false, free, false, 0},
		{"rollback", services.ErrClock, false, false, free, true, 0},
		{"online reanchor", nil, true, true, pro, false, 20},
		{"invalidate", nil, false, false, free, false, 0},
		{"tombstone equal", services.ErrDenied, false, false, free, false, 0},
		{"tombstone older", services.ErrDenied, false, false, free, false, 0},
		{"tombstone newer", nil, true, true, pro, false, 20},
		{"future tombstone", nil, false, false, free, true, 0},
		{"future tombstone online", nil, true, true, pro, false, 20},
		{"damaged authority", services.ErrDenied, false, false, free, true, 0},
		{"damaged marker", services.ErrDenied, false, false, free, true, 0},
		{"damaged online", nil, true, true, pro, false, 20},
		{"ahead 300", nil, true, true, pro, false, 320},
		{"ahead 301", services.ErrClock, false, false, free, false, 0},
		{"older issuance", services.ErrClock, true, true, pro, false, 20},
	} {
		t.Run(test.name, func(t *testing.T) {
			s := newSigner(t, "test")
			expiry := start + 20
			if strings.HasPrefix(test.name, "ahead") {
				expiry = start + 620
			}
			sign := func(issued int64) string {
				return s.credential(t, issued, ownerGrant(expiry))
			}
			issued, fresh := start-10, start+1
			switch test.name {
			case "tombstone equal":
				fresh = start
			case "tombstone older":
				fresh = start - 1
			case "ahead 300":
				issued = start + 300
			case "ahead 301":
				issued = start + 301
			}
			root := t.TempDir()
			o := open(t, root, s.public, wall(start))
			initial := sign(issued)
			at, tick := start, int64(0)
			snapshot := photo(false)
			var err error
			restart := func(now int64) {
				must(t, o.Close())
				o = open(t, root, s.public, wall(now))
			}
			switch test.name {
			case "missing":
			case "ahead 300", "ahead 301":
				err = o.Install(initial, wall(start), 0)
			default:
				must(t, o.Install(initial, wall(start), 0))
				switch test.name {
				case "install":
				case "expiry":
					at, tick = start+20, 20
				case "grace", "grace end", "pause", "stale", "leave":
					advance(t, o, photo(true), start+5, 5)
					at = start + 21
					if test.name == "grace end" {
						at = start + 3620
					}
					tick = at - start
					snapshot = photo(test.name != "leave")
					if test.name == "pause" {
						snapshot.State.SourceState = domain.SourceStatePaused
					}
					if test.name == "stale" {
						snapshot.State.SourceState = domain.SourceStateStale
					}
				case "rollback":
					// Más que clockSkew frente a lo guardado, al arrancar.
					advance(t, o, snapshot, start+1000, 1000)
					restart(start)
					err = o.Install(initial, wall(start), 0)
				case "online reanchor":
					advance(t, o, snapshot, start+1000, 1)
					at, tick = start+1, 2
					err = o.InstallOnline(sign(fresh), wall(at), ticks(tick))
				case "invalidate", "tombstone equal", "tombstone older", "tombstone newer":
					must(t, o.Invalidate(wall(start), 0))
					if test.name != "invalidate" {
						at, tick = start+1, 1
						if test.name == "tombstone newer" {
							err = o.InstallOnline(sign(fresh), wall(at), ticks(tick))
						} else { // pedida sin saber si fue antes de cerrar sesión
							err = o.installUnordered(sign(fresh), wall(at), ticks(tick))
						}
					}
				case "future tombstone", "future tombstone online":
					advance(t, o, snapshot, start+1000, 1000)
					must(t, o.Invalidate(wall(start+1), ticks(1000)))
					at = start + 1
					restart(at)
					if test.name == "future tombstone online" {
						err = o.InstallOnline(sign(fresh), wall(at), 0)
					}
				case "damaged authority", "damaged marker", "damaged online":
					must(t, o.Close())
					name := "authority"
					if test.name == "damaged marker" {
						name = "authority-recovery"
					}
					data := damage(t, root, name)
					at = start + 1
					o = open(t, root, s.public, wall(at))
					if test.name == "damaged marker" {
						restart(at)
						if string(contents(t, document(root, name))) != string(data) {
							t.Fatal("unreadable guard rewritten")
						}
					}
					if test.name == "damaged online" {
						err = o.InstallOnline(sign(fresh), wall(at), 0)
					} else {
						err = o.Install(initial, wall(at), 0)
					}
				case "older issuance":
					must(t, o.Install(sign(fresh), wall(start+1), ticks(1)))
					at, tick = start+2, 2
					err = o.Install(initial, wall(at), ticks(tick))
				}
			}
			rejected(t, err, test.err)
			p, advanceErr := o.AdvanceObservedSession(snapshot, "", wall(at), wall(at), ticks(tick))
			if advanceErr != nil {
				p = o.Policy()
			}
			state := ipc.AccessState{Kind: ipc.AccessStateActive}
			switch test.name {
			case "missing", "ahead 301":
				state.Kind = ipc.AccessStateNoCredential
			case "grace", "pause", "stale":
				state.Kind = ipc.AccessStateGrace
			case "rollback", "damaged authority", "damaged marker":
				state.Kind = ipc.AccessStateRecoveryRequired
			case "invalidate", "tombstone equal", "tombstone older":
				state.Kind = ipc.AccessStateRevoked
			case "future tombstone":
				state = ipc.AccessState{Kind: ipc.AccessStateClockBehind, UntilMs: millisAt(start + 1000)}
			}
			hasError := test.name == "invalidate" ||
				test.name == "tombstone equal" || test.name == "tombstone older"
			if p.State != state || p.State.PermitsAccess() != test.overlays || p.Catalog != test.catalog ||
				p.State.NeedsRecovery() != test.recovery || (p.Error != nil) != hasError {
				t.Fatalf("policy: %+v", p)
			}
			// Calendario sigue a la cuenta, no al plan.
			equalModules(t, p, test.modules, test.modules, test.modules, test.overlays)
			if p.Tester != test.modules {
				t.Fatalf("tester: %+v", p)
			}
			until := p.EffectiveUntilMS()
			if test.deadline == 0 && until != nil || test.deadline != 0 && !is(until, start+test.deadline) {
				t.Fatalf("deadline: %v", until)
			}
		})
	}
}
