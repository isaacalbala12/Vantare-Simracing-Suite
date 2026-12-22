// Package account es el Clerk OAuth nativo (PKCE, sesión protegida, renovación y
// cierre). Un token OAuth nunca se convierte en JWT de Supabase. Ningún secreto
// llega a registros ni a mensajes.
package account

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"vantare/core/internal/hubhost/strict"
	"vantare/core/internal/ipc"
	"vantare/core/internal/services"
)

const (
	tokenLimit    = 16 * 1024
	loginLifetime = 3 * time.Minute
	callbackRead  = 3 * time.Second
)

// OAuth es el descubrimiento ya validado; se guarda como "oauth-metadata".
type OAuth struct {
	Issuer        string `json:"issuer"`
	ClientID      string `json:"client_id"`
	Redirect      string `json:"redirect"`
	Authorization string `json:"authorization"`
	Token         string `json:"token"`
	Userinfo      string `json:"userinfo"`
}

// Matches comprueba que la caché sigue siendo de este issuer, cliente y redirect.
func (o *OAuth) Matches(issuer *url.URL, clientID string, redirect *url.URL) bool {
	if o.Issuer != issuer.String() || o.ClientID != clientID || o.Redirect != redirect.String() {
		return false
	}
	for _, endpoint := range []string{o.Authorization, o.Token, o.Userinfo} {
		u, err := services.ParseURL(endpoint)
		if err != nil || !services.SameOrigin(u, issuer) || !services.Plain(u) {
			return false
		}
	}
	return true
}

func wellKnown(h *services.Http, issuer *url.URL, into any) error {
	u, err := services.Join(issuer, ".well-known/openid-configuration")
	if err != nil {
		return err
	}
	response, err := h.Get(u, "", "")
	if err != nil {
		return err
	}
	if err := response.Success(); err != nil {
		return err
	}
	return response.JSON(into)
}

func sameIssuer(a, b string) bool {
	return strings.TrimRight(a, "/") == strings.TrimRight(b, "/")
}

// Discover pide la configuración OpenID y exige S256 y el mismo origen.
func Discover(h *services.Http, issuer *url.URL, clientID string, redirect *url.URL) (*OAuth, error) {
	if clientID == "" || len(clientID) > 256 || issuer.RawQuery != "" || issuer.ForceQuery {
		return nil, services.ErrUnconfigured
	}
	var document struct {
		Issuer        *string  `json:"issuer"`
		Authorization string   `json:"authorization_endpoint"`
		Token         string   `json:"token_endpoint"`
		Userinfo      string   `json:"userinfo_endpoint"`
		Methods       []string `json:"code_challenge_methods_supported"`
	}
	if err := wellKnown(h, issuer, &document); err != nil {
		return nil, err
	}
	if document.Issuer == nil || !sameIssuer(*document.Issuer, issuer.String()) || !slices.Contains(document.Methods, "S256") {
		return nil, services.ErrProtocol
	}
	var endpoints [3]string
	for i, raw := range []string{document.Authorization, document.Token, document.Userinfo} {
		u, err := services.ParseURL(raw)
		if err != nil || !services.SameOrigin(u, issuer) || !services.Plain(u) {
			return nil, services.ErrProtocol
		}
		endpoints[i] = u.String()
	}
	if redirect.Scheme != "http" || redirect.Hostname() != "127.0.0.1" || !services.Plain(redirect) {
		return nil, services.ErrUnconfigured
	}
	return &OAuth{issuer.String(), clientID, redirect.String(), endpoints[0], endpoints[1], endpoints[2]}, nil
}

// Identity es el dueño de la sesión.
type Identity struct {
	Issuer  string `json:"issuer"`
	Subject string `json:"subject"`
}

type session struct {
	Identity  Identity        `json:"identity"`
	ClientID  string          `json:"client_id"`
	Access    services.Secret `json:"access"`
	Refresh   services.Secret `json:"refresh"`
	ExpiresAt uint64          `json:"expires_at"`
}

const (
	savedSignedOut   = "SignedOut"
	savedSignedIn    = "SignedIn"
	savedNeedsSignIn = "NeedsSignIn"
)

// saved es el documento "account", con el formato del enum etiquetado de Rust.
type saved struct {
	State   string   `json:"state"`
	Version *uint8   `json:"version,omitempty"`
	Session *session `json:"session,omitempty"`
}

