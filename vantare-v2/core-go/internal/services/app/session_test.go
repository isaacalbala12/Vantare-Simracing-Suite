package app

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"vantare/core/internal/ipc"
	"vantare/core/internal/services"
	. "vantare/core/internal/services/servicestest"
)

// document es el archivo protegido de un almacén de cuenta.
func document(t *testing.T, a *App, name string) string {
	t.Helper()
	found, err := filepath.Glob(filepath.Join(a.root, "*", name+".dpapi"))
	if err != nil || len(found) != 1 {
		t.Fatal(name, found, err)
	}
	return found[0]
}

// reopen es otro proceso sobre los mismos archivos.
func reopen(t *testing.T, a *App, s *Server, now uint64) *App {
	t.Helper()
	a.Close()
	next := WithClock(build(t, s), a.root, clockAt(now))
	next.http.EnableLoopbackForTest()
	next.openBrowser = func(string) error { return services.ErrBrowserUnavailable }
	t.Cleanup(next.Close)
	return next
}

func discovery(s *Server) Reply {
	return Reply{200, `{"issuer":"` + s.Base.String() + `","authorization_endpoint":"` + s.URL("authorize") + `","token_endpoint":"` + s.URL("token") +
		`","userinfo_endpoint":"` + s.URL("userinfo") + `","code_challenge_methods_supported":["S256"]}`}
}

func TestCorruptAccountDocumentsRecoverAndLogoutWithoutDiscovery(t *testing.T) {
	for _, damaged := range []string{"account", "oauth-metadata"} {
		for _, logoutFirst := range []bool{true, false} {
			s := Start(t)
			a := fixtureApp(t, s, "user_fixture", 100)
			path := document(t, a, damaged)
			broken := []byte("fixture-unreadable-dpapi")
			a = reopen(t, a, s, 100)
			os.WriteFile(path, broken, 0o600)
			if !logoutFirst {
				if damaged == "oauth-metadata" {
					s.Script(discovery(s))
				}
				reply := a.Handle(command(ipc.ServicesCommandAccountPoll))
				if reply.Pending || reply.Error != nil || reply.SignedIn != (damaged == "oauth-metadata") {
					t.Fatal(damaged, reply)
				}
			}
			before := len(s.Requests())
			c := startCore(t)
			a.AttachCore(c.link)
			reply := a.Handle(command(ipc.ServicesCommandLogout))
			if reply.SignedIn || reply.Error != nil || reply.Result != ipc.ServicesReplyAccount || len(s.Requests()) != before {
				t.Fatal(damaged, logoutFirst, reply)
			}
			archived, _ := filepath.Glob(filepath.Join(filepath.Dir(path), damaged+"-100000-*.corrupto"))
			if len(archived) != 1 {
				t.Fatal(archived)
			}
			if data, _ := os.ReadFile(archived[0]); string(data) != string(broken) {
				t.Fatal("copia alterada")
			}
		}
	}
}

func TestRedirectChangeRediscoversKeepingTheSession(t *testing.T) {
	s := Start(t)
	a := fixtureApp(t, s, "user_fixture", 100)
	old := metadata(s)
	old.Redirect = "http://127.0.0.1:0/old-callback"
	a.store.Save("oauth-metadata", old)
	path := document(t, a, "account")
	before, _ := os.ReadFile(path)
	a = reopen(t, a, s, 100)
	s.Script(discovery(s))
	for range 2 {
		if err := a.ensureAccount(); err != nil || a.identity() == nil {
			t.Fatal(err)
		}
	}
	after, _ := os.ReadFile(path)
	aside, _ := filepath.Glob(filepath.Join(filepath.Dir(path), "oauth-metadata-*.corrupto"))
	if string(before) != string(after) || len(aside) != 1 || len(s.Requests()) != 1 || s.Requests()[0].URI != "/.well-known/openid-configuration" {
		t.Fatal(aside, s.Requests())
	}
}

func TestPollAndLicenseStatusNeverUseTheNetwork(t *testing.T) {
	s := Start(t)
	a := fixtureApp(t, s, "user_fixture", 100)
	for range 3 {
		if reply := a.Handle(command(ipc.ServicesCommandAccountPoll)); !reply.SignedIn || reply.Pending {
			t.Fatal(reply)
		}
	}
	// El reloj falla antes de cualquier HTTP.
	a.clock = func() (uint64, error) { return 0, services.ErrCanceled }
	if reply := a.Handle(command(ipc.ServicesCommandAccountRenew)); reply.Error == nil || *reply.Error != services.ErrCanceled.Error() || len(s.Requests()) != 0 {
		t.Fatal(reply)
	}
}

