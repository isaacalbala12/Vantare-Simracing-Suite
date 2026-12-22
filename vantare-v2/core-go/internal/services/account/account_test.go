package account

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"image"
	"image/png"
	"io"
	"net"
	"net/url"
	"strings"
	"testing"
	"time"

	"vantare/core/internal/ipc"
	"vantare/core/internal/services"
	. "vantare/core/internal/services/servicestest"
)

func testOAuth(s *Server, prefix string) OAuth {
	return OAuth{
		Issuer: s.Base.String(), ClientID: "public-fixture", Redirect: "http://127.0.0.1:0/callback",
		Authorization: s.URL(prefix + "authorize"), Token: s.URL(prefix + "token"), Userinfo: s.URL(prefix + "userinfo"),
	}
}

func fixture(t *testing.T, s *Server, store *Store) *Account {
	t.Helper()
	oauth := testOAuth(s, "")
	version := uint8(1)
	if err := store.Save("account", saved{savedSignedIn, &version, &session{
		Identity{oauth.Issuer, "user_fixture"}, oauth.ClientID, "fixture-access", "fixture-refresh", 1000,
	}}); err != nil {
		t.Fatal(err)
	}
	return restore(t, oauth, store)
}

func restore(t *testing.T, oauth OAuth, store *Store) *Account {
	t.Helper()
	a, err := Restore(oauth, store)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.CancelLogin)
	return a
}

func begin(t *testing.T, a *Account) url.Values {
	t.Helper()
	u, err := a.BeginLogin()
	if err != nil {
		t.Fatal(err)
	}
	return u.Query()
}

func dial(t *testing.T, redirect string) net.Conn {
	t.Helper()
	u, err := url.Parse(redirect)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := net.Dial("tcp", u.Host)
	if err != nil {
		t.Fatal(err)
	}
	conn.SetDeadline(time.Now().Add(3 * time.Second))
	t.Cleanup(func() { conn.Close() })
	return conn
}

func callback(t *testing.T, params url.Values, state string) net.Conn {
	t.Helper()
	if state == "" {
		state = params.Get("state")
	}
	conn := dial(t, params.Get("redirect_uri"))
	fmt.Fprintf(conn, "GET /callback?state=%s&code=local-generated-code HTTP/1.1\r\nHost: localhost\r\n\r\n", state)
	return conn
}

func poll(t *testing.T, a *Account) *Exchange {
	t.Helper()
	exchange, err := a.PollLogin()
	if err != nil || exchange == nil {
		t.Fatalf("callback: %v", err)
	}
	return exchange
}

func tokens(access, refresh string) Reply {
	return Reply{200, fmt.Sprintf(`{"access_token":%q,"refresh_token":%q,"expires_in":60,"token_type":"Bearer"}`, access, refresh)}
}

var user = Reply{200, `{"sub":"user_fixture"}`}

func form(t *testing.T, r Received) url.Values {
	t.Helper()
	values, err := url.ParseQuery(r.Body)
	if err != nil {
		t.Fatal(err)
	}
	return values
}

func TestOversizedCallbackGetsHTTPErrorAndKeepsAttempt(t *testing.T) {
	s, store := Start(t), NewStore()
	a := restore(t, testOAuth(s, ""), store)
	params := begin(t, a)
	conn := dial(t, params.Get("redirect_uri"))
	conn.Write(bytes.Repeat([]byte("x"), 8193))
	_, err := a.PollLogin()
	IsErr(t, err, services.ErrTooLarge)
	reply, _ := io.ReadAll(conn)
	if !strings.HasPrefix(string(reply), "HTTP/1.1 413 Payload Too Large\r\n") || !strings.Contains(string(reply), "Cache-Control: no-store") {
		t.Fatalf("%q", reply)
	}
	if !a.LoginPending() {
		t.Fatal("el intento válido sigue")
	}
	callback(t, params, "")
	poll(t, a)
}

func TestExplicitRestartReleasesTheFixedPort(t *testing.T) {
	s, store := Start(t), NewStore()
	free, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := free.Addr().String()
	free.Close()
	config := testOAuth(s, "")
	config.Redirect = "http://" + address + "/callback"
	a := restore(t, config, store)
	released := func(stage string) {
		l, err := net.Listen("tcp", address)
		if err != nil {
			t.Fatal(stage, err)
		}
		l.Close()
	}
	first := begin(t, a)
	callback(t, first, "wrong-state")
	_, err = a.PollLogin()
	IsErr(t, err, services.ErrAuthentication)
	restarted := begin(t, a)
	callback(t, first, "")
	_, err = a.PollLogin()
	IsErr(t, err, services.ErrAuthentication)
	callback(t, restarted, "")
	poll(t, a)
	released("intento completado")
	begin(t, a)
	a.attempt.deadline = time.Now()
	_, err = a.PollLogin()
	IsErr(t, err, services.ErrCanceled)
	if a.LoginPending() {
		t.Fatal("caducado")
	}
	released("intento caducado")
}

