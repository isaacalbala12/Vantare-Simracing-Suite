package rights

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"vantare/core/internal/license"
	"vantare/core/internal/services"
)

type recoveryFixture struct {
	PublicKey string          `json:"public_key"`
	Deadline  time.Time       `json:"recovery_until"`
	Initial   json.RawMessage `json:"credential"`
	Renewed   json.RawMessage `json:"renewed_credential"`
}

func loadFixture(t *testing.T) (recoveryFixture, license.CredentialV1, string) {
	t.Helper()
	path := filepath.Join("..", "..", "..", "native", "runtime", "testdata", "license", "recovery-v1.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var f recoveryFixture
	var credential license.CredentialV1
	if err := json.Unmarshal(data, &f); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(f.Initial, &credential); err != nil {
		t.Fatal(err)
	}
	return f, credential, credential.KeyID + ":" + f.PublicKey
}

func TestRustSignedCredentialRejections(t *testing.T) {
	f, good, keys := loadFixture(t)
	verifier, err := PublicKeys(keys)
	if err != nil {
		t.Fatal(err)
	}
	proof, err := verifier.V1(&good, good.Claims.Subject, good.Claims.DeviceFingerprint)
	if err != nil || len(proof.grants) != 2 || !proof.grants[0].ExpiresAt.Equal(f.Deadline) || !proof.grants[1].ExpiresAt.Equal(f.Deadline) {
		t.Fatalf("Rust recovery fixture: %v", err)
	}
	for _, test := range []struct {
		name   string
		change func(*license.CredentialV1, *string, *string)
	}{
		{"firma alterada", func(c *license.CredentialV1, _, _ *string) { c.Signature = "A" + c.Signature[1:] }},
		{"firma incompleta", func(c *license.CredentialV1, _, _ *string) { c.Signature = c.Signature[:12] }},
		{"otra cuenta valida", func(_ *license.CredentialV1, subject, _ *string) { *subject = "550e8400-e29b-41d4-a716-446655440001" }},
		{"cuenta con formato Clerk", func(_ *license.CredentialV1, subject, _ *string) { *subject = "user_clerk" }},
		{"otro equipo", func(_ *license.CredentialV1, _, device *string) { *device = strings.Repeat("b", 64) }},
		{"sin equipo", func(_ *license.CredentialV1, _, device *string) { *device = "" }},
		{"otra clave", func(c *license.CredentialV1, _, _ *string) { c.KeyID = "unknown" }},
		{"otro algoritmo", func(c *license.CredentialV1, _, _ *string) { c.Algorithm = "Ed25519ph" }},
		{"version retirada", func(c *license.CredentialV1, _, _ *string) { c.Version = 2 }},
		{"claims alterados", func(c *license.CredentialV1, _, _ *string) { c.Claims.Capabilities[0].Perpetual = true }},
	} {
		t.Run(test.name, func(t *testing.T) {
			credential := good
			credential.Claims.Capabilities = append([]license.Capability(nil), good.Claims.Capabilities...)
			subject, device := good.Claims.Subject, good.Claims.DeviceFingerprint
			test.change(&credential, &subject, &device)
			if _, err := verifier.V1(&credential, subject, device); err != services.ErrInvalidCredential {
				t.Fatalf("rejection: %v", err)
			}
		})
	}
	if _, err := verifier.DecodeCached(strings.Replace(string(f.Initial), good.KeyID, "retired-key", 1)); err != UnknownKey {
		t.Fatalf("unknown key diagnostic: %v", err)
	}
	for _, replacement := range []string{
		`"version": 1, "version": 1`, `"Version": 1`, `"version": 1, "unknown": true`, `"version": null`,
	} {
		text := strings.Replace(string(f.Initial), `"version": 1`, replacement, 1)
		if _, err := verifier.DecodeCached(text); err != UnsupportedFormat {
			t.Fatalf("bad envelope passed: %v", err)
		}
	}
}

func TestV1SigningBytesPreserveRustEscapes(t *testing.T) {
	_, credential, _ := loadFixture(t)
	credential.KeyID = "<test&>\u2028\u2029"
	payload, err := credential.SigningBytes()
	if err != nil {
		t.Fatal(err)
	}
	defer clear(payload)
	if !bytes.HasPrefix(payload, []byte(`{"version":1,"algorithm":"Ed25519","key_id":"\u003ctest\u0026\u003e\u2028\u2029","claims":`)) ||
		bytes.Contains(payload, []byte(`"signature"`)) {
		t.Fatal("signed payload differs from Rust")
	}
}

func syntheticSigner(t *testing.T, c license.CredentialV1) (string, func(license.CredentialV1) string) {
	t.Helper()
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { clear(private) })
	return c.KeyID + ":" + base64.RawURLEncoding.EncodeToString(public), func(c license.CredentialV1) string {
		t.Helper()
		payload, err := c.SigningBytes()
		if err != nil {
			t.Fatal(err)
		}
		c.Signature = base64.RawURLEncoding.EncodeToString(ed25519.Sign(private, payload))
		clear(payload)
		data, err := json.Marshal(c)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
}

func TestSignedMalformedGrantsAreRejected(t *testing.T) {
	_, good, _ := loadFixture(t)
	keys, sign := syntheticSigner(t, good)
	verifier, err := PublicKeys(keys)
	if err != nil {
		t.Fatal(err)
	}
	paid := license.Capability{Key: "vantare.plan.pro", PaidThrough: "2026-09-30T11:00:00.123456789Z"}
	founder := license.Capability{Key: "vantare.plan.founders", Perpetual: true}
	for _, test := range []struct {
		name   string
		grants []license.Capability
	}{
		{"Pro perpetuo", []license.Capability{{Key: paid.Key, Perpetual: true}}},
		{"Founder temporal", []license.Capability{{Key: founder.Key, PaidThrough: paid.PaidThrough}}},
		{"Founder con alcance", []license.Capability{{Key: founder.Key, Perpetual: true, ScopeVersion: "launch_v1"}}},
		{"Founder con fin", []license.Capability{{Key: founder.Key, Perpetual: true, PaidThrough: paid.PaidThrough}}},
		{"módulo temporal", []license.Capability{{Key: "vantare.module.analysis", PaidThrough: paid.PaidThrough}}},
		{"módulo con alcance", []license.Capability{{Key: "vantare.module.analysis", Perpetual: true, ScopeVersion: "other"}}},
		{"nightly perpetuo sin Founder", []license.Capability{{Key: "vantare.channel.nightly", Perpetual: true}}},
		{"Launch sin alcance", []license.Capability{{Key: "vantare.edition.launch_v1", Perpetual: true}}},
		{"Launch con alcance desconocido", []license.Capability{{Key: "vantare.edition.launch_v1", Perpetual: true, ScopeVersion: "other"}}},
		{"Launch temporal", []license.Capability{{Key: "vantare.edition.launch_v1", PaidThrough: paid.PaidThrough}}},
		{"fin no RFC3339", []license.Capability{{Key: paid.Key, PaidThrough: "tomorrow"}}},
		{"duplicados", []license.Capability{paid, paid}},
		{"sin orden", []license.Capability{paid, founder}},
		{"dos cargos", []license.Capability{{Key: "vantare.operational.owner", PaidThrough: paid.PaidThrough}, {Key: "vantare.operational.tester", PaidThrough: paid.PaidThrough}}},
	} {
		t.Run(test.name, func(t *testing.T) {
			credential := good
			credential.Claims.Capabilities = test.grants
			signed, err := verifier.DecodeCached(sign(credential))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := verifier.V1(&signed, good.Claims.Subject, good.Claims.DeviceFingerprint); err != services.ErrInvalidCredential {
				t.Fatalf("signed invalid grants: %v", err)
			}
		})
	}
	good.Claims.Capabilities = []license.Capability{paid, {Key: "vantare.unknown", Perpetual: true}}
	signed, err := verifier.DecodeCached(sign(good))
	if err != nil {
		t.Fatal(err)
	}
	p, err := verifier.V1(&signed, good.Claims.Subject, good.Claims.DeviceFingerprint)
	if err != nil || len(p.grants) != 1 || p.grants[0].ExpiresAt.Nanosecond() != 123456789 {
		t.Fatalf("unknown grant ignored and precision preserved: %v", err)
	}
}