func (s *saved) valid() bool {
	switch s.State {
	case savedSignedOut:
		return s.Version == nil && s.Session == nil
	case savedSignedIn, savedNeedsSignIn:
		return s.Version != nil && s.Session != nil
	}
	return false
}

func document(state string, s session) saved {
	version := uint8(1)
	return saved{state, &version, &s}
}

type attempt struct {
	manualURL services.Secret
	socket    *net.TCPListener
	state     services.Secret
	verifier  services.Secret
	redirect  *url.URL
	deadline  time.Time
}

// Account es el único dueño de la sesión. No es seguro entre goroutines.
type Account struct {
	oauth       OAuth
	session     *session
	needsSignIn bool
	profile     *ipc.AccountProfile
	attempt     *attempt
	generation  uint64
	email       *login
	// El límite local de intentos sobrevive a «Volver» mientras viva el proceso.
	emailBlock uint64
}

// Format impide que un volcado accidental enseñe campos privados con secretos.
func (*Account) Format(f fmt.State, _ rune) { io.WriteString(f, "Account([redacted])") }

type grant struct {
	code, verifier, refresh, device services.Secret
	redirect                        string
}

// Exchange es un canje pendiente: lleva secretos y nunca sale del proceso.
type Exchange struct {
	oauth      OAuth
	generation uint64
	grant      grant
	previous   *Identity
}

func (Exchange) Format(f fmt.State, _ rune) { io.WriteString(f, "Exchange([redacted])") }

// Completion es un canje terminado, aún sin guardar.
type Completion struct {
	generation uint64
	session    session
	profile    ipc.AccountProfile
}

func (Completion) Format(f fmt.State, _ rune) { io.WriteString(f, "Completion([redacted])") }

// Identity es la cuenta que quedará al completar.
func (c *Completion) Identity() Identity { return c.session.Identity }

type userInfo struct {
	Sub        *string `json:"sub"`
	Name       *string `json:"name"`
	GivenName  *string `json:"given_name"`
	FamilyName *string `json:"family_name"`
	Picture    *string `json:"picture"`
	ImageURL   *string `json:"image_url"`
}

// Run hace un único intento contra el token endpoint.
func (e *Exchange) Run(h *services.Http, now uint64) (*Completion, error) {
	g := &e.grant
	var fields []services.Pair
	client := services.Pair{"client_id", e.oauth.ClientID}
	switch {
	case g.code != "":
		fields = []services.Pair{{"grant_type", "authorization_code"}, client,
			{"code", g.code.Expose()}, {"code_verifier", g.verifier.Expose()}, {"redirect_uri", g.redirect}}
	case g.device != "":
		fields = []services.Pair{{"grant_type", deviceGrant}, client, {"device_code", g.device.Expose()}}
	default:
		fields = []services.Pair{{"grant_type", "refresh_token"}, client, {"refresh_token", g.refresh.Expose()}}
	}
	refreshing := g.code == "" && g.device == ""
	endpoint, err := services.ParseURL(e.oauth.Token)
	if err != nil {
		return nil, services.ErrUnconfigured
	}
	response, err := h.PostForm(endpoint, fields)
	if err != nil {
		return nil, err
	}
	// RFC 6749 §5.2: refresh expirado o revocado, no un fallo de protocolo.
	var failure struct {
		Error *string `json:"error"`
	}
	if response.Status == 400 && response.JSON(&failure) == nil && failure.Error != nil {
		switch {
		case *failure.Error == "invalid_grant":
			return nil, services.ErrAuthentication
		// RFC 8628 §3.5: la aprobación aún no es visible o hay que ir más despacio.
		case *failure.Error == "authorization_pending" && g.device != "":
			return nil, services.ErrPending
		case *failure.Error == "slow_down" && g.device != "":
			return nil, services.ErrBusy
		}
	}
	// Un 403 no demuestra que la sesión protegida deba dejar de usarse.
	if refreshing && response.Status == 403 {
		return nil, services.ErrOffline
	}
	if err := response.Success(); err != nil {
		return nil, err
	}
	var tokens struct {
		Access    services.Secret  `json:"access_token"`
		Refresh   *services.Secret `json:"refresh_token"`
		TokenType string           `json:"token_type"`
		ExpiresIn uint64           `json:"expires_in"`
	}
	if err := response.JSON(&tokens); err != nil {
		return nil, err
	}
	if !strings.EqualFold(tokens.TokenType, "bearer") || tokens.ExpiresIn == 0 || tokens.ExpiresIn > 7*86400 ||
		tokens.Access == "" || len(tokens.Access) > tokenLimit {
		return nil, services.ErrProtocol
	}
	// En un refresh, un rechazo del perfil no invalida la sesión.
	profileFailure := func(err error) error {
		if refreshing && (errors.Is(err, services.ErrAuthentication) || errors.Is(err, services.ErrDenied)) {
			return services.ErrOffline
		}
		return err
	}
	info, err := fetchUserInfo(h, e.oauth.Userinfo, tokens.Access.Expose(), profileFailure)
	if err != nil {
		return nil, err
	}
	if *info.Sub == "" || len(*info.Sub) > 256 {
		return nil, profileFailure(services.ErrAuthentication)
	}
	identity := Identity{e.oauth.Issuer, *info.Sub}
	if e.previous != nil && *e.previous != identity {
		return nil, profileFailure(services.ErrAuthentication)
	}
	refresh := g.refresh
	switch {
	case tokens.Refresh != nil && *tokens.Refresh != "" && len(*tokens.Refresh) <= tokenLimit:
		refresh = *tokens.Refresh
	case tokens.Refresh != nil || !refreshing:
		return nil, services.ErrProtocol
	}
	profile := info.profile(h)
	expires := now + tokens.ExpiresIn
	if expires < now {
		return nil, services.ErrClock
	}
	return &Completion{e.generation, session{identity, e.oauth.ClientID, tokens.Access, refresh, expires}, profile}, nil
}