func TestAutomaticRenewalWithoutIdentityStaysSignedOut(t *testing.T) {
	s := Start(t)
	a := fixtureApp(t, s, "", 100)
	a.AttachCore(startCore(t).link)
	reply := a.Handle(command(ipc.ServicesCommandLicenseRenewAutomatic))
	if reply.Result != ipc.ServicesReplyLicenseFailure || len(s.Requests()) != 0 || a.identity() != nil || a.account.NeedsSignIn() {
		t.Fatal(reply)
	}
}

func TestNeedsSignInKeepsEverythingUntilAFreshLoginOrAnAcknowledgedLogout(t *testing.T) {
	s := Start(t, Reply{400, `{"error":"invalid_grant"}`})
	a := fixtureApp(t, s, "user_fixture", 1000)
	c := startCore(t)
	a.AttachCore(c.link)
	a.Handle(command(ipc.ServicesCommandAccountRenew))
	before := saved(t, a)
	// Liberar el dispositivo sin sesión no toca nada ni sale a la red.
	reply := a.Handle(command(ipc.ServicesCommandDeviceReset))
	if reply.Result != ipc.ServicesReplyError || reply.Message != services.ErrAuthentication.Error() || saved(t, a) != before ||
		len(s.Requests()) != 1 || len(c.names()) != 0 {
		t.Fatal(reply, c.names())
	}
	// Un intento nuevo enseña su progreso, no el error antiguo.
	a.openBrowser = func(string) error { return nil }
	if reply = a.Handle(command(ipc.ServicesCommandAccountBegin)); !reply.Pending || reply.Error != nil || reply.Message != "Complete el inicio de sesión en el navegador" {
		t.Fatal(reply)
	}
	a.Handle(command(ipc.ServicesCommandAccountCancel))
	// La misma identidad vuelve a entrar: no se revoca.
	s.Script(tokenReply, userReply)
	var login string
	a.openBrowser = func(u string) error { login = u; return nil }
	a.Handle(command(ipc.ServicesCommandAccountBegin))
	callback(t, login)
	if reply = a.Handle(command(ipc.ServicesCommandAccountPoll)); !reply.SignedIn || a.account.NeedsSignIn() || len(c.names()) != 0 {
		t.Fatal(reply, c.names())
	}
	// Salir desde NeedsSignIn sigue exigiendo el ACK.
	a.account.RequireSignIn(a.store)
	before = saved(t, a)
	c.reject[ipc.ControlCommandInvalidate] = ipc.Rejected
	a.Handle(command(ipc.ServicesCommandLogout))
	if saved(t, a) != before {
		t.Fatal("sin ACK no se toca")
	}
	delete(c.reject, ipc.ControlCommandInvalidate)
	a.Handle(command(ipc.ServicesCommandLogout))
	if saved(t, a) != `{"state":"SignedOut"}` || a.identity() != nil {
		t.Fatal(saved(t, a))
	}
}

func TestProfileRefreshFailuresKeepTheSession(t *testing.T) {
	for _, atToken := range []bool{true, false} {
		for _, c := range []struct {
			status int
			body   string
		}{{400, `{"error":"invalid_grant"}`}, {401, "{}"}, {403, "{}"}, {429, "{}"}, {503, "{}"}} {
			s := Start(t, Reply{c.status, c.body})
			now := uint64(100)
			if atToken {
				now = 1000
			}
			a := fixtureApp(t, s, "user_fixture", now)
			core := startCore(t)
			a.AttachCore(core.link)
			reply := a.Handle(command(ipc.ServicesCommandAccountProfileRefresh))
			needs := atToken && (c.status == 400 || c.status == 401)
			message := "No se pudo actualizar el perfil; la sesión sigue abierta."
			if needs {
				message = "Vuelve a iniciar sesión para usar los servicios de tu cuenta."
			}
			if reply.Message != message || reply.SignedIn == needs || reply.Error == nil || *reply.ExpiresAt != 1000 ||
				len(core.names()) != 0 || len(s.Requests()) != 1 {
				t.Error(atToken, c.status, reply.Message, reply.SignedIn)
			}
		}
	}
	// Tras renovar bien, un userinfo rechazado sigue siendo pasajero.
	for _, after := range []Reply{{403, "{}"}, {401, "{}"}} {
		s := Start(t, tokenReply, after)
		a := fixtureApp(t, s, "user_fixture", 1000)
		a.AttachCore(startCore(t).link)
		reply := a.Handle(command(ipc.ServicesCommandAccountRenew))
		if !reply.SignedIn || reply.Message != services.ErrOffline.Error() || strings.Contains(saved(t, a), "NeedsSignIn") {
			t.Error(after, reply.Message)
		}
	}
}