func TestManualLinkExpiresAndCancelCloses(t *testing.T) {
	s, store := Start(t), NewStore()
	a := restore(t, testOAuth(s, ""), store)
	offer := func() *url.URL {
		u, err := a.BeginLogin()
		if err != nil {
			t.Fatal(err)
		}
		if err := a.OfferLoginLink(u); err != nil {
			t.Fatal(err)
		}
		return u
	}
	u := offer()
	if link, err := a.LoginLink(); err != nil || link != u.String() {
		t.Fatal(err)
	}
	if exchange, err := a.PollLogin(); err != nil || exchange != nil {
		t.Fatal("sigue esperando", err)
	}
	a.attempt.deadline = time.Now()
	_, err := a.LoginLink()
	IsErr(t, err, services.ErrCanceled)
	_, err = a.PollLogin()
	IsErr(t, err, services.ErrCanceled)
	offer()
	a.CancelLogin()
	_, err = a.LoginLink()
	IsErr(t, err, services.ErrCanceled)
}

func TestCallbackWaitsForASlowBrowserAndAcceptsExtras(t *testing.T) {
	s, store := Start(t), NewStore()
	a := restore(t, testOAuth(s, ""), store)
	params := begin(t, a)
	conn := dial(t, params.Get("redirect_uri"))
	reply := make(chan string, 1)
	go func() {
		time.Sleep(300 * time.Millisecond) // hueco real entre conectar y enviar
		fmt.Fprintf(conn, "GET /callback?code=c&state=%s&iss=%s&scope=openid HTTP/1.1\r\nHost: x\r\n\r\n", params.Get("state"), s.Base)
		text, _ := io.ReadAll(conn)
		reply <- string(text)
	}()
	poll(t, a)
	if got := <-reply; !strings.HasPrefix(got, "HTTP/1.1 200 OK") {
		t.Fatal(got)
	}
}

func TestCallbackRejectsWrongRequests(t *testing.T) {
	cases := map[string]string{
		"POST":                "POST /callback?state=S&code=c HTTP/1.1",
		"absoluta":            "GET http://x/callback?state=S&code=c HTTP/1.1",
		"doble barra":         "GET //x/callback?state=S&code=c HTTP/1.1",
		"otra ruta":           "GET /other?state=S&code=c HTTP/1.1",
		"state repetido":      "GET /callback?state=S&code=c&state=S HTTP/1.1",
		"error del proveedor": "GET /callback?state=S&code=c&error=access_denied HTTP/1.1",
		"issuer ajeno":        "GET /callback?state=S&code=c&iss=https://other.invalid HTTP/1.1",
		"sin código":          "GET /callback?state=S&code= HTTP/1.1",
		"código desmesurado":  "GET /callback?state=S&code=" + strings.Repeat("c", 4097) + " HTTP/1.1",
		"sin versión de HTTP": "GET /callback?state=S&code=c",
	}
	for name, line := range cases {
		s, store := Start(t), NewStore()
		a := restore(t, testOAuth(s, ""), store)
		params := begin(t, a)
		conn := dial(t, params.Get("redirect_uri"))
		fmt.Fprintf(conn, "%s\r\n\r\n", strings.ReplaceAll(line, "=S", "="+params.Get("state")))
		if exchange, err := a.PollLogin(); err == nil || exchange != nil {
			t.Error(name, "aceptada")
		}
		if !a.LoginPending() {
			t.Error(name, "consumió el intento")
		}
		a.CancelLogin()
	}
}

