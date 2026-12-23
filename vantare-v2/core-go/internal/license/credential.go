// Package license implements the v1 transport and the protected local store.
// The core's rights owner decides whether a credential grants access.
package license

import (
	"encoding/json"
	"slices"

	"vantare/core/internal/hubhost/strict"
)

const ClockSkewSeconds = 300

var capabilities = [...]string{
	"vantare.channel.nightly",
	"vantare.channel.testers",
	"vantare.edition.launch_v1",
	"vantare.module.analysis",
	"vantare.module.calendar",
	"vantare.module.engineer",
	"vantare.module.strategy",
	"vantare.operational.nightly_tester",
	"vantare.operational.owner",
	"vantare.operational.tester",
	"vantare.plan.founders",
	"vantare.plan.pro",
}

func KnownCapability(key string) bool { return slices.Contains(capabilities[:], key) }

type Capability struct {
	Key          string `json:"key"`
	PaidThrough  string `json:"paid_through,omitempty" strict:"default"`
	Perpetual    bool   `json:"perpetual,omitempty" strict:"default"`
	ScopeVersion string `json:"scope_version,omitempty" strict:"default"`
}

type ClaimsV1 struct {
	Issuer            string       `json:"issuer"`
	Subject           string       `json:"subject"`
	DeviceFingerprint string       `json:"device_fingerprint"`
	IssuedAt          string       `json:"issued_at"`
	Capabilities      []Capability `json:"capabilities"`
}

type CredentialV1 struct {
	Version   uint8    `json:"version"`
	Algorithm string   `json:"algorithm"`
	KeyID     string   `json:"key_id"`
	Claims    ClaimsV1 `json:"claims"`
	Signature string   `json:"signature"`
}

func (c *CredentialV1) UnmarshalJSON(data []byte) error {
	type wire CredentialV1
	return DecodeStrict(data, (*wire)(c))
}

func (c CredentialV1) SigningBytes() ([]byte, error) {
	// V1 signs the original encoding/json format, including its HTML escapes.
	return json.Marshal(struct {
		Version   uint8    `json:"version"`
		Algorithm string   `json:"algorithm"`
		KeyID     string   `json:"key_id"`
		Claims    ClaimsV1 `json:"claims"`
	}{c.Version, c.Algorithm, c.KeyID, c.Claims})
}

func UUID(value string) bool {
	if len(value) != 36 {
		return false
	}
	for i := range len(value) {
		c := value[i]
		switch i {
		case 8, 13, 18, 23:
			if c != '-' {
				return false
			}
		default:
			if !lowerHex(c) {
				return false
			}
		}
	}
	return true
}

func lowerHex(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'f'
}

func validDevice(device string) bool {
	if len(device) != 64 {
		return false
	}
	for i := range len(device) {
		if !lowerHex(device[i]) {
			return false
		}
	}
	return true
}

// DecodeStrict reads as serde does: it also rejects the invalid Unicode that
// encoding/json would replace.
func DecodeStrict(data []byte, dst any) error { return strict.Unmarshal(data, dst) }
