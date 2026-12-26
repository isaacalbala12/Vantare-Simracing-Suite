package app

import (
	"errors"
	"strings"
	"testing"

	"vantare/core/internal/ipc"
	"vantare/core/internal/services"
	"vantare/core/internal/services/pilot"
	. "vantare/core/internal/services/servicestest"
)

var (
	accountBody = `{"version":1,"email":"piloto@example.com","name":"Piloto","signIn":{"google":true,"discord":false,"password":true},` +
		`"plan":{"kind":"pro","interval":"month","paidUntil":"2027-01-09T00:00:00Z","renews":true,"amountCents":599,"currency":"eur"}}`
	deletedReply = Reply{200, `{"version":1,"deleted":true}`}
	// El 401 de native-account y el de la pasarela no tienen el mismo cuerpo.
	unauthorizedReply = Reply{401, `{"version":1,"code":"unauthorized"}`}
	gatewayReply      = Reply{401, `{"code":401,"message":"Invalid JWT"}`}
	expiredReply      = Reply{400, `{"error":"invalid_grant"}`}
)

func remove(a *App, t *testing.T) ipc.CloudResult {
	t.Helper()
	return a.cloudDelete("piloto@example.com")
}

// cloudApp es una app con sesión y un núcleo que contesta.
func cloudApp(t *testing.T, s *Server) (*App, *core) {
	t.Helper()
	a := fixtureApp(t, s, "user_fixture", 100)
	c := startCore(t)
	a.AttachCore(c.link)
	return a, c
}

func marked(t *testing.T, a *App) bool {
	t.Helper()
	_, err := a.store.Load(deletionMark)
	return err == nil
}

func TestCloudAccountReadsOnlyItsOwnAnswers(t *testing.T) {
	cases := []struct {
		reply Reply
		state string
	}{
		{Reply{200, accountBody}, ipc.CloudReady},
		{Reply{404, `{"code":"NOT_FOUND","message":"Requested function was not found"}`}, ipc.CloudNotOffered},
		{Reply{409, `{"version":1,"code":"account_deleted"}`}, ipc.CloudIncomplete},
		{gatewayReply, ipc.CloudFailed},
		{unauthorizedReply, ipc.CloudFailed},
		{Reply{200, `{"version":2}`}, ipc.CloudFailed},
		{Reply{200, `{"version":1,"email":"","plan":{"kind":"pro"}}`}, ipc.CloudFailed},
		{Reply{200, `{"version":1,"email":"piloto@example.com","plan":{"kind":"otro"}}`}, ipc.CloudFailed},
		{Reply{500, `{"version":1,"code":"internal"}`}, ipc.CloudFailed},
	}
	for _, c := range cases {
		s := Start(t, c.reply)
		a, core := cloudApp(t, s)
		result := a.cloudGet()
		if result.State != c.state || result.SignedOut || len(core.names()) != 0 {
			t.Fatal(c.reply, result, core.names())
		}
		if c.state != ipc.CloudReady {
			continue
		}
		plan := result.Data.Plan
		if result.Data.Email != "piloto@example.com" || plan.Kind != "pro" || *plan.AmountCents != 599 || *plan.PaidUntilMs != 1799452800000 {
			t.Fatal(*result.Data, plan)
		}
		request := s.Requests()[0]
		if request.URI != "/functions/v1/native-account" || request.Body != `{"action":"get"}` ||
			request.Header.Get("Authorization") != "Bearer fixture-access" || request.Header.Get("apikey") != "public-fixture" {
			t.Fatal(request)
		}
	}
}

func TestDeletionSucceedsOnlyWithTheServerConfirmation(t *testing.T) {
	s := Start(t, deletedReply)
	a, c := cloudApp(t, s)
	result := remove(a, t)
	if result.State != ipc.CloudDeleted || !result.SignedOut || marked(t, a) {
		t.Fatal(result)
	}
	// La licencia de este PC se cierra con el núcleo y la sesión se borra.
	if len(c.names()) == 0 || c.names()[0] != ipc.ControlCommandInvalidate || strings.Contains(saved(t, a), "fixture-refresh") {
		t.Fatal(c.names(), saved(t, a))
	}
	if body := s.Requests()[0].Body; body != `{"action":"delete","confirmEmail":"piloto@example.com"}` {
		t.Fatal(body)
	}
}

