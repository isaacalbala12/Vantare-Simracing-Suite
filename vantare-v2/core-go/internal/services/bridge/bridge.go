// Package bridge lleva de OAuth Clerk a una API validante y de ahí a una sesión
// de datos limitada. El OAuth no llega a PostgREST ni a las funciones.
package bridge

import (
	"fmt"
	"io"
	"net/url"
	"os"
	"slices"
	"strings"

	"vantare/core/internal/hubhost/strict"
	"vantare/core/internal/license"
	"vantare/core/internal/services"
	"vantare/core/internal/services/account"
	"vantare/core/internal/services/config"
)

// Config es el contrato fijado al compilar; nunca llega por IPC.
type Config struct {
	Authorize, Supabase *url.URL
	AnonKey             string
}

// FromBuild arma el puente si está completo; si falta algo, los borradores
// locales siguen disponibles.
func FromBuild(build config.BuildConfig, authorize string) *Config {
	u, err := config.RemoteURL(authorize)
	if err != nil || build.Supabase == nil {
		return nil
	}
	c := &Config{u, build.Supabase, build.AnonKey}
	if c.Validate() != nil {
		return nil
	}
	return c
}

func (c *Config) target() error {
	if services.SameOrigin(c.Authorize, c.Supabase) &&
		(c.Authorize.EscapedPath() != "/functions/v1/native-account-authorize" || c.Authorize.RawQuery != "" ||
			c.Authorize.ForceQuery || c.Authorize.Fragment != "") {
		return services.ErrBridgeUnconfigured
	}
	return nil
}

// Validate exige HTTPS y clave pública.
func (c *Config) Validate() error {
	for _, u := range []*url.URL{c.Authorize, c.Supabase} {
		if _, err := config.RemoteURL(u.String()); err != nil {
			return err
		}
	}
	if err := c.target(); err != nil {
		return err
	}
	if strings.TrimSpace(c.AnonKey) == "" {
		return services.ErrBridgeUnconfigured
	}
	return nil
}

// Session es el bearer de datos, ligado a la identidad y a la generación.
type Session struct {
	identity   account.Identity
	generation uint64
	accountID  string
	token      services.Secret
	expiresAt  uint64
}

func (Session) Format(f fmt.State, _ rune) { io.WriteString(f, "Session([redacted])") }

// diagnostic resume la respuesta con etiquetas cerradas.
func diagnostic(response *services.Response) string {
	var body struct {
		Error *string `json:"error"`
	}
	_ = response.JSON(&body)
	code := "unrecognized"
	switch {
	case body.Error != nil && slices.Contains([]string{"unauthorized", "forbidden", "bridge_unavailable",
		"device_limit", "account_conflict", "invalid_request", "request_too_large", "rate_limited",
		"method_not_allowed"}, *body.Error):
		code = *body.Error
	case body.Error == nil && response.Status >= 200 && response.Status < 300:
		code = "none"
	}
	return fmt.Sprintf("account-rights: route=native-account-authorize status=%d code=%s", response.Status, code)
}

// Open canjea el OAuth en la función validante y en ningún otro sitio.
func (c *Config) Open(h *services.Http, a *account.Account, now uint64) (*Session, error) {
	if err := c.target(); err != nil {
		return nil, err
	}
	bearer, err := a.Bearer(now)
	if err != nil {
		return nil, err
	}
	response, err := h.PostJSON(c.Authorize, map[string]int{"version": 1}, bearer, "")
	if err != nil {
		return nil, err
	}
	fmt.Fprintln(os.Stderr, diagnostic(response))
	if err := response.Success(); err != nil {
		return nil, err
	}
	serverNow, err := response.ServerNow(now)
	if err != nil {
		return nil, err
	}
	var body struct {
		Version   uint8           `json:"version"`
		AccountID string          `json:"account_id"`
		Token     services.Secret `json:"data_access_token"`
		ExpiresAt uint64          `json:"expires_at"`
	}
	if strict.Unmarshal(response.Body, &body) != nil {
		return nil, services.ErrProtocol
	}
	identity := a.Identity()
	if body.Version != 1 || !license.UUID(body.AccountID) || body.ExpiresAt <= serverNow ||
		body.ExpiresAt > serverNow+300 || body.Token == "" || len(body.Token) > 16*1024 || identity == nil {
		return nil, services.ErrAuthentication
	}
	// now se toma antes del HTTP: restar Date conserva o acorta el TTL real.
	return &Session{*identity, a.Generation(), body.AccountID, body.Token, now + (body.ExpiresAt - serverNow)}, nil
}