func TestPKCERefreshRestoreLogoutAndLateCompletion(t *testing.T) {
	s, store := Start(t,
		tokens("access-1", "refresh-1"),
		Reply{200, `{"sub":"user_fixture","name":"Isaac Fixture","picture":"file:///private.png"}`},
		tokens("access-2", "refresh-2"), user,
	), NewStore()
	h := HTTP(t)
	config := testOAuth(s, "")
	a := restore(t, config, store)
	params := begin(t, a)
	callback(t, params, "wrong-state")
	_, err := a.PollLogin()
	IsErr(t, err, services.ErrAuthentication)
	callback(t, params, "")
	completion, err := poll(t, a).Run(h, 100)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Complete(completion, store); err != nil {
		t.Fatal(err)
	}
	if a.Identity().Subject != "user_fixture" || a.Profile().Name != "Isaac Fixture" || a.Profile().ImageURL != nil {
		t.Fatal("perfil")
	}
	if bearer, err := a.Bearer(159); err != nil || bearer != "access-1" {
		t.Fatal(err)
	}
	_, err = a.Bearer(160)
	IsErr(t, err, services.ErrExpired)
	exchange := form(t, s.Requests()[0])
	challenge := sha256.Sum256([]byte(exchange.Get("code_verifier")))
	if exchange.Get("grant_type") != "authorization_code" || exchange.Has("client_secret") ||
		base64.RawURLEncoding.EncodeToString(challenge[:]) != params.Get("code_challenge") {
		t.Fatal("PKCE")
	}
	if *restore(t, config, store).ExpiresAt() != 160 {
		t.Fatal("restaurada")
	}
	refresh, err := a.Refresh()
	if err != nil {
		t.Fatal(err)
	}
	late, err := refresh.Run(h, 150)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Logout(store); err != nil {
		t.Fatal(err)
	}
	IsErr(t, a.Complete(late, store), services.ErrCanceled)
	if restore(t, config, store).Identity() != nil || string(store.Docs["account"]) != `{"state":"SignedOut"}` {
		t.Fatal("la marca de salida", string(store.Docs["account"]))
	}
	_, err = a.Bearer(100)
	if err == nil {
		t.Fatal("sin sesión")
	}
}

func TestDocumentsKeepTheRustShape(t *testing.T) {
	s, store := Start(t, tokens("a", "r"), user), NewStore()
	a := fixture(t, s, store)
	refresh, _ := a.Refresh()
	completion, err := refresh.Run(HTTP(t), 900)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Complete(completion, store); err != nil {
		t.Fatal(err)
	}
	issuer := s.Base.String()
	want := `{"state":"SignedIn","version":1,"session":{"identity":{"issuer":"` + issuer + `","subject":"user_fixture"},"client_id":"public-fixture","access":"a","refresh":"r","expires_at":960}}`
	if got := string(store.Docs["account"]); got != want {
		t.Fatal(got)
	}
	want = `{"identity":{"issuer":"` + issuer + `","subject":"user_fixture"},"profile":{"name":"","image_url":null,"image_jpeg":null}}`
	if got := string(store.Docs["account-profile"]); got != want {
		t.Fatal(got)
	}
	for _, private := range []any{a, refresh, completion, *a.session} {
		text := fmt.Sprintf("%v %+v %#v", private, private, private)
		if strings.Contains(text, "fixture-refresh") || strings.Contains(text, `"r"`) || strings.Contains(text, "{r}") {
			t.Fatal("secreto impreso", text)
		}
	}
}

func TestDiscovery(t *testing.T) {
	cases := []struct {
		name, token string
		methods     string
		ok          bool
	}{
		{"válido", "token", `["S256"]`, true},
		{"token de otro origen", "https://other.invalid/token", `["S256"]`, false},
		{"sin S256", "token", `["plain"]`, false},
		{"token con consulta", "token?x=1", `["S256"]`, false},
	}
	for _, c := range cases {
		s := Start(t)
		token := c.token
		if !strings.HasPrefix(token, "https") {
			token = s.URL(token)
		}
		s.Script(Reply{200, fmt.Sprintf(`{"issuer":%q,"authorization_endpoint":%q,"token_endpoint":%q,"userinfo_endpoint":%q,"code_challenge_methods_supported":%s}`,
			s.Base, s.URL("authorize"), token, s.URL("userinfo"), c.methods)})
		redirect, _ := services.ParseURL("http://127.0.0.1:0/callback")
		_, err := Discover(HTTP(t), s.Base, "fixture", redirect)
		if (err == nil) != c.ok {
			t.Error(c.name, err)
		}
	}
}