func TestRefusedDeletionChangesNothing(t *testing.T) {
	cases := []struct {
		reply Reply
		state string
	}{
		{Reply{404, `{"code":"NOT_FOUND"}`}, ipc.CloudNotOffered},
		{unauthorizedReply, ipc.CloudFailed},
		{Reply{403, `{"version":1,"code":"forbidden"}`}, ipc.CloudForbidden},
		{Reply{409, `{"version":1,"code":"account_protected"}`}, ipc.CloudProtected},
		{Reply{409, `{"version":1,"code":"checkout_pending"}`}, ipc.CloudCheckoutPending},
		{Reply{422, `{"version":1,"code":"confirmation_mismatch"}`}, ipc.CloudMismatch},
		{Reply{429, `{"version":1,"code":"rate_limited"}`}, ipc.CloudRateLimited},
		{Reply{503, `{"version":1,"code":"bridge_unavailable"}`}, ipc.CloudFailed},
	}
	for _, c := range cases {
		s := Start(t, c.reply)
		a, core := cloudApp(t, s)
		before := saved(t, a)
		result := remove(a, t)
		if result.State != c.state || result.SignedOut || marked(t, a) || saved(t, a) != before || len(core.names()) != 0 {
			t.Fatal(c.reply, result, core.names())
		}
	}
}

func TestUnconfirmedDeletionKeepsTheSessionToRetry(t *testing.T) {
	cases := []struct {
		reply Reply
		state string
	}{
		{Reply{200, `{"version":1,"deleted":false}`}, ipc.CloudUnconfirmed},
		{Reply{200, `ok`}, ipc.CloudUnconfirmed},
		{gatewayReply, ipc.CloudUnconfirmed},
		{Reply{500, `{"version":1,"code":"internal"}`}, ipc.CloudUnconfirmed},
		{Reply{200, strings.Repeat(" ", 1<<21)}, ipc.CloudUnconfirmed},
		{Reply{503, `{"version":1,"code":"deletion_incomplete"}`}, ipc.CloudIncomplete},
		{Reply{409, `{"version":1,"code":"account_deleted"}`}, ipc.CloudIncomplete},
	}
	for _, c := range cases {
		s := Start(t, c.reply, deletedReply)
		a, _ := cloudApp(t, s)
		before := saved(t, a)
		result := remove(a, t)
		if result.State != c.state || result.SignedOut || !marked(t, a) || saved(t, a) != before {
			t.Fatal(c.reply[0], result)
		}
		// El reintento termina el borrado.
		if result := remove(a, t); result.State != ipc.CloudDeleted || !result.SignedOut || marked(t, a) {
			t.Fatal(result)
		}
	}
}

// Se corta la red, el servidor sí borró y al reintentar ya no hay usuario.
func TestRetryAfterACutConfirmsWithTheRefresh(t *testing.T) {
	s := Start(t)
	s.Script(Reply{500, "{}"}, unauthorizedReply, expiredReply)
	a, _ := cloudApp(t, s)
	if result := remove(a, t); result.State != ipc.CloudUnconfirmed || result.SignedOut {
		t.Fatal(result)
	}
	if result := remove(a, t); result.State != ipc.CloudDeleted || !result.SignedOut || marked(t, a) {
		t.Fatal(result, s.Requests())
	}
}

// Tras un intento sin confirmar, un fallo posterior no puede asegurar que no se
// ha borrado nada: el primero pudo llegar.
func TestAfterACutNoFailureClaimsNothingWasDeleted(t *testing.T) {
	for _, second := range []Reply{
		{503, `{"version":1,"code":"bridge_unavailable"}`},
		{403, `{"version":1,"code":"forbidden"}`},
		{404, `{"code":"NOT_FOUND"}`},
	} {
		s := Start(t, Reply{500, "{}"}, second)
		a, _ := cloudApp(t, s)
		remove(a, t)
		if result := remove(a, t); result.State != ipc.CloudUnconfirmed || !marked(t, a) {
			t.Error(second, result)
		}
	}
	// La sesión ya no vale antes siquiera de pedirlo.
	s := Start(t, Reply{500, "{}"})
	a, _ := cloudApp(t, s)
	remove(a, t)
	a.clock = func() (uint64, error) { return 0, services.ErrClock }
	if result := remove(a, t); result.State != ipc.CloudUnconfirmed || !marked(t, a) {
		t.Error(result)
	}
}

