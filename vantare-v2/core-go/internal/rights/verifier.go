// Package rights owns the local, signed access decision for the core.
package rights

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"os"
	"strings"
	"time"
	"unicode"

	"vantare/core/internal/license"
	"vantare/core/internal/services"
)

const maxCredential = 32 * 1024

type Verified struct {
	subject  string
	device   string
	issuedAt time.Time
	grants   []Grant
}

func (v *Verified) Subject() string { return v.subject }
func (v *Verified) Device() string  { return v.device }

type Grant struct {
	Key       string
	ExpiresAt *time.Time
}

type Verifier struct {
	keys map[string]ed25519.PublicKey
}

type CacheIssue string

const (
	UnknownKey          CacheIssue = "license-cache-unknown-key"
	UnsupportedFormat   CacheIssue = "license-cache-unsupported-format"
	InvalidSignature    CacheIssue = "license-cache-invalid-signature"
	Unreadable          CacheIssue = "license-cache-unreadable"
	AuthorityRejected   CacheIssue = "license-cache-authority-rejected"
	AuthorityUnreadable CacheIssue = "license-authority-unreadable"
)

func (c CacheIssue) Diagnostic() string { return string(c) }
func (c CacheIssue) Error() string      { return c.Diagnostic() }

func credentialText(text string) string { return strings.TrimLeftFunc(text, unicode.IsSpace) }

func (v *Verifier) DecodeCached(text string) (license.CredentialV1, error) {
	text = credentialText(text)
	var credential license.CredentialV1
	if len(text) > maxCredential {
		return license.CredentialV1{}, UnsupportedFormat
	}
	data := []byte(text)
	defer clear(data)
	if json.Unmarshal(data, &credential) != nil ||
		credential.Version != 1 || credential.Algorithm != "Ed25519" {
		return license.CredentialV1{}, UnsupportedFormat
	}
	if _, ok := v.keys[credential.KeyID]; !ok {
		return license.CredentialV1{}, UnknownKey
	}
	return credential, nil
}

func decodeBase64(text string, size int) ([]byte, bool) {
	encoding := base64.RawURLEncoding.Strict()
	if len(text) != encoding.EncodedLen(size) || strings.ContainsAny(text, "\r\n") {
		return nil, false
	}
	data, err := encoding.DecodeString(text)
	return data, err == nil && len(data) == size
}

func PublicKeys(text string) (*Verifier, error) {
	keys := make(map[string]ed25519.PublicKey)
	for pair := range strings.SplitSeq(text, ",") {
		id, encoded, ok := strings.Cut(pair, ":")
		if !ok || id == "" || len(id) > 64 || keys[id] != nil {
			return nil, services.ErrUnconfigured
		}
		// Only a binary built with the qa_license tag may trust test keys.
		if !qaLicense && len(id) >= 3 && strings.EqualFold(id[:3], "qa-") {
			fmt.Fprintln(os.Stderr, "clave QA ignorada en build sin qa-license")
			return nil, services.ErrUnconfigured
		}
		key, ok := decodeBase64(encoded, ed25519.PublicKeySize)
		if !ok || !strictEdwardsPoint(key) {
			return nil, services.ErrUnconfigured
		}
		keys[id] = ed25519.PublicKey(key)
	}
	return &Verifier{keys}, nil
}

// strictEdwardsPoint applies the public point validation used by dalek's
// verify_strict. The Go standard library performs the signature verification.
// Only public points enter these field operations.
func strictEdwardsPoint(encoded []byte) bool {
	p := new(big.Int).Lsh(big.NewInt(1), 255)
	p.Sub(p, big.NewInt(19))
	d := new(big.Int).ModInverse(big.NewInt(121666), p)
	d.Mul(d, big.NewInt(-121665)).Mod(d, p)
	var yBytes [32]byte
	for i := range yBytes {
		yBytes[31-i] = encoded[i]
	}
	yBytes[0] &= 0x7f
	y := new(big.Int).SetBytes(yBytes[:])
	y.Mod(y, p)
	one := big.NewInt(1)
	var y2, x2, denominator big.Int
	for round := range 3 {
		y2.Mul(y, y).Mod(&y2, p)
		denominator.Mul(d, &y2).Add(&denominator, one)
		if denominator.ModInverse(&denominator, p) == nil {
			return false
		}
		x2.Sub(&y2, one).Mul(&x2, &denominator).Mod(&x2, p)
		if round == 0 && new(big.Int).ModSqrt(&x2, p) == nil {
			return false
		}
		denominator.Mul(d, &x2).Mul(&denominator, &y2).Sub(one, &denominator)
		if denominator.ModInverse(&denominator, p) == nil {
			return false
		}
		y.Add(&y2, &x2).Mul(y, &denominator).Mod(y, p)
	}
	return y.Cmp(one) != 0
}

