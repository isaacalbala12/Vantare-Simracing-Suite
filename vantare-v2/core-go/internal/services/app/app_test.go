package app

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"vantare/core/internal/ipc"
	"vantare/core/internal/ipc/pipe"
	"vantare/core/internal/jsonx"
	"vantare/core/internal/services"
	"vantare/core/internal/services/account"
	"vantare/core/internal/services/bridge"
	"vantare/core/internal/services/config"
	"vantare/core/internal/services/process"
	. "vantare/core/internal/services/servicestest"
)

const childEnv = "VANTARE_SERVICES_CHILD"

// El binario de pruebas hace de proceso de services en la prueba de extremo a extremo.
func TestMain(m *testing.M) {
	if os.Getenv(childEnv) == "1" && len(os.Args) > 1 && !strings.HasPrefix(os.Args[1], "-test.") {
		if err := Run(os.Args[1:], os.Stdin, os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, "vantare-services:", err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// core es un núcleo falso sobre una tubería real.
type core struct {
	link ipc.CoreLink

	mu       sync.Mutex
	commands []ipc.ControlCommand
	reject   map[string]string
	state    string
	// seen mira el disco en el momento de cada orden.
	seen func(command string)
}

func startCore(t *testing.T) *core {
	t.Helper()
	id, err := services.RandomID()
	if err != nil {
		t.Fatal(err)
	}
	image, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	c := &core{link: ipc.CoreLink{Pipe: "vantare-services-test-" + id + "-rights", Image: image, Nonce: "nonce"}, reject: map[string]string{}, state: ipc.AccessStateActive}
	stop, err := pipe.NewEvent()
	if err != nil {
		t.Fatal(err)
	}
	listener, err := pipe.NewListener(c.link.Pipe, stop, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	next, err := listener.Instance()
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			current := next
			if current.Accept() != nil {
				current.Close()
				return
			}
			if next, err = listener.Instance(); err != nil {
				current.Close()
				return
			}
			c.serve(current)
		}
	}()
	t.Cleanup(func() {
		stop.Set()
		<-done
		next.Close()
		stop.Close()
	})
	return c
}

func (c *core) serve(p *pipe.Pipe) {
	defer p.Close()
	request, err := ipc.ControlRead[ipc.ControlRequest](p)
	if err != nil || request.Nonce != "nonce" {
		return
	}
	c.mu.Lock()
	c.commands = append(c.commands, request.Command)
	response := ipc.ControlResponse{Version: ipc.ControlVersion, Sequence: request.Sequence,
		Policy: ipc.Policy{Version: ipc.ControlVersion, Revision: 1, State: ipc.AccessState{Kind: c.state}, Catalog: ipc.CatalogAccessFree}}
	if reason, ok := c.reject[request.Command.Command]; ok {
		response.Error = &reason
	}
	seen := c.seen
	c.mu.Unlock()
	if seen != nil {
		seen(request.Command.Command)
	}
	if ipc.ControlWrite(p, response) == nil {
		// Espera a que el cliente lea y cierre.
		var one [1]byte
		_, _ = p.Read(one[:])
	}
}

func (c *core) names() (out []string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, command := range c.commands {
		out = append(out, command.Command)
	}
	return out
}

func build(t *testing.T, s *Server) config.BuildConfig {
	redirect, _ := services.ParseURL("http://127.0.0.1:0/callback")
	return config.BuildConfig{Supabase: s.Base, AnonKey: "public-fixture", LicenseKeys: "public-keys",
		NativeOAuth: &config.OAuthBuild{Issuer: s.Base, ClientID: "public-fixture", RedirectURI: redirect}}
}

func metadata(s *Server) account.OAuth {
	return account.OAuth{Issuer: s.Base.String(), ClientID: "public-fixture", Redirect: "http://127.0.0.1:0/callback",
		Authorization: s.URL("authorize"), Token: s.URL("token"), Userinfo: s.URL("userinfo")}
}

func clockAt(now uint64) Clock { return func() (uint64, error) { return now, nil } }

// fixtureApp es una app con sesión guardada hasta 1000 si subject no está vacío.
func fixtureApp(t *testing.T, s *Server, subject string, now uint64) *App {
	t.Helper()
	a := WithClock(build(t, s), t.TempDir(), clockAt(now))
	a.http.EnableLoopbackForTest()
	a.openBrowser = func(string) error { return services.ErrBrowserUnavailable }
	t.Cleanup(a.Close)
	store, err := a.openAccountStore()
	if err != nil {
		t.Fatal(err)
	}
	a.store = store
	if err := store.Save("oauth-metadata", metadata(s)); err != nil {
		t.Fatal(err)
	}
	if subject != "" {
		session := map[string]any{"identity": map[string]string{"issuer": s.Base.String(), "subject": subject},
			"client_id": "public-fixture", "access": "fixture-access", "refresh": "fixture-refresh", "expires_at": 1000}
		if err := store.Save("account", map[string]any{"state": "SignedIn", "version": 1, "session": session}); err != nil {
			t.Fatal(err)
		}
	}
	return a
}

func command(name string) ipc.ServicesCommand { return ipc.ServicesCommand{Command: name} }

func saved(t *testing.T, a *App) string {
	t.Helper()
	data, err := a.store.Load("account")
	if err != nil {
		return err.Error()
	}
	return string(data)
}

var (
	tokenReply = Reply{200, `{"access_token":"rotated-access","refresh_token":"rotated-refresh","token_type":"Bearer","expires_in":3600}`}
	userReply  = Reply{200, `{"sub":"user_fixture"}`}
)

func TestLogoutNeedsTheCoreACKFirst(t *testing.T) {
	s := Start(t)
	a := fixtureApp(t, s, "user_fixture", 100)
	// Sin núcleo no se anuncia éxito ni se toca el disco.
	before := saved(t, a)
	reply := a.Handle(command(ipc.ServicesCommandLogout))
	if reply.Result != ipc.ServicesReplyError && !(reply.Result == ipc.ServicesReplyAccount && reply.Error != nil) || saved(t, a) != before {
		t.Fatal(reply)
	}
	c := startCore(t)
	a.AttachCore(c.link)
	c.reject[ipc.ControlCommandInvalidate] = ipc.Rejected
	if reply = a.Handle(command(ipc.ServicesCommandLogout)); reply.Error == nil && reply.Result != ipc.ServicesReplyError || saved(t, a) != before {
		t.Fatal(reply)
	}
	delete(c.reject, ipc.ControlCommandInvalidate)
	reply = a.Handle(command(ipc.ServicesCommandLogout))
	if reply.Result != ipc.ServicesReplyAccount || reply.SignedIn || reply.Error != nil || reply.AccountSession != ipc.AccountSessionSignedOut ||
		reply.Message != "Sesión cerrada y derechos locales revocados" || saved(t, a) != `{"state":"SignedOut"}` || len(s.Requests()) != 0 {
		t.Fatal(reply, saved(t, a))
	}
}

func TestInvalidGrantRequiresSignInWithoutRevoking(t *testing.T) {
	for _, c := range []struct {
		reply  Reply
		needs  bool
		result string
	}{{Reply{400, `{"error":"invalid_grant"}`}, true, "Vuelve a iniciar sesión para usar los servicios de tu cuenta."},
		{Reply{503, "{}"}, false, services.ErrOffline.Error()}, {Reply{403, "{}"}, false, services.ErrOffline.Error()},
		{Reply{400, `{}`}, false, services.ErrProtocol.Error()}} {
		s := Start(t, c.reply)
		a := fixtureApp(t, s, "user_fixture", 1000)
		core := startCore(t)
		a.AttachCore(core.link)
		reply := a.Handle(command(ipc.ServicesCommandAccountRenew))
		if reply.Message != c.result || reply.SignedIn == c.needs || len(s.Requests()) != 1 {
			t.Fatal(c.reply, reply.Message, reply.SignedIn)
		}
		if strings.Contains(saved(t, a), "NeedsSignIn") != c.needs || len(core.names()) != 0 {
			t.Fatal(c.reply, saved(t, a), core.names())
		}
		if c.needs {
			// Sin red mientras no haya entrada nueva; renovar en automático se queda quieto.
			reply = a.Handle(command(ipc.ServicesCommandLicenseRenewAutomatic))
			if reply.Result != ipc.ServicesReplyLicenseFailure || reply.Outcome != ipc.RenewalOutcomeTransient || len(s.Requests()) != 1 {
				t.Fatal(reply)
			}
		}
	}
}

func TestLoginAsAnotherIdentityRevokesBeforeSaving(t *testing.T) {
	for _, rejected := range []bool{false, true} {
		s := Start(t, tokenReply, Reply{200, `{"sub":"user_other"}`})
		a := fixtureApp(t, s, "user_fixture", 100)
		core := startCore(t)
		a.AttachCore(core.link)
		before := saved(t, a)
		var atInvalidate string
		core.seen = func(string) {
			atInvalidate = before
			if data, err := a.store.Load("account"); err == nil {
				atInvalidate = string(data)
			}
		}
		if rejected {
			core.reject[ipc.ControlCommandInvalidate] = ipc.Rejected
		}
		var login string
		a.openBrowser = func(u string) error { login = u; return nil }
		reply := a.Handle(command(ipc.ServicesCommandAccountBegin))
		if !reply.Pending || reply.CopyLink || reply.Message != "Complete el inicio de sesión en el navegador" {
			t.Fatal(reply)
		}
		callback(t, login)
		reply = a.Handle(command(ipc.ServicesCommandAccountPoll))
		if !slices.Equal(core.names(), []string{ipc.ControlCommandInvalidate}) || atInvalidate != before {
			t.Fatal("revocar antes de guardar", core.names())
		}
		if rejected != (saved(t, a) == before) || rejected != (reply.Error != nil) {
			t.Fatal(rejected, reply, saved(t, a))
		}
		if !rejected && (!reply.SignedIn || !strings.Contains(saved(t, a), "user_other")) {
			t.Fatal(reply)
		}
	}
}

func callback(t *testing.T, login string) {
	t.Helper()
	u, err := url.Parse(login)
	if err != nil {
		t.Fatal(err)
	}
	redirect, err := url.Parse(u.Query().Get("redirect_uri"))
	if err != nil {
		t.Fatal(err)
	}
	conn, err := net.Dial("tcp", redirect.Host)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	fmt.Fprintf(conn, "GET /callback?state=%s&code=local-code HTTP/1.1\r\nHost: x\r\n\r\n", u.Query().Get("state"))
}

func TestRejectedBrowserOffersOnlyALiveLink(t *testing.T) {
	s := Start(t)
	a := fixtureApp(t, s, "", 100)
	reply := a.Handle(command(ipc.ServicesCommandAccountBegin))
	if !reply.Pending || !reply.CopyLink || reply.Error == nil || *reply.Error != services.ErrBrowserUnavailable.Error() {
		t.Fatal(reply)
	}
	link := a.Handle(command(ipc.ServicesCommandAccountCopyLink))
	if link.Result != ipc.ServicesReplyAccountLink || !strings.Contains(string(link.AccountLinkURL), "code_challenge=") ||
		strings.Contains(string(link.AccountLinkURL), "code_verifier") || strings.Contains(fmt.Sprint(link), "code_challenge") {
		t.Fatal("enlace")
	}
	reply = a.Handle(command(ipc.ServicesCommandAccountCancel))
	if reply.Pending || reply.CopyLink {
		t.Fatal(reply)
	}
	if link = a.Handle(command(ipc.ServicesCommandAccountCopyLink)); link.Result == ipc.ServicesReplyAccountLink {
		t.Fatal("enlace muerto")
	}
}

const credential = `{"credential":{"version":1,"algorithm":"Ed25519","key_id":"k","claims":{"issuer":"i","subject":"s","device_fingerprint":"d","issued_at":"2026-10-01T00:00:00Z","capabilities":[]},"signature":"x"},"online_capabilities":[]}`

func TestRenewInstallsOnlyThroughTheCore(t *testing.T) {
	s := Start(t, Reply{200, credential}, Reply{200, credential}, Reply{409, `{"error":"device_limit"}`}, Reply{403, "{}"}, Reply{200, credential})
	a := fixtureApp(t, s, "user_fixture", 100)
	core := startCore(t)
	a.AttachCore(core.link)
	reply := a.Handle(command(ipc.ServicesCommandLicenseRenew))
	if reply.Result != ipc.ServicesReplyLicense || reply.Message != "Derechos verificados y guardados por el núcleo" ||
		!slices.Equal(core.names(), []string{ipc.ControlCommandInstallOnline}) || !json.Valid([]byte(core.commands[0].Credential)) {
		t.Fatal(reply, core.names())
	}
	core.reject[ipc.ControlCommandInstallOnline] = ipc.Rejected
	core.state = ipc.AccessStateClockBehind
	if reply = a.Handle(command(ipc.ServicesCommandLicenseRenewAutomatic)); reply.Result != ipc.ServicesReplyLicense || !strings.HasPrefix(reply.Message, "El reloj está detrás") {
		t.Fatal(reply)
	}
	if reply = a.Handle(command(ipc.ServicesCommandLicenseRenew)); reply.Result != ipc.ServicesReplyDeviceLimit {
		t.Fatal(reply)
	}
	reply = a.Handle(command(ipc.ServicesCommandLicenseRenew))
	if reply.Result != ipc.ServicesReplyLicenseFailure || reply.Outcome != ipc.RenewalOutcomeDefinitive || slices.Contains(core.names(), ipc.ControlCommandInvalidate) {
		t.Fatal(reply, core.names())
	}
	core.state = ipc.AccessStateActive
	core.reject[ipc.ControlCommandInstallOnline] = ipc.InvalidCredential
	if reply = a.Handle(command(ipc.ServicesCommandLicenseRenew)); reply.Message != services.ErrVersion.Error() && reply.Message != "Actualiza la app para verificar la nueva licencia." {
		t.Fatal(reply)
	}
}

func TestUnconfiguredStatusAndReports(t *testing.T) {
	a := New(config.BuildConfig{}, t.TempDir())
	defer a.Close()
	status := a.Handle(command(ipc.ServicesCommandStatus))
	if status.AccountConfigured || status.Message != "servicio no configurado" {
		t.Fatal(status)
	}
	for name, want := range map[string]error{
		ipc.ServicesCommandReportSend:    services.ErrBridgeUnconfigured,
		ipc.ServicesCommandReportPrepare: services.ErrBridgeUnconfigured,
		ipc.ServicesCommandLicenseRenew:  services.ErrUnconfigured,
	} {
		reply := a.Handle(command(name))
		if reply.Message != want.Error() {
			t.Error(name, reply)
		}
	}
	if reply := a.Handle(command(ipc.ServicesCommandReportCapture)); reply.Message != services.ErrEvidencePending.Error() {
		t.Fatal(reply)
	}
}

func TestTwoHubsNeverOverwriteADraft(t *testing.T) {
	a := New(config.BuildConfig{}, t.TempDir())
	defer a.Close()
	save := func(text string, revision *string) ipc.ServicesReply {
		return a.Handle(ipc.ServicesCommand{Command: ipc.ServicesCommandDraftSave, DraftSaveExpectedRevision: revision,
			Fields: ipc.ReportFields{ActionText: text, Module: "hub"}})
	}
	first := save("uno", nil)
	if first.Result != ipc.ServicesReplyDraft || first.DraftRevision == nil || len(*first.DraftRevision) != 32 {
		t.Fatal(first)
	}
	if stale := save("dos", nil); stale.Result != ipc.ServicesReplyDraftConflict || stale.Draft.Fields.ActionText != "uno" {
		t.Fatal(stale)
	}
	if same := save("uno", first.DraftRevision); *same.DraftRevision != *first.DraftRevision {
		t.Fatal("mismos campos, misma revisión")
	}
	bad := "XYZ"
	if reply := save("tres", &bad); reply.Message != services.ErrProtocol.Error() {
		t.Fatal(reply)
	}
	gone := a.Handle(ipc.ServicesCommand{Command: ipc.ServicesCommandDraftDiscard, DraftDiscardExpectedRevision: first.DraftRevision})
	again := a.Handle(ipc.ServicesCommand{Command: ipc.ServicesCommandDraftDiscard, DraftDiscardExpectedRevision: first.DraftRevision})
	if gone.Result != ipc.ServicesReplyDraft || gone.Draft != nil || again.Result != ipc.ServicesReplyDraftConflict {
		t.Fatal(gone, again)
	}
	if _, err := jsonx.Marshal(again); err != nil {
		t.Fatal(err)
	}
}

func TestIdentityNeverCarriesTokens(t *testing.T) {
	s := Start(t)
	a := fixtureApp(t, s, "user_fixture", 100)
	// Sin cuenta cargada no hay identidad; preguntar no la carga ni usa la red.
	if reply := a.Handle(command(ipc.ServicesCommandAccountIdentity)); reply.Subject != "" || a.account != nil {
		t.Fatal(reply)
	}
	if err := a.ensureAccount(); err != nil {
		t.Fatal(err)
	}
	reply := a.Handle(command(ipc.ServicesCommandAccountIdentity))
	wire, err := json.Marshal(reply)
	if err != nil || reply.Subject != "user_fixture" || reply.Issuer != s.Base.String() ||
		strings.Contains(string(wire), "fixture-access") || strings.Contains(string(wire), "fixture-refresh") || len(s.Requests()) != 0 {
		t.Fatal(string(wire), err)
	}
}

func TestMail401ClearsTheSession(t *testing.T) {
	s := Start(t, tokenReply, userReply, Reply{401, "{}"})
	a := fixtureApp(t, s, "user_fixture", uint64(time.Now().Unix()))
	core := startCore(t)
	a.AttachCore(core.link)
	reply := a.Handle(command(ipc.ServicesCommandMailConsentGet))
	if reply.Result != ipc.ServicesReplyAccount || reply.SignedIn || saved(t, a) != `{"state":"SignedOut"}` {
		t.Fatal(reply)
	}
	sent := s.Requests()
	if len(sent) != 3 || sent[2].URI != "/functions/v1/native-mail-consent" || sent[2].Header.Get("Authorization") != "Bearer rotated-access" ||
		sent[2].Body != `{"action":"get","version":1}` {
		t.Fatal(sent)
	}
}

func TestLegacyLicenseFilesAreRetiredByName(t *testing.T) {
	root := t.TempDir()
	a := New(config.BuildConfig{}, root)
	store, err := a.open("license-v1|unconfigured|unknown")
	if err != nil {
		t.Fatal(err)
	}
	store.Save("license-candidate", map[string]int{"x": 1})
	store.Close()
	a.Close()
	New(config.BuildConfig{}, root).Close()
	store, err = a.open("license-v1|unconfigured|unknown")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if _, err := store.Load("license-candidate"); err != services.ErrNotFound {
		t.Fatal(err)
	}
}

func TestRealProcessAcceptsItsParentOnly(t *testing.T) {
	t.Setenv(childEnv, "1")
	t.Setenv("VANTARE_NATIVE_DATA_ROOT", t.TempDir())
	image, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	id, _ := services.RandomID()
	link := ipc.CoreLink{Pipe: "vantare-services-test-" + id + "-rights", Image: image, Nonce: "nonce"}
	client, err := process.Start(image, t.TempDir(), &link)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	reply, err := client.Request(command(ipc.ServicesCommandStatus))
	if err != nil || reply.Result != ipc.ServicesReplyStatus || reply.AccountConfigured || !client.Running() {
		t.Fatal(reply, err)
	}
	if err := client.SetBackground(); err != nil {
		t.Fatal(err)
	}
	if reply, err = client.Request(command(ipc.ServicesCommandShutdown)); err != nil || reply.Result != ipc.ServicesReplyClosed {
		t.Fatal(reply, err)
	}
	// Un padre que no es quien conecta se rechaza.
	name := "vantare-services-test-" + id + "-other"
	out, in := io.Pipe()
	done := make(chan error, 1)
	stdin, keep := io.Pipe()
	defer keep.Close()
	go func() { done <- Run([]string{name, "1", image, t.TempDir()}, stdin, in) }()
	nonce := make([]byte, 65)
	if _, err := io.ReadFull(out, nonce); err != nil {
		t.Fatal(err)
	}
	stop, _ := pipe.NewEvent()
	defer stop.Close()
	p, err := pipe.Connect(name, stop, 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	select {
	case err := <-done:
		IsErr(t, err, services.ErrDenied)
	case <-time.After(5 * time.Second):
		t.Fatal("sin rechazo")
	}
}

func bridgeTo(s *Server, authorize *url.URL) *bridge.Config {
	return &bridge.Config{Authorize: authorize, Supabase: s.Base, AnonKey: "public-fixture"}
}
