package services

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/mail"
	"net/url"
	"strconv"
	"time"
	"unicode/utf8"

	"vantare/core/internal/jsonx"
)

const (
	RequestLimit  = 64 * 1024
	ResponseLimit = 64 * 1024
	// ClockSkewSeconds es el desfase admitido frente al reloj del servidor.
	ClockSkewSeconds = 300
	// MaxScreenshotBytes es el tope de una captura que se sube.
	MaxScreenshotBytes = 400 * 1024

	httpTimeout = 8 * time.Second
)

// Http no sigue redirecciones ni reintenta, y acota plazo y respuesta.
type Http struct {
	client   http.Client
	loopback bool
}

// NewHTTP solo admite HTTPS.
func NewHTTP() *Http {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.DisableCompression = true
	t.MaxResponseHeaderBytes = 64 * 1024
	t.MaxIdleConnsPerHost = 1
	// HTTP/1.1, como ureq en Rust.
	t.Protocols = new(http.Protocols)
	t.Protocols.SetHTTP1(true)
	return &Http{client: http.Client{
		Transport:     t,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

// EnableLoopbackForTest admite http://127.0.0.1 en los servidores de prueba.
func (h *Http) EnableLoopbackForTest() { h.loopback = true }

// Close suelta las conexiones en reposo.
func (h *Http) Close() { h.client.CloseIdleConnections() }

// Response es una respuesta ya leída y acotada.
type Response struct {
	Status      int
	Body        []byte
	ClientToken *Secret
	RetryAfter  *uint64
	ServerTime  *uint64
}

// Format: el cuerpo puede llevar tokens.
func (r Response) Format(f fmt.State, _ rune) { fmt.Fprintf(f, "Response(%d)", r.Status) }

// ServerNow usa Date solo para orientar sesiones de datos; nunca concede
// derechos ni sustituye firmas.
func (r *Response) ServerNow(local uint64) (uint64, error) {
	server := local
	if r.ServerTime != nil {
		server = *r.ServerTime
	}
	if max(server, local)-min(server, local) > ClockSkewSeconds {
		return 0, ErrClock
	}
	return server, nil
}

// JSON decodifica el cuerpo; los campos sobrantes se ignoran.
func (r *Response) JSON(into any) error {
	if !utf8.Valid(r.Body) || json.Unmarshal(r.Body, into) != nil {
		return ErrProtocol
	}
	return nil
}

// Success traduce el estado HTTP a un error cerrado.
func (r *Response) Success() error {
	switch {
	case r.Status >= 200 && r.Status <= 299:
		return nil
	case r.Status == 401:
		return ErrAuthentication
	case r.Status == 403:
		return ErrDenied
	case r.Status == 409:
		return ErrConflict
	case r.Status == 429, r.Status >= 500 && r.Status <= 599:
		return ErrOffline
	}
	return ErrProtocol
}

func (h *Http) validate(u *url.URL) error {
	if u.User != nil || u.Fragment != "" {
		return ErrUnconfigured
	}
	if u.Scheme == "https" || h.loopback && u.Scheme == "http" && u.Hostname() == "127.0.0.1" {
		return nil
	}
	return ErrUnconfigured
}

func (h *Http) do(method string, u *url.URL, body []byte, limit int64, timeout time.Duration, headers ...string) (*Response, error) {
	if err := h.validate(u); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	request, err := http.NewRequestWithContext(ctx, method, u.String(), reader)
	if err != nil {
		return nil, ErrOffline
	}
	for i := 0; i+1 < len(headers); i += 2 {
		if headers[i+1] != "" {
			// Set canonicaliza; apikey y x-upsert no distinguen capitalización.
			request.Header.Set(headers[i], headers[i+1])
		}
	}
	// Nombre propio y neutro: ni sistema ni equipo.
	request.Header.Set("User-Agent", "Vantare/"+Version)
	response, err := h.client.Do(request)
	if err != nil {
		return nil, ErrOffline
	}
	defer response.Body.Close()
	out := &Response{Status: response.StatusCode}
	if date, err := mail.ParseDate(response.Header.Get("Date")); err == nil && date.Unix() >= 0 {
		seconds := uint64(date.Unix())
		out.ServerTime = &seconds
	}
	if after, err := strconv.ParseUint(response.Header.Get("Retry-After"), 10, 64); err == nil {
		out.RetryAfter = &after
	}
	if values, ok := response.Header["Authorization"]; ok && len(values) > 0 {
		token := Secret(values[0])
		out.ClientToken = &token
	}
	out.Body, err = io.ReadAll(io.LimitReader(response.Body, limit+1))
	if err != nil {
		return nil, ErrOffline
	}
	if int64(len(out.Body)) > limit {
		return nil, ErrTooLarge
	}
	return out, nil
}

func bearer(token string) string {
	if token == "" {
		return ""
	}
	return "Bearer " + token
}

// Get pide u; token y anon vacíos no se envían.
func (h *Http) Get(u *url.URL, token, anon string) (*Response, error) {
	return h.do("GET", u, nil, ResponseLimit, httpTimeout, "Authorization", bearer(token), "apikey", anon)
}

// GetPage pide una página pública sin credenciales, con su propio tope.
func (h *Http) GetPage(u *url.URL, limit int64) (*Response, error) {
	return h.do("GET", u, nil, limit, httpTimeout)
}

// ProfileImage es una foto pública: menos plazo que el login.
func (h *Http) ProfileImage(u *url.URL) (*Response, error) {
	return h.do("GET", u, nil, ResponseLimit, 2*time.Second)
}

// PostJSON envía value como JSON acotado.
func (h *Http) PostJSON(u *url.URL, value any, token, anon string) (*Response, error) {
	if err := h.validate(u); err != nil {
		return nil, err
	}
	body, err := jsonx.Marshal(value)
	if err != nil {
		return nil, ErrProtocol
	}
	if len(body) > RequestLimit {
		return nil, ErrTooLarge
	}
	return h.do("POST", u, body, ResponseLimit, httpTimeout,
		"Content-Type", "application/json", "Authorization", bearer(token), "apikey", anon)
}

func form(fields []Pair) []byte {
	out := []byte{}
	for i, f := range fields {
		if i > 0 {
			out = append(out, '&')
		}
		out = append(out, url.QueryEscape(f[0])+"="+url.QueryEscape(f[1])...)
	}
	return out
}

// PostForm envía un formulario.
func (h *Http) PostForm(u *url.URL, fields []Pair) (*Response, error) {
	return h.do("POST", u, form(fields), ResponseLimit, httpTimeout,
		"Content-Type", "application/x-www-form-urlencoded")
}

// NativeForm es la FAPI nativa: sin cookies ni Origin y el token de cliente en
// Authorization.
func (h *Http) NativeForm(u *url.URL, fields []Pair, client string) (*Response, error) {
	native := *u
	if native.RawQuery != "" {
		native.RawQuery += "&"
	}
	native.RawQuery += "_is_native=true"
	return h.do("POST", &native, form(fields), ResponseLimit, httpTimeout,
		"Content-Type", "application/x-www-form-urlencoded", "Authorization", bearer(client))
}

// UploadJPEG sube una captura sin sobrescribir.
func (h *Http) UploadJPEG(u *url.URL, data []byte, token, anon string) (*Response, error) {
	if err := h.validate(u); err != nil {
		return nil, err
	}
	if len(data) == 0 || len(data) > MaxScreenshotBytes {
		return nil, ErrTooLarge
	}
	return h.do("POST", u, data, ResponseLimit, httpTimeout,
		"Content-Type", "image/jpeg", "Authorization", "Bearer "+token, "apikey", anon, "x-upsert", "false")
}