func fetchUserInfo(h *services.Http, endpoint, bearer string, rejected func(error) error) (*userInfo, error) {
	u, err := services.ParseURL(endpoint)
	if err != nil {
		return nil, services.ErrUnconfigured
	}
	response, err := h.Get(u, bearer, "")
	if err != nil {
		return nil, err
	}
	if err := response.Success(); err != nil {
		return nil, rejected(err)
	}
	var info userInfo
	if err := response.JSON(&info); err != nil {
		return nil, err
	}
	if info.Sub == nil {
		return nil, services.ErrProtocol
	}
	return &info, nil
}

func newGeneration() (uint64, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return 0, services.ErrStorage
	}
	return binary.LittleEndian.Uint64(b[:]), nil
}

// InMemory es un dueño de sesión que no restaura ni escribe cuenta ni perfil.
func InMemory(oauth OAuth) (*Account, error) {
	generation, err := newGeneration()
	if err != nil {
		return nil, err
	}
	return &Account{oauth: oauth, generation: generation}, nil
}

// Restore recupera la sesión protegida del mismo issuer y cliente.
func Restore(oauth OAuth, store services.Store) (*Account, error) {
	return RestoreAt(oauth, store, uint64(max(time.Now().UnixMilli(), 0)))
}

// RestoreAt es Restore con el reloj que fecha las copias apartadas.
func RestoreAt(oauth OAuth, store services.Store, atMillis uint64) (*Account, error) {
	var doc saved
	found, err := services.Recover(store, "account", atMillis, &doc, doc.valid)
	if err != nil {
		return nil, err
	}
	a, err := InMemory(oauth)
	if err != nil {
		return nil, err
	}
	if found && doc.State != savedSignedOut {
		if *doc.Version == 1 && doc.Session.Identity.Issuer == oauth.Issuer && doc.Session.ClientID == oauth.ClientID {
			a.session = doc.Session
			a.needsSignIn = doc.State == savedNeedsSignIn
		} else if err := store.QuarantineDated("account", atMillis); err != nil {
			return nil, err
		}
	}
	if a.session != nil {
		a.profile = restoreProfile(store, atMillis, a.session.Identity)
	}
	return a, nil
}

// CompleteInMemory adopta un canje sin guardarlo.
func (a *Account) CompleteInMemory(c *Completion) error {
	if c.generation != a.generation {
		return services.ErrCanceled
	}
	a.email = nil
	a.adopt(c.session, c.profile)
	return nil
}

func (a *Account) adopt(s session, profile ipc.AccountProfile) {
	a.session, a.needsSignIn, a.profile = &s, false, &profile
	a.generation++
}

// RevokeRefresh revoca como cliente público: sin secreto y sin access token.
func (a *Account) RevokeRefresh(h *services.Http) error {
	if a.session == nil {
		return nil
	}
	issuer, err := services.ParseURL(a.oauth.Issuer)
	if err != nil {
		return services.ErrUnconfigured
	}
	return revokeRefresh(h, issuer, a.oauth.ClientID, a.session.Refresh)
}