// Valid: misma cuenta, misma generación y sin caducar.
func (s *Session) Valid(a *account.Account, now uint64) bool {
	identity := a.Identity()
	return identity != nil && *identity == s.identity && a.Generation() == s.generation && now < s.expiresAt
}

// AccountID es la cuenta de datos.
func (s *Session) AccountID() string { return s.accountID }

// Request ata la sesión a su contexto para una operación.
func (s *Session) Request(h *services.Http, c *Config, a *account.Account, now uint64) *Request {
	return &Request{s, h, c, a, now}
}

// Request es una operación de datos autorizada.
type Request struct {
	session *Session
	http    *services.Http
	config  *Config
	account *account.Account
	now     uint64
}

var _ license.DataRequest = (*Request)(nil)

// Check falla si la sesión ya no vale.
func (r *Request) Check() error {
	if !r.session.Valid(r.account, r.now) {
		return services.ErrAuthentication
	}
	return nil
}

// Binding identifica a quién pertenece la operación.
func (r *Request) Binding() (account.Identity, uint64) {
	return r.session.identity, r.session.generation
}

// AccountID es la cuenta de datos.
func (r *Request) AccountID() string { return r.session.accountID }

// Las rutas son fijas: nunca una URL de una respuesta o del Hub.
var routes = []string{
	"functions/v1/license-credential",
	"rest/v1/rpc/reset_active_device",
	"rest/v1/rpc/testing_center_prepare_screenshot_batch",
	"rest/v1/rpc/testing_center_finalize_screenshot",
	"rest/v1/rpc/testing_participation_current_v2",
	"functions/v1/testing-report-submit",
	"rest/v1/rpc/testing_report_credit",
	"rest/v1/rpc/testing_report_notice_read",
	"rest/v1/rpc/testing_answer_save",
	"rest/v1/rpc/pilot_profile_load",
	"rest/v1/rpc/pilot_profile_save",
}

func (r *Request) url(path string) (*url.URL, error) {
	u, err := services.Join(r.config.Supabase, path)
	if err != nil {
		return nil, services.ErrProtocol
	}
	return u, nil
}

// Post llama a una ruta admitida.
func (r *Request) Post(path string, payload any) (*services.Response, error) {
	if err := r.Check(); err != nil {
		return nil, err
	}
	if !slices.Contains(routes, path) {
		return nil, services.ErrProtocol
	}
	u, err := r.url(path)
	if err != nil {
		return nil, err
	}
	return r.http.PostJSON(u, payload, r.session.token.Expose(), r.config.AnonKey)
}

// PilotPhoto sube (upload no nil) o descarga la foto propia.
func (r *Request) PilotPhoto(hash string, upload []byte) (*services.Response, error) {
	if err := r.Check(); err != nil {
		return nil, err
	}
	if len(hash) != 64 || strings.Trim(hash, "0123456789abcdef") != "" {
		return nil, services.ErrProtocol
	}
	folder := "storage/v1/object/authenticated/pilot-photos/"
	if upload != nil {
		folder = "storage/v1/object/pilot-photos/"
	}
	u, err := r.url(folder + r.session.accountID + "/" + hash + ".jpg")
	if err != nil {
		return nil, err
	}
	if upload != nil {
		return r.http.UploadJPEG(u, upload, r.session.token.Expose(), r.config.AnonKey)
	}
	return r.http.Get(u, r.session.token.Expose(), r.config.AnonKey)
}

// Upload sube una captura con nombre canónico.
func (r *Request) Upload(object string, data []byte) (*services.Response, error) {
	if err := r.Check(); err != nil {
		return nil, err
	}
	if !strings.HasPrefix(object, "v1/") || strings.Trim(object, "0123456789abcdefABCDEFv/-") != "" {
		return nil, services.ErrProtocol
	}
	u, err := r.url("storage/v1/object/testing-center-evidence/" + object)
	if err != nil {
		return nil, err
	}
	return r.http.UploadJPEG(u, data, r.session.token.Expose(), r.config.AnonKey)
}
