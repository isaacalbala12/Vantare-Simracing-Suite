package license_test

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"strings"
	"testing"

	"vantare/core/internal/jsonx"
	"vantare/core/internal/license"
	"vantare/core/internal/services"
	"vantare/core/internal/services/servicestest"
)

var device = strings.Repeat("0123456789abcdef", 4)

// session stands for the account: the bearer only exists while signed in.
type session struct{ signedOut bool }

func (s *session) Authorized(_ uint64, operation func(string) error) error {
	if s.signedOut {
		return services.ErrAuthentication
	}
	return operation("local-oauth-token")
}

func credential(t *testing.T) license.CredentialV1 {
	t.Helper()
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(private)
	c := license.CredentialV1{Version: 1, Algorithm: "Ed25519", KeyID: "test", Claims: license.ClaimsV1{
		Issuer: "vantare-license", Subject: "550e8400-e29b-41d4-a716-446655440000", DeviceFingerprint: device,
		IssuedAt: "2026-09-30T10:00:00Z", Capabilities: []license.Capability{},
	}}
	payload, err := c.SigningBytes()
	if err != nil {
		t.Fatal(err)
	}
	c.Signature = base64.RawURLEncoding.EncodeToString(ed25519.Sign(private, payload))
	return c
}

func config(server *servicestest.Server) license.RemoteConfig {
	return license.RemoteConfig{Supabase: server.Base, AnonKey: "public-test-key", LicenseKeys: "test:public"}
}