func TestOAuthCacheIsBoundToIssuerClientAndRedirect(t *testing.T) {
	parse := func(v string) *url.URL {
		u, err := services.ParseURL(v)
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	issuer, redirect := parse("https://clerk.vantare.app/"), parse("http://127.0.0.1:47813/callback")
	oauth := OAuth{issuer.String(), "public-production-client", redirect.String(),
		"https://clerk.vantare.app/oauth/authorize", "https://clerk.vantare.app/oauth/token", "https://clerk.vantare.app/oauth/userinfo"}
	dev := parse("https://fixture.clerk.accounts.dev/")
	if !oauth.Matches(issuer, oauth.ClientID, redirect) || oauth.Matches(dev, oauth.ClientID, redirect) ||
		oauth.Matches(issuer, "other", redirect) || oauth.Matches(issuer, oauth.ClientID, parse("http://127.0.0.1:47814/callback")) {
		t.Fatal("caché")
	}
	oauth.Token = dev.String() + "oauth/token"
	if oauth.Matches(issuer, oauth.ClientID, redirect) {
		t.Fatal("endpoint ajeno")
	}
}

func TestDevelopmentSessionIsNeverRestoredAsProduction(t *testing.T) {
	for _, changeClient := range []bool{false, true} {
		s, store := Start(t), NewStore()
		a := fixture(t, s, store)
		production := a.oauth
		if changeClient {
			production.ClientID = "public-production-client"
		} else {
			production.Issuer = "https://clerk.vantare.app/"
		}
		restored := restore(t, production, store)
		_, err := restored.Bearer(1)
		if restored.Identity() != nil || len(store.Aside) != 1 {
			t.Fatal("no se apartó")
		}
		IsErr(t, err, services.ErrAuthentication)
	}
}

func TestDamagedSessionIsQuarantined(t *testing.T) {
	for _, damaged := range []string{`{`, `{"state":"SignedIn"}`, `{"state":"SignedOut","version":1}`, `{"state":"Other"}`} {
		s, store := Start(t), NewStore()
		store.Docs["account"] = []byte(damaged)
		if restore(t, testOAuth(s, ""), store).Identity() != nil || len(store.Aside) != 1 {
			t.Error(damaged)
		}
	}
}

func TestFailedRefreshIsNotRetriedAndSubjectCannotChange(t *testing.T) {
	s, store := Start(t, Reply{429, "{}"}, tokens("x", "y"), Reply{200, `{"sub":"different_user"}`}), NewStore()
	a := fixture(t, s, store)
	h := HTTP(t)
	for i := 1; i <= 2; i++ {
		refresh, err := a.Refresh()
		if err != nil {
			t.Fatal(err)
		}
		_, err = refresh.Run(h, 99)
		IsErr(t, err, services.ErrOffline)
	}
	if a.Identity().Subject != "user_fixture" || len(s.Requests()) != 3 {
		t.Fatal("peticiones", len(s.Requests()))
	}
}

func TestRefreshFailureClasses(t *testing.T) {
	cases := []struct {
		reply Reply
		want  error
	}{
		{Reply{400, `{"error":"invalid_grant"}`}, services.ErrAuthentication},
		{Reply{400, `{"error":"invalid_request"}`}, services.ErrProtocol},
		{Reply{400, `nope`}, services.ErrProtocol},
		{Reply{401, `{}`}, services.ErrAuthentication},
		{Reply{403, `{}`}, services.ErrOffline},
		{Reply{500, `{}`}, services.ErrOffline},
		{Reply{302, `{}`}, services.ErrProtocol},
		{Reply{200, `{"access_token":"a","expires_in":0,"token_type":"Bearer"}`}, services.ErrProtocol},
		{Reply{200, `{"access_token":"a","expires_in":700000,"token_type":"Bearer"}`}, services.ErrProtocol},
		{Reply{200, `{"access_token":"a","expires_in":60,"token_type":"mac"}`}, services.ErrProtocol},
		{Reply{200, `{"access_token":"a","refresh_token":"","expires_in":60,"token_type":"Bearer"}`}, services.ErrProtocol},
		{Reply{200, strings.Repeat("x", services.ResponseLimit+1)}, services.ErrTooLarge},
	}
	for _, c := range cases {
		s, store := Start(t, c.reply, user), NewStore()
		refresh, err := fixture(t, s, store).Refresh()
		if err != nil {
			t.Fatal(err)
		}
		_, err = refresh.Run(HTTP(t), 99)
		if err != c.want {
			t.Errorf("%d %.60s: %v, quería %v", c.reply[0], c.reply[1], err, c.want)
		}
	}
}

func TestRotationIsProtectedBeforeRestart(t *testing.T) {
	s, store := Start(t, tokens("access-new", "refresh-new"), user), NewStore()
	a := fixture(t, s, store)
	refresh, _ := a.Refresh()
	completion, err := refresh.Run(HTTP(t), 900)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Complete(completion, store); err != nil {
		t.Fatal(err)
	}
	restored := restore(t, a.oauth, store)
	if bearer, _ := restored.Bearer(950); bearer != "access-new" || restored.session.Refresh != "refresh-new" || *restored.ExpiresAt() != 960 {
		t.Fatal("rotación")
	}
}

func TestProfileRefreshKeepsTokensAndCannotSwitchIdentity(t *testing.T) {
	s, store := Start(t,
		Reply{200, `{"sub":"user_fixture","given_name":"Élise","family_name":"Fixture","image_url":"https://evil.invalid/photo"}`},
		Reply{200, `{"sub":"another_user","name":"Impostor"}`},
		Reply{500, "{}"},
	), NewStore()
	a := fixture(t, s, store)
	h := HTTP(t)
	before := string(store.Docs["account"])
	generation := a.generation
	if err := a.RefreshProfile(h, 100, store); err != nil {
		t.Fatal(err)
	}
	if a.Profile().Name != "Élise Fixture" || a.Profile().ImageURL != nil || a.generation != generation ||
		string(store.Docs["account"]) != before || s.Requests()[0].URI != "/userinfo" {
		t.Fatal("el perfil no toca tokens")
	}
	IsErr(t, a.RefreshProfile(h, 100, store), services.ErrAuthentication)
	IsErr(t, a.RefreshProfile(h, 100, store), services.ErrOffline)
	restored := restore(t, a.oauth, store)
	if a.Profile().Name != "Élise Fixture" || restored.Profile().Name != "Élise Fixture" {
		t.Fatal("conservado")
	}
	if err := restored.Logout(store); err != nil || restored.Profile() != nil {
		t.Fatal(err)
	}
	if _, ok := store.Docs["account-profile"]; ok {
		t.Fatal("perfil borrado")
	}
}

func TestNeedsSignInIsDurableUntilFreshLogin(t *testing.T) {
	s, store := Start(t), NewStore()
	a := fixture(t, s, store)
	if err := a.RequireSignIn(store); err != nil {
		t.Fatal(err)
	}
	check := func(a *Account) {
		t.Helper()
		if !a.NeedsSignIn() || a.Identity().Subject != "user_fixture" || *a.ExpiresAt() != 1000 || a.Session() != ipc.AccountSessionNeedsSignIn {
			t.Fatal("estado")
		}
		_, err := a.Refresh()
		IsErr(t, err, services.ErrAuthentication)
		_, err = a.Bearer(100)
		IsErr(t, err, services.ErrAuthentication)
	}
	check(a)
	restored := restore(t, a.oauth, store)
	check(restored)
	fresh := *restored.session
	fresh.ExpiresAt, fresh.Access, fresh.Refresh = 2000, "fresh-access", "fresh-refresh"
	if err := restored.Complete(&Completion{generation: restored.generation, session: fresh}, store); err != nil {
		t.Fatal(err)
	}
	if _, err := restored.Bearer(100); err != nil || restored.NeedsSignIn() {
		t.Fatal(err)
	}
	if last := restore(t, a.oauth, store); last.NeedsSignIn() || *last.ExpiresAt() != 2000 || len(s.Requests()) != 0 {
		t.Fatal("persistida sin red")
	}
}

func TestProfilePhotoHostsAndCache(t *testing.T) {
	for _, bad := range []string{"http://img.clerk.com/x", "file:///avatar.png", "https://127.0.0.1/x",
		"https://img.clerk.com.evil.invalid/x", "https://user@img.clerk.com/x", "https://img.clerk.com:444/x",
		"https://img.clerk.com/x#fragment"} {
		if _, ok := imageURL(bad); ok {
			t.Error(bad)
		}
	}
	for _, good := range []string{"https://img.clerk.com/photo", "https://images.clerk.dev/photo"} {
		if _, ok := imageURL(good); !ok {
			t.Error(good)
		}
	}
	store := NewStore()
	identity := Identity{"https://clerk.fixture.invalid/", "user_fixture"}
	if restoreProfile(store, 1, identity) != nil {
		t.Fatal("vacía")
	}
	if err := saveProfile(store, identity, ipc.AccountProfile{Name: "Perfil guardado"}); err != nil {
		t.Fatal(err)
	}
	if restoreProfile(store, 1, identity).Name != "Perfil guardado" ||
		restoreProfile(store, 1, Identity{identity.Issuer, "another"}) != nil ||
		restoreProfile(store, 1, Identity{"https://another.invalid/", identity.Subject}) != nil {
		t.Fatal("ligada a la identidad")
	}
	store.Docs["account-profile"] = []byte(`{"invalid":true}`)
	if restoreProfile(store, 1, identity) != nil {
		t.Fatal("corrupta")
	}
}

func TestBoundedThumbnail(t *testing.T) {
	var source bytes.Buffer
	png.Encode(&source, image.NewRGBA(image.Rect(0, 0, 200, 100)))
	text, err := thumbnail(source.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	small, _ := base64.StdEncoding.DecodeString(text)
	config, format, err := image.DecodeConfig(bytes.NewReader(small))
	if err != nil || format != "jpeg" || config.Width != 128 || config.Height != 64 || len(small) > 24*1024 {
		t.Fatal(config, format, err)
	}
	if _, err := thumbnail([]byte("not an image")); err == nil {
		t.Fatal("corrupta")
	}
	source.Reset()
	png.Encode(&source, image.NewRGBA(image.Rect(0, 0, 1025, 1)))
	if _, err := thumbnail(source.Bytes()); err == nil {
		t.Fatal("desmesurada")
	}
}

func TestMemoryLoginNeverWrites(t *testing.T) {
	s := Start(t,
		tokens("first", "first-refresh"), user, tokens("second", "second-refresh"), user, Reply{200, ""})
	h := HTTP(t)
	a, err := InMemory(testOAuth(s, ""))
	if err != nil {
		t.Fatal(err)
	}
	callback(t, begin(t, a), "")
	completion, err := poll(t, a).Run(h, 900)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.CompleteInMemory(completion); err != nil {
		t.Fatal(err)
	}
	refresh, _ := a.Refresh()
	if completion, err = refresh.Run(h, 950); err != nil {
		t.Fatal(err)
	}
	if err := a.CompleteInMemory(completion); err != nil {
		t.Fatal(err)
	}
	if bearer, _ := a.Bearer(950); bearer != "second" {
		t.Fatal("acceso")
	}
	if err := a.RevokeRefresh(h); err != nil {
		t.Fatal(err)
	}
	a.ForgetInMemory()
	requests := s.Requests()
	if a.Identity() != nil || len(requests) != 5 || requests[4].URI != "/oauth/token/revoke" ||
		form(t, requests[4]).Get("token") != "second-refresh" || form(t, requests[4]).Get("client_id") != "public-fixture" {
		t.Fatal("revocación")
	}
}

func TestRevocationAcceptsDeadTokensOnly(t *testing.T) {
	for _, code := range []string{"invalid_token", "invalid_grant", "token_expired", "token_revoked", "invalid_client"} {
		s, store := Start(t, Reply{400, `{"error":"` + code + `"}`}), NewStore()
		err := fixture(t, s, store).RevokeRefresh(HTTP(t))
		if (err == nil) != (code != "invalid_client") || len(s.Requests()) != 1 {
			t.Error(code, err)
		}
	}
}

func TestRetirementRevokesBeforeRemoving(t *testing.T) {
	s, store := Start(t, Reply{503, "{}"}, Reply{200, ""}), NewStore()
	a := fixture(t, s, store)
	store.QuarantineDated("account", 100)
	store.Docs["account-profile"] = []byte(`{}`)
	h := HTTP(t)
	IsErr(t, RetireSavedSession(h, store, s.Base, a.oauth.ClientID), services.ErrOffline)
	if len(store.Aside) != 1 || store.Docs["account-profile"] == nil {
		t.Fatal("se conserva")
	}
	// Otro cliente nunca revoca este grant.
	IsErr(t, RetireSavedSession(h, store, s.Base, "gestion-other-fixture"), services.ErrStorage)
	if err := RetireSavedSession(h, store, s.Base, a.oauth.ClientID); err != nil {
		t.Fatal(err)
	}
	requests := s.Requests()
	values := form(t, requests[1])
	if len(store.Aside)+len(store.Docs) != 0 || len(requests) != 2 || requests[1].Header.Get("Authorization") != "" ||
		values.Get("token") != "fixture-refresh" || values.Get("token_type_hint") != "refresh_token" {
		t.Fatal("retirada")
	}
	// Un documento dañado ni llama a Clerk ni se borra.
	store.Docs["account"] = []byte(`{"damaged":"x"}`)
	IsErr(t, RetireSavedSession(h, store, s.Base, a.oauth.ClientID), services.ErrStorage)
	if store.Docs["account"] == nil || len(s.Requests()) != 2 {
		t.Fatal("evidencia")
	}
}
