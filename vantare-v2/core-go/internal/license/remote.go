package license

import (
	"fmt"
	"net/url"
	"os"
	"time"

	"vantare/core/internal/services"
)

type RemoteConfig struct {
	Supabase    *url.URL
	AnonKey     string
	LicenseKeys string
}

// Authorizer scopes the bearer to the caller's authenticated account.
type Authorizer interface {
	Authorized(now uint64, operation func(bearer string) error) error
}

type DataRequest interface {
	Post(path string, value any) (*services.Response, error)
}

type remoteEnvelope struct {
	Credential         CredentialV1 `json:"credential"`
	OnlineCapabilities []string     `json:"online_capabilities"`
}

func Renew(http *services.Http, config RemoteConfig, account Authorizer, now uint64, device string) (CredentialV1, error) {
	if config.Supabase == nil || config.AnonKey == "" || config.LicenseKeys == "" {
		return CredentialV1{}, services.ErrUnconfigured
	}
	if !validDevice(device) {
		return CredentialV1{}, services.ErrInvalidCredential
	}
	endpoint, err := config.Supabase.Parse("functions/v1/native-license")
	if err != nil {
		return CredentialV1{}, services.ErrUnconfigured
	}
	var response *services.Response
	err = account.Authorized(now, func(bearer string) error {
		var err error
		response, err = http.PostJSON(endpoint, struct {
			Version uint8  `json:"version"`
			Device  string `json:"deviceFingerprint"`
		}{1, device}, bearer, config.AnonKey)
		return err
	})
	if response != nil {
		defer clear(response.Body)
	}
	if err != nil {
		return CredentialV1{}, err
	}
	if response == nil {
		return CredentialV1{}, services.ErrProtocol
	}
	code := diagnostic(response)
	if response.Status == 409 {
		switch code {
		case "device_limit":
			return CredentialV1{}, services.ErrDeviceLimit
		case "account_conflict":
			return CredentialV1{}, services.ErrAccountConflict
		}
	}
	if err := response.Success(); err != nil {
		return CredentialV1{}, err
	}
	if _, err := response.ServerNow(now); err != nil {
		return CredentialV1{}, err
	}
	var envelope remoteEnvelope
	if response.Status != 200 || DecodeStrict(response.Body, &envelope) != nil {
		return CredentialV1{}, services.ErrProtocol
	}
	for _, key := range envelope.OnlineCapabilities {
		if !KnownCapability(key) {
			return CredentialV1{}, services.ErrProtocol
		}
	}
	return envelope.Credential, nil
}

func ResetDevice(request DataRequest, device string) error {
	if !validDevice(device) {
		return services.ErrInvalidCredential
	}
	response, err := request.Post("rest/v1/rpc/reset_active_device", struct {
		Device string `json:"device_fingerprint"`
	}{device})
	if response != nil {
		defer clear(response.Body)
	}
	if err != nil {
		return err
	}
	if response == nil {
		return services.ErrProtocol
	}
	err = response.Success()
	if err != nil {
		if until, ok := cooldownUntil(response); ok {
			return CooldownError{until}
		}
	}
	return err
}

// CooldownError: la cuenta ya cambió de equipo hace menos de 24 h.
type CooldownError struct{ UntilMs uint64 }

func (CooldownError) Error() string { return "solo puedes cambiar de equipo una vez cada 24 horas" }

// cooldownUntil lee del cuerpo, ya acotado, desde cuándo se puede volver a pedir.
func cooldownUntil(response *services.Response) (uint64, bool) {
	var body struct {
		Hint    string `json:"hint"`
		Details string `json:"details"`
	}
	if response.JSON(&body) != nil || body.Hint != "device_reset_cooldown" || len(body.Details) > 64 {
		return 0, false
	}
	until, err := time.Parse(time.RFC3339, body.Details)
	if err != nil || until.Unix() <= 0 {
		return 0, false
	}
	return uint64(until.UnixMilli()), true
}

func diagnostic(response *services.Response) string {
	var body struct {
		Error *string `json:"error"`
	}
	_ = response.JSON(&body)
	code := "unrecognized"
	if body.Error == nil {
		if response.Status >= 200 && response.Status < 300 {
			code = "none"
		}
	} else {
		switch *body.Error {
		case "unauthorized", "forbidden", "bridge_unavailable", "device_limit", "account_conflict",
			"invalid_request", "request_too_large", "rate_limited", "method_not_allowed":
			code = *body.Error
		}
	}
	fmt.Fprintf(os.Stderr, "account-rights: route=native-license status=%d code=%s\n", response.Status, code)
	return code
}