// ForgetInMemory olvida la sesión en memoria.
func (a *Account) ForgetInMemory() {
	a.CancelLogin()
	a.session, a.needsSignIn, a.profile = nil, false, nil
}

// RetireSavedSession revoca y borra las sesiones guardadas del antiguo cliente
// sin restaurar ninguna cuenta.
func RetireSavedSession(h *services.Http, store services.Store, issuer *url.URL, clientID string) error {
	err := store.RetireSession(func(raw []byte) error {
		var doc saved
		if strict.Unmarshal(raw, &doc) != nil || !doc.valid() {
			return services.ErrStorage
		}
		if doc.State == savedSignedOut {
			return nil
		}
		if *doc.Version != 1 || doc.Session.Identity.Issuer != issuer.String() || doc.Session.ClientID != clientID {
			return services.ErrStorage
		}
		return revokeRefresh(h, issuer, clientID, doc.Session.Refresh)
	})
	if err != nil {
		return err
	}
	return store.RetireCache("account-profile")
}

func revokeRefresh(h *services.Http, issuer *url.URL, clientID string, refresh services.Secret) error {
	if refresh == "" || len(refresh) > tokenLimit {
		return services.ErrStorage
	}
	endpoint, err := services.Join(issuer, "/oauth/token/revoke")
	if err != nil {
		return err
	}
	response, err := h.PostForm(endpoint, []services.Pair{
		{"client_id", clientID}, {"token", refresh.Expose()}, {"token_type_hint", "refresh_token"},
	})
	if err != nil {
		return err
	}
	var body struct {
		Error string `json:"error"`
	}
	if response.Status == 400 && response.JSON(&body) == nil {
		switch body.Error {
		case "invalid_token", "invalid_grant", "token_expired", "token_revoked":
			return nil
		}
	}
	return response.Success()
}

// NeedsSignIn: el refresh fue rechazado; identidad y licencia no son un logout.
func (a *Account) NeedsSignIn() bool { return a.needsSignIn }

// Session es el estado que se publica; no concede derechos.
func (a *Account) Session() ipc.AccountSession {
	switch {
	case a.LoginPending():
		return ipc.AccountSessionPending
	case a.needsSignIn:
		return ipc.AccountSessionNeedsSignIn
	case a.session != nil:
		return ipc.AccountSessionSignedIn
	}
	return ipc.AccountSessionSignedOut
}

// RequireSignIn bloquea en memoria aunque falle guardarlo.
func (a *Account) RequireSignIn(store services.Store) error {
	a.needsSignIn = true
	if a.session == nil {
		return services.ErrAuthentication
	}
	return store.Save("account", document(savedNeedsSignIn, *a.session))
}

// Identity es nil sin sesión.
func (a *Account) Identity() *Identity {
	if a.session == nil {
		return nil
	}
	identity := a.session.Identity
	return &identity
}

// Profile es de presentación; nil si no hay.
func (a *Account) Profile() *ipc.AccountProfile { return a.profile }

// ExpiresAt es la caducidad del access token; nil sin sesión.
func (a *Account) ExpiresAt() *uint64 {
	if a.session == nil {
		return nil
	}
	expires := a.session.ExpiresAt
	return &expires
}

// Bearer entrega el access token vigente.
func (a *Account) Bearer(now uint64) (string, error) {
	if a.needsSignIn || a.session == nil {
		return "", services.ErrAuthentication
	}
	if now >= a.session.ExpiresAt {
		return "", services.ErrExpired
	}
	return a.session.Access.Expose(), nil
}

// RefreshProfile vuelve a pedir el perfil sin tocar los tokens.
func (a *Account) RefreshProfile(h *services.Http, now uint64, store services.Store) error {
	bearer, err := a.Bearer(now)
	if err != nil {
		return err
	}
	info, err := fetchUserInfo(h, a.oauth.Userinfo, bearer, func(e error) error { return e })
	if err != nil {
		return err
	}
	if *info.Sub != a.session.Identity.Subject {
		return services.ErrAuthentication
	}
	profile := info.profile(h)
	if err := saveProfile(store, a.session.Identity, profile); err != nil {
		return err
	}
	a.profile = &profile
	return nil
}