// El mismo 401 con el usuario vivo no es un borrado.
func TestA401WithAWorkingRefreshIsNotADeletion(t *testing.T) {
	for _, retry := range []bool{true, false} {
		s := Start(t, Reply{500, "{}"}, unauthorizedReply, tokenReply, userReply)
		a, c := cloudApp(t, s)
		remove(a, t)
		var result ipc.CloudResult
		if retry {
			result = remove(a, t)
		} else {
			result = a.cloudGet()
		}
		if result.State == ipc.CloudDeleted || result.SignedOut || !marked(t, a) || len(c.names()) != 0 {
			t.Fatal(retry, result, c.names())
		}
	}
}

func TestReadingTheAccountAfterACutSettlesTheDeletion(t *testing.T) {
	// El servidor ya no conoce la cuenta.
	s := Start(t, Reply{500, "{}"}, unauthorizedReply, expiredReply)
	a, _ := cloudApp(t, s)
	remove(a, t)
	if result := a.cloudGet(); result.State != ipc.CloudDeleted || !result.SignedOut {
		t.Fatal(result)
	}
	// La cuenta sigue entera: la petición no llegó.
	s = Start(t, Reply{500, "{}"}, Reply{200, accountBody})
	a, _ = cloudApp(t, s)
	remove(a, t)
	if result := a.cloudGet(); result.State != ipc.CloudReady || marked(t, a) {
		t.Fatal(result)
	}
}

func TestDeletionRemovesThePilotProfileOfThatAccount(t *testing.T) {
	s := Start(t, deletedReply)
	a, _ := cloudApp(t, s)
	if err := a.ensureAccount(); err != nil {
		t.Fatal(err)
	}
	a.Handle(command(ipc.ServicesCommandPilotLoad))
	a.Handle(ipc.ServicesCommand{Command: ipc.ServicesCommandPilotSave, Profile: ipc.PilotProfile{PublicName: "Ana", Simulators: []string{}}})
	context, err := pilot.Context(s.Base.String(), "user_fixture")
	if err != nil {
		t.Fatal(err)
	}
	if reply := a.Handle(command(ipc.ServicesCommandPilotLoad)); reply.State.Revision != 1 {
		t.Fatal("no se guardó el perfil", reply)
	}
	remove(a, t)
	store, err := a.open(context)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if _, err := store.Load("pilot-profile"); !errors.Is(err, services.ErrNotFound) {
		t.Fatal(err)
	}
}

func TestDeviceResetAnswersUntilWhenItMustWait(t *testing.T) {
	const account = `{"version":1,"account_id":"550e8400-e29b-41d4-a716-446655440000","data_access_token":"data-fixture","expires_at":160}`
	s := Start(t, Reply{200, account}, Reply{400, `{"code":"P0001","hint":"device_reset_cooldown","details":"2026-12-27T10:30:00.000Z"}`})
	a, _ := cloudApp(t, s)
	authorize, _ := services.ParseURL(s.URL("functions/v1/native-account-authorize"))
	a.bridge = bridgeTo(s, authorize)
	reply := a.Handle(command(ipc.ServicesCommandDeviceReset))
	if reply.Result != ipc.ServicesReplyDeviceCooldown || reply.ExpiresAt == nil || *reply.ExpiresAt != 1798367400000 {
		t.Fatal(reply)
	}
}

func TestBillingPortalOnlyOpensPolar(t *testing.T) {
	defer func(environment string) { services.BillingEnvironment = environment }(services.BillingEnvironment)
	services.BillingEnvironment = "production"
	for url, ok := range map[string]bool{
		"https://polar.sh/vantare/portal?s=1": true,
		"http://polar.sh/vantare/portal":      false,
		"https://sandbox.polar.sh/portal":     false,
		"https://polar.sh.evil.invalid/a":     false,
		"https://a@polar.sh/portal":           false,
		"https://polar.sh:444/portal":         false,
	} {
		s := Start(t, Reply{200, `{"url":"` + url + `"}`})
		a, _ := cloudApp(t, s)
		reply := a.Handle(command(ipc.ServicesCommandBillingPortal))
		if (reply.Result == ipc.ServicesReplyBillingPortal) != ok || ok && reply.URL != url {
			t.Error(url, reply)
		}
		if s.Requests()[0].URI != "/functions/v1/native-billing-portal" {
			t.Fatal(s.Requests())
		}
	}
}
