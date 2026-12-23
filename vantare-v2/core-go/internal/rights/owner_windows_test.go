package rights

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"vantare/core/internal/domain"
	"vantare/core/internal/ipc"
	"vantare/core/internal/license"
	"vantare/core/internal/services"
)

func openFixtureOwner(t *testing.T, root, keys, device string, now time.Time) *Owner {
	t.Helper()
	owner, err := OpenOwner(root, keys, Devices{device}, 17, now)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = owner.Close() })
	return owner
}

func fixturePhoto(live bool) *domain.Snapshot {
	s := domain.DefaultSnapshot()
	if live {
		s.Origin.Source.Simulator = "lmu"
		s.State.SourceState = domain.SourceStateLive
		s.State.Session.ID = 47
		s.State.Session.TrackName = domain.Reliable("Spa")
		s.State.Session.Kind = domain.Reliable(domain.SessionKind{Tag: domain.SessionKindRace})
	}
	return &s
}

func fixturePolicy(t *testing.T, owner *Owner, live bool, identity string, entered, now time.Time, tick time.Duration) ipc.Policy {
	t.Helper()
	policy, err := owner.AdvanceObservedSession(fixturePhoto(live), identity, entered, now, tick)
	if err != nil {
		t.Fatal(err)
	}
	return policy
}

func TestRustRecoveryFixtureKeepsTheOriginalOfflineDeadline(t *testing.T) {
	fixture, initial, keys := loadFixture(t)
	root := t.TempDir()
	issued, _ := date(initial.Claims.IssuedAt)
	o := openFixtureOwner(t, root, keys, initial.Claims.DeviceFingerprint, issued)
	if err := o.Install(string(fixture.Initial), issued, 0); err != nil {
		t.Fatal(err)
	}
	renewedAt := issued.Add(24 * time.Hour)
	for range 2 {
		if err := o.Install(string(fixture.Renewed), renewedAt, 24*time.Hour); err != nil {
			t.Fatal(err)
		}
	}
	_ = o.Close()
	before := fixture.Deadline.Add(-time.Second)
	o = openFixtureOwner(t, root, keys, initial.Claims.DeviceFingerprint, before)
	p := fixturePolicy(t, o, false, "", before, before, 0)
	if p.Catalog != ipc.CatalogAccessPro || p.SignedUntilMs == nil || *p.SignedUntilMs != uint64(fixture.Deadline.UnixMilli()) {
		t.Fatalf("paid period lost before the original expiry: %+v", p)
	}
	for _, seconds := range []time.Duration{0, time.Second} {
		at := fixture.Deadline.Add(seconds)
		p = fixturePolicy(t, o, false, "", at, at, at.Sub(before))
		if p.Catalog != ipc.CatalogAccessFree || p.SignedUntilMs != nil || p.GraceUntilMs != nil {
			t.Fatalf("expired paid rights survived: %+v", p)
		}
	}
}

func TestGraceRequiresAConfirmedLiveEntryAndEndsAtTheExactHour(t *testing.T) {
	f, c, keys := loadFixture(t)
	issued, _ := date(c.Claims.IssuedAt)
	before := f.Deadline.Add(-time.Minute)
	after := f.Deadline.Add(time.Minute)
	for _, test := range []struct {
		name      string
		reopenID  string
		hadEntry  bool
		wantGrace bool
	}{
		{"misma carrera", "stable", true, true},
		{"carrera distinta", "changed", true, false},
		{"ID local reciclado", "", true, false},
		{"primera entrada caducada", "stable", false, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()
			o := openFixtureOwner(t, root, keys, c.Claims.DeviceFingerprint, issued)
			if err := o.Install(string(f.Initial), issued, 0); err != nil {
				t.Fatal(err)
			}
			fixturePolicy(t, o, test.hadEntry, "stable", before, before, before.Sub(issued))
			_ = o.Close()
			o = openFixtureOwner(t, root, keys, c.Claims.DeviceFingerprint, after)
			p := fixturePolicy(t, o, true, test.reopenID, after, after, 0)
			if (p.State.Kind == ipc.AccessStateGrace) != test.wantGrace || (p.Catalog == ipc.CatalogAccessPro) != test.wantGrace {
				t.Fatalf("grace: %+v", p)
			}
			if test.wantGrace {
				end := f.Deadline.Add(time.Hour)
				if p.GraceUntilMs == nil || *p.GraceUntilMs != uint64(end.UnixMilli()) {
					t.Fatalf("wrong grace deadline: %+v", p)
				}
				p = fixturePolicy(t, o, true, test.reopenID, after, end, end.Sub(after))
				if p.Catalog != ipc.CatalogAccessFree || p.GraceUntilMs != nil {
					t.Fatalf("paid access after the exact hour: %+v", p)
				}
			}
		})
	}
}