func TestDeviceResetNeedsTheACKBeforeCallingTheServer(t *testing.T) {
	const account = `{"version":1,"account_id":"550e8400-e29b-41d4-a716-446655440000","data_access_token":"data-fixture","expires_at":160}`
	for _, rejected := range []bool{true, false} {
		s := Start(t, Reply{200, account}, Reply{200, "null"})
		a := fixtureApp(t, s, "user_fixture", 100)
		authorize, _ := services.ParseURL(s.URL("functions/v1/native-account-authorize"))
		a.bridge = bridgeTo(s, authorize)
		c := startCore(t)
		a.AttachCore(c.link)
		if rejected {
			c.reject[ipc.ControlCommandInvalidate] = ipc.Rejected
		}
		reply := a.Handle(command(ipc.ServicesCommandDeviceReset))
		if rejected {
			if reply.Result != ipc.ServicesReplyError || len(s.Requests()) != 1 {
				t.Fatal(reply, s.Requests())
			}
		} else if reply.Message != "Dispositivo liberado; solicite una credencial nueva" || s.Requests()[1].URI != "/rest/v1/rpc/reset_active_device" ||
			!slices.Equal(c.names(), []string{ipc.ControlCommandInvalidate, ipc.ControlCommandRead}) {
			t.Fatal(reply, c.names())
		}
	}
}

func TestCallbackErrorKeepsPendingAndExchangeErrorClearsIt(t *testing.T) {
	s := Start(t, Reply{503, "{}"})
	a := fixtureApp(t, s, "", 100)
	var login string
	a.openBrowser = func(u string) error { login = u; return nil }
	a.Handle(command(ipc.ServicesCommandAccountBegin))
	callback(t, strings.Replace(login, "state=", "state=x", 1))
	if reply := a.Handle(command(ipc.ServicesCommandAccountPoll)); !reply.Pending || reply.Error == nil || *reply.Error != services.ErrAuthentication.Error() {
		t.Fatal(reply)
	}
	callback(t, login)
	if reply := a.Handle(command(ipc.ServicesCommandAccountPoll)); reply.Pending || *reply.Error != services.ErrOffline.Error() || reply.SignedIn {
		t.Fatal(reply)
	}
}

func TestLogoutFailsOnlyIfTheSignOutMarkCannotBeWritten(t *testing.T) {
	for _, c := range []struct {
		blocked  string
		succeeds bool
	}{{"account-profile", true}, {"account", false}} {
		s := Start(t)
		a := fixtureApp(t, s, "user_fixture", 100)
		a.store.Save("account-profile", map[string]int{})
		core := startCore(t)
		a.AttachCore(core.link)
		// Un directorio con algo dentro impide reemplazar o borrar el archivo.
		path := filepath.Join(filepath.Dir(document(t, a, "account")), c.blocked+".dpapi")
		os.Remove(path)
		os.MkdirAll(filepath.Join(path, "x"), 0o700)
		reply := a.Handle(command(ipc.ServicesCommandLogout))
		ok := reply.Result == ipc.ServicesReplyAccount && reply.Error == nil
		if ok != c.succeeds || !slices.Equal(core.names(), []string{ipc.ControlCommandInvalidate}) {
			t.Error(c.blocked, reply)
		}
	}
}

func TestLogoutEndsTheEmailSession(t *testing.T) {
	s := Start(t)
	s.Client = "fixture-client-token"
	a := fixtureApp(t, s, "", 100)
	s.Script(Reply{200, `{"issuer":"` + s.Base.String() + `","device_authorization_endpoint":"` + s.URL("oauth/device_authorization") + `","grant_types_supported":["urn:ietf:params:oauth:grant-type:device_code"]}`},
		Reply{200, "{}"},
		Reply{200, `{"response":{"id":"sia_fixture","status":"complete","created_session_id":"sess_fixture"},"client":{"sessions":[{"id":"sess_fixture","status":"active","user":{"id":"user_fixture"}}]}}`},
		Reply{200, "{}"})
	reply := a.Handle(ipc.ServicesCommand{Command: ipc.ServicesCommandAccountEmail, Action: ipc.EmailAction{
		Action: ipc.EmailActionBegin, Mode: ipc.EmailModeSignInPassword, Email: "pilot@example.invalid", Password: "generated-password"}})
	if reply.Stage != ipc.EmailStageConsent {
		t.Fatal(reply)
	}
	a.AttachCore(startCore(t).link)
	a.Handle(command(ipc.ServicesCommandLogout))
	sent := s.Requests()
	if !strings.HasPrefix(sent[len(sent)-1].URI, "/v1/client/sessions/sess_fixture/end?") {
		t.Fatal(sent[len(sent)-1].URI)
	}
}