// BeginLogin abre el puerto de vuelta y devuelve la URL de autorización.
func (a *Account) BeginLogin() (*url.URL, error) {
	// Un inicio explícito sustituye el anterior antes de reservar su puerto.
	a.CancelLogin()
	redirect, err := services.ParseURL(a.oauth.Redirect)
	if err != nil {
		return nil, services.ErrUnconfigured
	}
	port := 80
	if text := redirect.Port(); text != "" {
		if port, err = strconv.Atoi(text); err != nil {
			return nil, services.ErrUnconfigured
		}
	}
	socket, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port})
	if err != nil {
		return nil, services.ErrBusy
	}
	redirect.Host = net.JoinHostPort(redirect.Hostname(), strconv.Itoa(socket.Addr().(*net.TCPAddr).Port))
	state, err := services.RandomID()
	verifier, err2 := services.RandomID()
	authorize, err3 := services.ParseURL(a.oauth.Authorization)
	if err := errors.Join(err, err2, err3); err != nil {
		socket.Close()
		return nil, services.ErrStorage
	}
	challenge := sha256.Sum256([]byte(verifier))
	services.AppendQuery(authorize,
		services.Pair{"client_id", a.oauth.ClientID},
		services.Pair{"response_type", "code"},
		services.Pair{"scope", "openid profile offline_access"},
		services.Pair{"redirect_uri", redirect.String()},
		services.Pair{"state", state},
		services.Pair{"code_challenge", base64.RawURLEncoding.EncodeToString(challenge[:])},
		services.Pair{"code_challenge_method", "S256"},
	)
	a.attempt = &attempt{
		socket: socket, state: services.Secret(state), verifier: services.Secret(verifier),
		redirect: redirect, deadline: time.Now().Add(loginLifetime),
	}
	return authorize, nil
}

// OfferLoginLink conserva la URL para copiarla si no se abre el navegador.
func (a *Account) OfferLoginLink(u *url.URL) error {
	if a.attempt == nil {
		return services.ErrCanceled
	}
	a.attempt.manualURL = services.Secret(u.String())
	return nil
}

// LoginLink es la URL de un intento todavía vivo.
func (a *Account) LoginLink() (string, error) {
	if a.attempt == nil || !time.Now().Before(a.attempt.deadline) || a.attempt.manualURL == "" {
		return "", services.ErrCanceled
	}
	return a.attempt.manualURL.Expose(), nil
}

// LoginPending: hay un intento de navegador abierto.
func (a *Account) LoginPending() bool { return a.attempt != nil }

func (a *Account) dropAttempt() {
	if a.attempt != nil {
		a.attempt.socket.Close()
		a.attempt = nil
	}
}

// CancelLogin suelta el puerto e invalida los canjes pendientes.
func (a *Account) CancelLogin() {
	a.dropAttempt()
	a.email = nil
	a.generation++
}

// PollLogin atiende como mucho una vuelta del navegador; (nil, nil) si no llegó.
func (a *Account) PollLogin() (*Exchange, error) {
	at := a.attempt
	if at == nil {
		return nil, services.ErrCanceled
	}
	if !time.Now().Before(at.deadline) {
		a.dropAttempt()
		return nil, services.ErrCanceled
	}
	// Un plazo ya vencido no entrega ni las conexiones en cola: se da un margen.
	if at.socket.SetDeadline(time.Now().Add(10*time.Millisecond)) != nil {
		return nil, services.ErrProtocol
	}
	conn, err := at.socket.Accept()
	if errors.Is(err, os.ErrDeadlineExceeded) {
		return nil, nil
	}
	if err != nil {
		return nil, services.ErrProtocol
	}
	defer conn.Close()
	// Un solo plazo absoluto: un emisor local lento no retiene el servicio.
	if conn.SetDeadline(time.Now().Add(callbackRead)) != nil {
		return nil, services.ErrProtocol
	}
	request := make([]byte, 0, 1024)
	var one [1]byte
	for !strings.HasSuffix(string(request[max(len(request)-4, 0):]), "\r\n\r\n") && len(request) <= 8192 {
		if _, err := io.ReadFull(conn, one[:]); err != nil {
			return nil, services.ErrProtocol
		}
		request = append(request, one[0])
	}
	var code services.Secret
	switch {
	case len(request) > 8192:
		err = services.ErrTooLarge
	case !utf8.Valid(request):
		err = services.ErrProtocol
	default:
		code, err = callbackCode(string(request), at, a.oauth.Issuer)
	}
	// El navegador siempre recibe una página; sin respuesta muestra un error propio.
	status, body := "200 OK", "Sesión iniciada en Vantare. Puede cerrar esta ventana."
	switch {
	case errors.Is(err, services.ErrTooLarge):
		status, body = "413 Payload Too Large", "La solicitud de acceso es demasiado grande. Vuelva a la aplicación e inténtelo de nuevo."
	case err != nil:
		status, body = "400 Bad Request", "Vantare no pudo completar el inicio de sesión. Vuelva a la aplicación e inténtelo de nuevo."
	}
	if _, writeErr := fmt.Fprintf(conn, "HTTP/1.1 %s\r\nContent-Type: text/plain; charset=utf-8\r\nContent-Length: %d\r\nConnection: close\r\nCache-Control: no-store\r\n\r\n%s",
		status, len(body), body); writeErr != nil {
		return nil, services.ErrProtocol
	}
	if err != nil {
		return nil, err
	}
	a.dropAttempt()
	return &Exchange{
		oauth: a.oauth, generation: a.generation,
		grant: grant{code: code, verifier: at.verifier, redirect: at.redirect.String()},
	}, nil
}