func TestRenewalRejectionPreservesTheVerifiedBinding(t *testing.T) {
	_, c, _ := loadFixture(t)
	keys, sign := syntheticSigner(t, c)
	root := t.TempDir()
	issued, _ := date(c.Claims.IssuedAt)
	o := openFixtureOwner(t, root, keys, c.Claims.DeviceFingerprint, issued)
	good := sign(c)
	if err := o.Install(good, issued, 0); err != nil {
		t.Fatal(err)
	}
	generation, ok := o.AccountGeneration()
	if !ok {
		t.Fatal("account generation absent")
	}
	for _, test := range []struct {
		name     string
		change   func(*license.CredentialV1)
		expected error
	}{
		{"otra cuenta firmada", func(c *license.CredentialV1) { c.Claims.Subject = "550e8400-e29b-41d4-a716-446655440001" }, services.ErrDenied},
		{"otro equipo firmado", func(c *license.CredentialV1) { c.Claims.DeviceFingerprint = strings.Repeat("b", 64) }, services.ErrInvalidCredential},
		{"emisión anterior", func(c *license.CredentialV1) { c.Claims.IssuedAt = issued.Add(-time.Second).Format(time.RFC3339) }, services.ErrClock},
		{"emisión futura fuera de ventana", func(c *license.CredentialV1) {
			c.Claims.IssuedAt = issued.Add(5*time.Minute + time.Second).Format(time.RFC3339)
		}, services.ErrClock},
	} {
		t.Run(test.name, func(t *testing.T) {
			bad := c
			test.change(&bad)
			if err := o.Install(sign(bad), issued, 0); err != test.expected {
				t.Fatalf("renewal should be denied: %v", err)
			}
			policy := fixturePolicy(t, o, false, "", issued, issued, 0)
			if got, ok := o.AccountGeneration(); !ok || got != generation || policy.Catalog != ipc.CatalogAccessPro {
				t.Fatal("rejected renewal disturbed the valid binding")
			}
		})
	}
	if err := o.Invalidate(issued, 0); err != nil {
		t.Fatal(err)
	}
	_ = o.Close()
	o = openFixtureOwner(t, root, keys, c.Claims.DeviceFingerprint, issued)
	if err := o.Install(good, issued, 0); err != services.ErrDenied {
		t.Fatalf("revoked credential replay: %v", err)
	}
	if _, ok := o.AccountGeneration(); ok {
		t.Fatal("logout account scope survived restart")
	}
}

func TestRollbackAndDamagedAuthorityRequireOnlineRecovery(t *testing.T) {
	f, c, keys := loadFixture(t)
	issued, _ := date(c.Claims.IssuedAt)
	later := issued.Add(10 * time.Minute)
	for _, failure := range []string{"rollback", "damaged authority", "missing authority", "damaged marker", "wrong cached binding"} {
		t.Run(failure, func(t *testing.T) {
			root := t.TempDir()
			o := openFixtureOwner(t, root, keys, c.Claims.DeviceFingerprint, issued)
			if err := o.Install(string(f.Initial), issued, 0); err != nil {
				t.Fatal(err)
			}
			fixturePolicy(t, o, false, "", later, later, 10*time.Minute)
			if failure == "rollback" {
				// Con el tiempo anclado no deniega; lo detecta el siguiente arranque.
				if p := fixturePolicy(t, o, false, "", issued, issued, 10*time.Minute); !p.State.PermitsAccess() {
					t.Fatalf("clock rollback ended access while running: %+v", p)
				}
			}
			if failure == "wrong cached binding" {
				b := binding{1, string(f.Initial), "550e8400-e29b-41d4-a716-446655440001", c.Claims.DeviceFingerprint}
				if err := o.store.Save("binding", b); err != nil {
					t.Fatal(err)
				}
			}
			_ = o.Close()
			namespace := filepath.Join(root, fmt.Sprintf("%x", sha256.Sum256([]byte("core-rights-v1"))))
			path := filepath.Join(namespace, "authority.dpapi")
			switch failure {
			case "damaged authority", "damaged marker":
				if failure == "damaged marker" {
					path = filepath.Join(namespace, "authority-recovery.dpapi")
				}
				if err := os.WriteFile(path, []byte("damaged protected fixture"), 0600); err != nil {
					t.Fatal(err)
				}
			case "missing authority":
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
			}
			o = openFixtureOwner(t, root, keys, c.Claims.DeviceFingerprint, issued)
			policy := fixturePolicy(t, o, false, "", issued, issued, 0)
			if policy.Catalog != ipc.CatalogAccessFree || policy.State.PermitsAccess() {
				t.Fatalf("denied policy expected: %+v", policy)
			}
			if err := o.Install(string(f.Initial), issued, 0); err != services.ErrDenied && err != services.ErrClock {
				t.Fatalf("offline replay should be rejected: %v", err)
			}
			if err := o.InstallOnline(string(f.Initial), issued, 0); err != nil {
				t.Fatalf("authenticated fresh grant cannot recover: %v", err)
			}
			var b binding
			if read, err := o.store.ReadWith("binding", func(data []byte) error { return json.Unmarshal(data, &b) }); read != license.Value || err != nil {
				t.Fatalf("recovered protected binding: %v %v", read, err)
			}
			var serialized license.CredentialV1
			if json.Unmarshal([]byte(b.Credential), &serialized) != nil || serialized.Signature != c.Signature {
				t.Fatal("signed Rust credential changed in disk round trip")
			}
		})
	}
}