func body(t *testing.T, value any) string {
	t.Helper()
	data, err := jsonx.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestRenewSendsTheBearerAndDeviceAndReturnsTheSignedBytes(t *testing.T) {
	signed := credential(t)
	server := servicestest.Start(t, servicestest.Reply{200, body(t, map[string]any{
		"credential": signed, "online_capabilities": []string{"vantare.plan.pro"}})})
	account := &session{}
	got, err := license.Renew(servicestest.HTTP(t), config(server), account, 100, device)
	if err != nil {
		t.Fatal(err)
	}
	if got.Signature != signed.Signature || got.Claims.Subject != signed.Claims.Subject || len(got.Claims.Capabilities) != 0 {
		t.Fatal("online capabilities must not be copied into the credential")
	}
	request := server.Requests()[0]
	if request.Method != "POST" || request.URI != "/functions/v1/native-license" ||
		request.Body != `{"version":1,"deviceFingerprint":"`+device+`"}` ||
		request.Header.Get("Authorization") != "Bearer local-oauth-token" || request.Header.Get("apikey") != "public-test-key" {
		t.Fatalf("request: %+v", request)
	}
	account.signedOut = true
	if _, err := license.Renew(servicestest.HTTP(t), config(server), account, 100, device); err != services.ErrAuthentication {
		t.Fatalf("after logout: %v", err)
	}
	if len(server.Requests()) != 1 {
		t.Fatal("a request left after logout")
	}
}

func TestRenewMapsRemoteErrorsWithoutRetry(t *testing.T) {
	for _, test := range []struct {
		status int
		code   string
		want   error
	}{
		{400, "invalid_request", services.ErrProtocol},
		{401, "unauthorized", services.ErrAuthentication},
		{403, "forbidden", services.ErrDenied},
		{409, "device_limit", services.ErrDeviceLimit},
		{409, "account_conflict", services.ErrAccountConflict},
		{409, "other", services.ErrConflict},
		{413, "request_too_large", services.ErrProtocol},
		{429, "rate_limited", services.ErrOffline},
		{503, "bridge_unavailable", services.ErrOffline},
	} {
		server := servicestest.Start(t, servicestest.Reply{test.status, `{"error":"` + test.code + `","message":"generic"}`})
		if _, err := license.Renew(servicestest.HTTP(t), config(server), &session{}, 100, device); err != test.want {
			t.Errorf("%d %s: %v", test.status, test.code, err)
		}
		if len(server.Requests()) != 1 {
			t.Errorf("%d %s: retried", test.status, test.code)
		}
	}
}

func TestRenewRejectsBadEnvelopes(t *testing.T) {
	signed := body(t, credential(t))
	good := `{"credential":` + signed + `,"online_capabilities":[]}`
	for _, test := range []struct {
		name   string
		status int
		reply  string
	}{
		{"vacío", 200, "{}"},
		{"capacidad desconocida", 200, `{"credential":` + signed + `,"online_capabilities":["unknown"]}`},
		{"campo sobrante", 200, `{"credential":` + signed + `,"online_capabilities":[],"token":"unexpected"}`},
		{"capacidades nulas", 200, `{"credential":` + signed + `,"online_capabilities":null}`},
		{"campo repetido", 200, `{"online_capabilities":[],` + good[1:]},
		{"201", 201, good},
	} {
		server := servicestest.Start(t, servicestest.Reply{test.status, test.reply})
		if _, err := license.Renew(servicestest.HTTP(t), config(server), &session{}, 100, device); err != services.ErrProtocol {
			t.Errorf("%s: %v", test.name, err)
		}
	}
	server := servicestest.Start(t, servicestest.Reply{200, good})
	server.Date = "Wed, 21 Oct 2026 07:28:00 GMT"
	if _, err := license.Renew(servicestest.HTTP(t), config(server), &session{}, 100, device); err != services.ErrClock {
		t.Errorf("server clock out of skew: %v", err)
	}
}

func TestRenewNeverCallsOutUnconfiguredOrWithABadDevice(t *testing.T) {
	server := servicestest.Start(t)
	for name, change := range map[string]func(*license.RemoteConfig){
		"sin servidor": func(c *license.RemoteConfig) { c.Supabase = nil },
		"sin anon":     func(c *license.RemoteConfig) { c.AnonKey = "" },
		"sin claves":   func(c *license.RemoteConfig) { c.LicenseKeys = "" },
	} {
		incomplete := config(server)
		change(&incomplete)
		if _, err := license.Renew(servicestest.HTTP(t), incomplete, &session{}, 100, device); err != services.ErrUnconfigured {
			t.Errorf("%s: %v", name, err)
		}
	}
	for _, bad := range []string{"", "test-device", strings.Repeat("F", 64)} {
		if _, err := license.Renew(servicestest.HTTP(t), config(server), &session{}, 100, bad); err != services.ErrInvalidCredential {
			t.Errorf("%q: %v", bad, err)
		}
		if err := license.ResetDevice(&data{}, bad); err != services.ErrInvalidCredential {
			t.Errorf("reset %q: %v", bad, err)
		}
	}
	if len(server.Requests()) != 0 {
		t.Fatal("a rejected renewal reached the server")
	}
}

type data struct {
	status            int
	body, path, value string
}

func (d *data) Post(path string, value any) (*services.Response, error) {
	encoded, err := jsonx.Marshal(value)
	d.path, d.value = path, string(encoded)
	body := d.body
	if body == "" {
		body = "{}"
	}
	return &services.Response{Status: d.status, Body: []byte(body)}, err
}

func TestResetDeviceUsesTheDataBridgeOnce(t *testing.T) {
	bridge := &data{status: 200}
	if err := license.ResetDevice(bridge, device); err != nil {
		t.Fatal(err)
	}
	if bridge.path != "rest/v1/rpc/reset_active_device" || bridge.value != `{"device_fingerprint":"`+device+`"}` {
		t.Fatalf("contract: %s %s", bridge.path, bridge.value)
	}
	bridge.status = 403
	if err := license.ResetDevice(bridge, device); err != services.ErrDenied {
		t.Fatalf("rejected reset: %v", err)
	}
}

func TestResetDeviceTellsUntilWhenItMustWait(t *testing.T) {
	bridge := &data{status: 400, body: `{"code":"P0001","hint":"device_reset_cooldown","details":"2026-12-27T10:30:00.000Z"}`}
	if err := license.ResetDevice(bridge, device); err != (license.CooldownError{UntilMs: 1798367400000}) {
		t.Fatalf("cooldown: %v", err)
	}
	for _, body := range []string{`{"hint":"otra","details":"2026-12-27T10:30:00.000Z"}`, `{"hint":"device_reset_cooldown","details":"mañana"}`, `[]`} {
		bridge.body = body
		var wait license.CooldownError
		if err := license.ResetDevice(bridge, device); err == nil || errors.As(err, &wait) {
			t.Fatalf("%s: %v", body, err)
		}
	}
}