// callbackCode valida la petición del redirect. Los parámetros extra se ignoran;
// iss (RFC 9207), si llega, debe ser el issuer.
func callbackCode(request string, at *attempt, issuer string) (services.Secret, error) {
	line, _, _ := strings.Cut(request, "\n")
	parts := strings.Fields(line)
	if len(parts) != 3 || parts[0] != "GET" || !strings.HasPrefix(parts[1], "/") || strings.HasPrefix(parts[1], "//") {
		return "", services.ErrProtocol
	}
	ref, err := url.Parse(parts[1])
	if err != nil {
		return "", services.ErrProtocol
	}
	callback := at.redirect.ResolveReference(ref)
	var state, code *string
	for _, pair := range services.QueryPairs(callback.RawQuery) {
		key, value := pair[0], pair[1]
		switch {
		case key == "state" && state == nil:
			state = &value
		case key == "code" && code == nil:
			code = &value
		case key == "state", key == "code", key == "error", key == "iss" && !sameIssuer(value, issuer):
			return "", services.ErrAuthentication
		}
	}
	if callback.EscapedPath() != at.redirect.EscapedPath() || state == nil || *state != at.state.Expose() ||
		code == nil || *code == "" || len(*code) > 4096 {
		return "", services.ErrAuthentication
	}
	return services.Secret(*code), nil
}

// Refresh prepara la renovación de la sesión actual.
func (a *Account) Refresh() (*Exchange, error) {
	if a.needsSignIn || a.session == nil {
		return nil, services.ErrAuthentication
	}
	previous := a.session.Identity
	return &Exchange{
		oauth: a.oauth, generation: a.generation,
		grant: grant{refresh: a.session.Refresh}, previous: &previous,
	}, nil
}

// Complete guarda el canje; uno anterior a un logout o a otro intento se rechaza.
func (a *Account) Complete(c *Completion, store services.Store) error {
	if c.generation != a.generation {
		return services.ErrCanceled
	}
	if err := saveProfile(store, c.session.Identity, c.profile); err != nil {
		return err
	}
	if err := store.Save("account", document(savedSignedIn, c.session)); err != nil {
		return err
	}
	// Se relee lo protegido solo tras la escritura atómica.
	var doc saved
	if err := services.Required(store, "account", &doc); err != nil {
		return err
	}
	if !doc.valid() || doc.State != savedSignedIn {
		return services.ErrStorage
	}
	a.email = nil
	a.adopt(*doc.Session, c.profile)
	return nil
}

// Logout olvida la sesión y deja la marca de salida en disco.
func (a *Account) Logout(store services.Store) error {
	a.ForgetInMemory()
	return ClearSaved(store)
}

// ClearSaved escribe una marca atómica: ningún refresh antiguo restaura la cuenta.
func ClearSaved(store services.Store) error {
	if err := store.Save("account", saved{State: savedSignedOut}); err != nil {
		return err
	}
	if err := store.Remove("account-profile"); err != nil {
		name := "Storage"
		var known services.Error
		if errors.As(err, &known) {
			name = known.Name()
		}
		fmt.Fprintln(os.Stderr, "account-logout: profile-cleanup="+name)
	}
	return nil
}

// Generation cambia con cada sesión nueva, logout o intento.
func (a *Account) Generation() uint64 { return a.generation }

// Authorized ejecuta una operación con el access token vigente.
func (a *Account) Authorized(now uint64, operation func(bearer string) error) error {
	bearer, err := a.Bearer(now)
	if err != nil {
		return err
	}
	return operation(bearer)
}