func (v *Verifier) V1(credential *license.CredentialV1, subject, device string) (*Verified, error) {
	if credential.Version != 1 || credential.Algorithm != "Ed25519" {
		return nil, services.ErrInvalidCredential
	}
	key := v.keys[credential.KeyID]
	signature, ok := decodeBase64(credential.Signature, ed25519.SignatureSize)
	if !ok || key == nil {
		return nil, services.ErrInvalidCredential
	}
	payload, err := credential.SigningBytes()
	if err != nil {
		return nil, services.ErrInvalidCredential
	}
	defer clear(payload)
	if !ed25519.Verify(key, payload, signature) || !strictEdwardsPoint(signature[:32]) {
		return nil, services.ErrInvalidCredential
	}
	claims := credential.Claims
	if claims.Issuer != "vantare-license" || !license.UUID(subject) || claims.Subject != subject ||
		device == "" || claims.DeviceFingerprint != device {
		return nil, services.ErrInvalidCredential
	}
	issued, err := date(claims.IssuedAt)
	if err != nil {
		return nil, err
	}
	grants, err := grants(claims.Capabilities)
	if err != nil {
		return nil, err
	}
	return &Verified{subject, device, issued, grants}, nil
}

func date(value string) (time.Time, error) {
	if len(value) < len("2006-01-02T15:04:05Z") || strings.Contains(value, ",") {
		return time.Time{}, services.ErrInvalidCredential
	}
	if value[10] == 't' || value[10] == ' ' {
		value = value[:10] + "T" + value[11:]
	}
	if strings.HasSuffix(value, "z") {
		value = value[:len(value)-1] + "Z"
	}
	// Go parses single-digit hours and accepts an offset of 24:00.
	if value[13] != ':' || (value[len(value)-1] != 'Z' &&
		(value[len(value)-5:len(value)-3] >= "24" || value[len(value)-2:] >= "60")) {
		return time.Time{}, services.ErrInvalidCredential
	}
	t, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		return time.Time{}, services.ErrInvalidCredential
	}
	return t.UTC(), nil
}

func grants(capabilities []license.Capability) ([]Grant, error) {
	var founders bool
	for _, c := range capabilities {
		founders = founders || c.Key == "vantare.plan.founders" && c.Perpetual && c.ScopeVersion == "" && c.PaidThrough == ""
	}
	result := make([]Grant, 0)
	var previous string
	var role bool
	for _, c := range capabilities {
		if c.Key <= previous {
			return nil, services.ErrInvalidCredential
		}
		previous = c.Key
		if !license.KnownCapability(c.Key) {
			continue
		}
		if strings.HasPrefix(c.Key, "vantare.operational.") {
			if role {
				return nil, services.ErrInvalidCredential
			}
			role = true
		}
		module := strings.HasPrefix(c.Key, "vantare.module.")
		var expiry *time.Time
		if c.Perpetual {
			launch := c.Key == "vantare.edition.launch_v1" && c.ScopeVersion == "launch_v1"
			unscoped := c.ScopeVersion == "" && (module || c.Key == "vantare.plan.founders" ||
				c.Key == "vantare.channel.testers" || c.Key == "vantare.channel.nightly" && founders)
			if c.PaidThrough != "" || !launch && !unscoped {
				return nil, services.ErrInvalidCredential
			}
		} else {
			if module || c.Key == "vantare.edition.launch_v1" || c.Key == "vantare.plan.founders" || c.ScopeVersion != "" {
				return nil, services.ErrInvalidCredential
			}
			end, err := date(c.PaidThrough)
			if err != nil {
				return nil, err
			}
			expiry = &end
		}
		result = append(result, Grant{c.Key, expiry})
	}
	return result, nil
}

func cacheIssue(err error) CacheIssue {
	var issue CacheIssue
	if errors.As(err, &issue) {
		return issue
	}
	return UnsupportedFormat
}
