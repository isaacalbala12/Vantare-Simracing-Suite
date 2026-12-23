package rights

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
	"vantare/core/internal/domain"
	"vantare/core/internal/ipc"
	"vantare/core/internal/license"
)

const (
	subject      = "550e8400-e29b-41d4-a716-446655440000"
	otherSubject = "550e8400-e29b-41d4-a716-446655440001"
	device       = "test-legacy"
)

func wall(seconds int64) time.Time { return time.Unix(seconds, 0).UTC() }

func rfc(seconds int64) string { return wall(seconds).Format(time.RFC3339Nano) }

func ticks(seconds int64) time.Duration { return time.Duration(seconds) * time.Second }

func millisAt(seconds int64) uint64 { return uint64(seconds) * 1000 }

func is(value *uint64, seconds int64) bool { return value != nil && *value == millisAt(seconds) }

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func rejected(t *testing.T, got, want error) {
	t.Helper()
	if got != want {
		t.Fatalf("error = %v, se esperaba %v", got, want)
	}
}

// signer is an ephemeral key: no test depends on a private key on disk.
type signer struct {
	id      string
	private ed25519.PrivateKey
	public  string
}

func newSigner(t *testing.T, id string) signer {
	t.Helper()
	public, private, err := ed25519.GenerateKey(rand.Reader)
	must(t, err)
	t.Cleanup(func() { clear(private) })
	return signer{id, private, id + ":" + base64.RawURLEncoding.EncodeToString(public)}
}

func registry(signers ...signer) string {
	keys := make([]string, len(signers))
	for i, s := range signers {
		keys[i] = s.public
	}
	return strings.Join(keys, ",")
}

func (s signer) credential(t *testing.T, issued int64, caps []license.Capability, change ...func(*license.ClaimsV1)) string {
	t.Helper()
	c := license.CredentialV1{Version: 1, Algorithm: "Ed25519", KeyID: s.id, Claims: license.ClaimsV1{
		Issuer: "vantare-license", Subject: subject, DeviceFingerprint: device,
		IssuedAt: rfc(issued), Capabilities: append([]license.Capability{}, caps...),
	}}
	for _, f := range change {
		f(&c.Claims)
	}
	payload, err := c.SigningBytes()
	must(t, err)
	c.Signature = base64.RawURLEncoding.EncodeToString(ed25519.Sign(s.private, payload))
	data, err := json.Marshal(c)
	must(t, err)
	return string(data)
}

func paid(key string, until int64) license.Capability {
	return license.Capability{Key: key, PaidThrough: rfc(until)}
}

func perpetual(key string) license.Capability {
	c := license.Capability{Key: key, Perpetual: true}
	if key == "vantare.edition.launch_v1" {
		c.ScopeVersion = "launch_v1"
	}
	return c
}

// ownerKeys signs an owner grant that expires at expiry.
func ownerKeys(t *testing.T, expiry, issued int64) (string, string) {
	t.Helper()
	s := newSigner(t, "test")
	return s.credential(t, issued, []license.Capability{paid("vantare.operational.owner", expiry)}), s.public
}

func open(t *testing.T, root, keys string, now time.Time) *Owner {
	t.Helper()
	return openFixtureOwner(t, root, keys, device, now)
}

func photo(live bool) *domain.Snapshot {
	s := domain.DefaultSnapshot()
	s.State.Session.ID = 47
	s.Origin.Source.Kind = domain.SourceKindLive
	s.State.SourceState = domain.SourceStateWaiting
	if live {
		s.State.SourceState = domain.SourceStateLive
	}
	return &s
}

func identified() *domain.Snapshot {
	s := photo(true)
	s.Origin.Source.Simulator = "lmu"
	s.State.Session.TrackName = domain.Reliable("Monza")
	s.State.Session.Kind = domain.Reliable(domain.SessionKind{Tag: domain.SessionKindRace})
	return s
}

// see observes one snapshot; entered is when the core saw the session start.
func see(t *testing.T, o *Owner, s *domain.Snapshot, started string, entered, now, tick int64) ipc.Policy {
	t.Helper()
	p, err := o.AdvanceObservedSession(s, started, wall(entered), wall(now), ticks(tick))
	must(t, err)
	return p
}

func advance(t *testing.T, o *Owner, s *domain.Snapshot, now, tick int64) ipc.Policy {
	t.Helper()
	return see(t, o, s, "", now, now, tick)
}

func permits(t *testing.T, o *Owner, now, tick int64) bool {
	t.Helper()
	return advance(t, o, photo(false), now, tick).State.PermitsAccess()
}

func namespace(root string) string {
	return filepath.Join(root, fmt.Sprintf("%x", sha256.Sum256([]byte("core-rights-v1"))))
}

func document(root, name string) string { return filepath.Join(namespace(root), name+".dpapi") }

func contents(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	must(t, err)
	return data
}

func damage(t *testing.T, root, name string) []byte {
	t.Helper()
	data := []byte("damaged " + name + " fixture")
	must(t, os.WriteFile(document(root, name), data, 0600))
	return data
}

func archived(t *testing.T, root, prefix string) []string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(namespace(root), prefix+"*.corrupto"))
	must(t, err)
	return files
}

// stored returns a protected document as generic JSON.
func stored(t *testing.T, store *license.Store, name string) map[string]any {
	t.Helper()
	var value map[string]any
	read, err := store.ReadWith(name, func(data []byte) error { return json.Unmarshal(data, &value) })
	must(t, err)
	if read != license.Value {
		t.Fatalf("%s: read %v", name, read)
	}
	return value
}

func storedText(t *testing.T, store *license.Store, name string) string {
	t.Helper()
	data, err := store.Load(name)
	must(t, err)
	return string(data)
}

func saveBinding(t *testing.T, o *Owner, version uint8, credential string) {
	t.Helper()
	must(t, o.store.Save("binding", binding{version, credential, subject, device}))
}

// hold opens a protected file as another process would, with the given share mode.
func hold(t *testing.T, path string, share uint32) func() {
	t.Helper()
	name, err := windows.UTF16PtrFromString(path)
	must(t, err)
	// El núcleo (o el antivirus) puede tenerlo abierto un instante: se espera.
	var handle windows.Handle
	for end := time.Now().Add(2 * time.Second); ; time.Sleep(time.Millisecond) {
		handle, err = windows.CreateFile(name, windows.GENERIC_READ, share, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
		if err == nil || time.Now().After(end) {
			break
		}
	}
	must(t, err)
	return func() { must(t, windows.CloseHandle(handle)) }
}

func modules(p ipc.Policy) []bool { return []bool{p.Engineer, p.Strategy, p.Analysis, p.Calendar} }

func equalModules(t *testing.T, p ipc.Policy, want ...bool) {
	t.Helper()
	if !slices.Equal(modules(p), want) {
		t.Fatalf("modules %v, se esperaba %v", modules(p), want)
	}
}
