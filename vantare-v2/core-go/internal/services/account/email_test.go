package account

import (
	"fmt"
	"strings"
	"testing"

	"vantare/core/internal/ipc"
	"vantare/core/internal/jsonx"
	"vantare/core/internal/services"
	. "vantare/core/internal/services/servicestest"
)

func emailServer(t *testing.T) *Server {
	s := Start(t)
	s.Client = "fixture-client-token"
	return s
}

func metadata(s *Server) Reply {
	return Reply{200, fmt.Sprintf(`{"issuer":%q,"device_authorization_endpoint":%q,"grant_types_supported":[%q]}`,
		s.Base, s.URL("oauth/device_authorization"), deviceGrant)}
}

func attemptReply(status string, signup bool) Reply {
	id, created := "sia_fixture", "null"
	if signup {
		id = "sua_fixture"
	}
	if status == "complete" {
		created = `"sess_fixture"`
	}
	return Reply{200, fmt.Sprintf(`{"response":{"id":%q,"status":%q,"missing_fields":[],"unverified_fields":["email_address"],
		"supported_first_factors":[{"strategy":"email_code","email_address_id":"idn_fixture"},{"strategy":"reset_password_email_code","email_address_id":"idn_fixture"}],
		"created_session_id":%s},"client":{"sessions":[{"id":"sess_fixture","status":"active","tasks":[],"user":{"id":"user_fixture"}}]}}`, id, status, created)}
}

var (
	empty      = Reply{200, "{}"}
	authorized = Reply{200, `{"device_code":"fixture-device","user_code":"TEST-CODE","expires_in":300,"interval":5}`}
	waiting    = Reply{400, `{"error":"authorization_pending"}`}
)

func completion() []Reply {
	return []Reply{authorized, empty,
		{200, `{"access_token":"fixture-oauth","refresh_token":"fixture-refresh","token_type":"Bearer","expires_in":300}`}, user}
}

func begins(mode ipc.EmailMode) ipc.EmailAction {
	action := ipc.EmailAction{Action: ipc.EmailActionBegin, Mode: mode, Email: "pilot@example.invalid"}
	if mode == ipc.EmailModeSignInPassword || mode == ipc.EmailModeSignUpPassword {
		action.Password = "generated-password-fixture"
	}
	return action
}

var (
	finish = ipc.EmailAction{Action: ipc.EmailActionFinish}
	cancel = ipc.EmailAction{Action: ipc.EmailActionCancel}
	resend = ipc.EmailAction{Action: ipc.EmailActionResend}
	verify = ipc.EmailAction{Action: ipc.EmailActionVerify, Code: "123456"}
)

func count(s *Server, prefix string) (n int) {
	for _, r := range s.Requests() {
		if strings.HasPrefix(r.Method+" "+r.URI, prefix) {
			n++
		}
	}
	return n
}

func emailAccount(t *testing.T, s *Server, store *Store) *Account {
	return restore(t, testOAuth(s, "oauth/"), store)
}

func act(t *testing.T, a *Account, action ipc.EmailAction, now uint64) *Exchange {
	t.Helper()
	exchange, err := a.EmailAction(HTTP(t), action, now)
	if err != nil {
		t.Fatal(err)
	}
	return exchange
}

func actFails(t *testing.T, a *Account, action ipc.EmailAction, now uint64, want error) {
	t.Helper()
	_, err := a.EmailAction(HTTP(t), action, now)
	IsErr(t, err, want)
}

func TestEveryEmailFlowEndsAsAnOAuthSession(t *testing.T) {
	for _, mode := range []ipc.EmailMode{ipc.EmailModeSignInCode, ipc.EmailModeSignInPassword,
		ipc.EmailModeSignUpCode, ipc.EmailModeSignUpPassword, ipc.EmailModeRecovery} {
		s, store := emailServer(t), NewStore()
		signup := mode == ipc.EmailModeSignUpCode || mode == ipc.EmailModeSignUpPassword
		first := "needs_first_factor"
		if signup {
			first = "missing_requirements"
		}
		switch mode {
		case ipc.EmailModeSignInPassword:
			s.Script(metadata(s), empty, attemptReply("complete", signup))
		case ipc.EmailModeRecovery:
			s.Script(metadata(s), empty, attemptReply(first, signup), attemptReply(first, signup),
				attemptReply("needs_new_password", signup), attemptReply("complete", false))
		default:
			s.Script(metadata(s), empty, attemptReply(first, signup), attemptReply(first, signup), attemptReply("complete", signup))
		}
		s.Script(completion()...)
		a := emailAccount(t, s, store)
		act(t, a, begins(mode), 100)
		if a.Identity() != nil {
			t.Fatal("FAPI sola no da identidad")
		}
		if mode != ipc.EmailModeSignInPassword {
			act(t, a, verify, 101)
			if mode == ipc.EmailModeRecovery {
				if a.EmailReply(101, nil).Stage != ipc.EmailStageNewPassword {
					t.Fatal("nueva contraseña")
				}
				act(t, a, ipc.EmailAction{Action: ipc.EmailActionReset, Password: "new-generated-password", SignOutOfOtherSessions: true}, 102)
			}
		}
		if a.EmailReply(103, nil).Stage != ipc.EmailStageConsent {
			t.Fatal(mode, a.EmailReply(103, nil).Stage)
		}
		ticket := act(t, a, finish, 103)
		if a.Identity() != nil || ticket == nil {
			t.Fatal("aprobar no persiste")
		}
		done, err := ticket.Run(HTTP(t), 103)
		if err != nil {
			t.Fatal(mode, err)
		}
		if err := a.Complete(done, store); err != nil {
			t.Fatal(err)
		}
		index, tokenSent, prepared, reset := 0, false, false, false
		for _, r := range s.Requests() {
			tokenSent = tokenSent || r.URI == "/oauth/token" && strings.Contains(r.Body, "device_code=fixture-device")
			prepared = prepared || strings.Contains(r.URI, "/prepare_verification?") && strings.Contains(r.Body, "strategy=email_code")
			reset = reset || strings.Contains(r.URI, "/reset_password?") && strings.Contains(r.Body, "sign_out_of_other_sessions=true")
			if !strings.HasPrefix(r.URI, "/v1/") {
				continue
			}
			if !strings.Contains(r.URI, "_is_native=true") || r.Header.Get("Cookie") != "" || r.Header.Get("Origin") != "" || r.Header.Get("Apikey") != "" {
				t.Fatal("FAPI nativa", r.URI)
			}
			if index > 0 && r.Header.Get("Authorization") != fmt.Sprintf("Bearer fixture-client-token-%d", index) {
				t.Fatal("último token de cliente", r.URI, r.Header.Get("Authorization"))
			}
			index++
		}
		if !tokenSent || signup && mode == ipc.EmailModeSignUpCode && !prepared || mode == ipc.EmailModeRecovery && !reset {
			t.Fatal(mode, "peticiones")
		}
		saved := string(store.Docs["account"])
		for _, secret := range []string{"fixture-client-token", "generated-password-fixture", "123456", "fixture-device", "TEST-CODE"} {
			if strings.Contains(saved, secret) {
				t.Fatal("credencial transitoria guardada", secret)
			}
		}
		restored := emailAccount(t, s, store)
		if *restored.Identity() != *a.Identity() || restored.EmailPending() {
			t.Fatal("restaurada")
		}
		if err := a.Logout(store); err != nil || a.Identity() != nil {
			t.Fatal(err)
		}
	}
}

func TestWrongCodeResendAndCancel(t *testing.T) {
	s, store := emailServer(t), NewStore()
	s.Script(metadata(s), empty, attemptReply("needs_first_factor", false), attemptReply("needs_first_factor", false),
		Reply{422, `{"errors":[{"code":"form_code_incorrect","message":"do not display provider body"}]}`},
		attemptReply("needs_first_factor", false), attemptReply("complete", false))
	s.Script(completion()...)
	a := emailAccount(t, s, store)
	act(t, a, begins(ipc.EmailModeSignInCode), 100)
	actFails(t, a, resend, 110, services.ErrBusy)
	actFails(t, a, verify, 111, services.ErrInvalidCredential)
	if r := a.EmailReply(111, services.ErrInvalidCredential); r.Stage != ipc.EmailStageCode || r.RetryAfterSeconds != 19 {
		t.Fatal(r.Stage, r.RetryAfterSeconds)
	}
	act(t, a, resend, 130)
	act(t, a, verify, 131)
	done, err := act(t, a, finish, 132).Run(HTTP(t), 132)
	if err != nil {
		t.Fatal(err)
	}
	act(t, a, cancel, 133)
	IsErr(t, a.Complete(done, store), services.ErrCanceled)
	wire, _ := jsonx.Marshal(a.EmailReply(133, nil))
	if a.Identity() != nil || count(s, "POST /v1/client/sign_ins/sia_fixture/prepare_first_factor?") != 2 ||
		strings.Contains(string(wire), "fixture-client-token") {
		t.Fatal("cancelación")
	}
}

func TestAdditionalFactorsAndRequirementsNeverGrantAccess(t *testing.T) {
	replies := []Reply{
		attemptReply("needs_second_factor", false), attemptReply("needs_client_trust", false), attemptReply("needs_protect_check", false),
		{200, `{"response":{"id":"sia_fixture","status":"complete","created_session_id":"sess_fixture"},"client":{"sessions":[{"id":"sess_fixture","status":"active","tasks":[{"key":"choose_organization"}],"user":{"id":"user_fixture"}}]}}`},
		{200, `{"response":{"id":"sua_fixture","status":"missing_requirements","missing_fields":["password"],"unverified_fields":["email_address"]}}`},
	}
	for i, reply := range replies {
		s, store := emailServer(t), NewStore()
		s.Script(metadata(s), empty, reply)
		a := emailAccount(t, s, store)
		mode := ipc.EmailModeSignInPassword
		if i == len(replies)-1 {
			mode = ipc.EmailModeSignUpCode
		}
		actFails(t, a, begins(mode), 100, services.ErrUnsupported)
		if a.EmailReply(100, services.ErrUnsupported).Stage != ipc.EmailStageHostedRequired {
			t.Fatal("navegador")
		}
		actFails(t, a, finish, 101, services.ErrProtocol)
		if a.Identity() != nil {
			t.Fatal("sin acceso")
		}
	}
}

func TestInvalidInputExpiryRateLimitAndMetadataFailClosed(t *testing.T) {
	s, store := Start(t), NewStore()
	a := emailAccount(t, s, store)
	bad := begins(ipc.EmailModeSignInCode)
	bad.Email = "bad\n@example.invalid"
	actFails(t, a, bad, 100, services.ErrInvalidCredential)
	actFails(t, a, finish, 100, services.ErrCanceled)

	s = emailServer(t)
	s.Script(metadata(s), empty, attemptReply("needs_first_factor", false), Reply{429, "{}"})
	a = emailAccount(t, s, NewStore())
	actFails(t, a, begins(ipc.EmailModeSignInCode), 100, services.ErrBusy)
	actFails(t, a, resend, 101, services.ErrBusy)
	actFails(t, a, verify, 701, services.ErrExpired)
	if a.EmailPending() {
		t.Fatal("caducado")
	}

	s = emailServer(t)
	s.Script(Reply{200, fmt.Sprintf(`{"issuer":%q,"device_authorization_endpoint":"https://attacker.example.invalid/oauth/device_authorization","grant_types_supported":[%q]}`, s.Base, deviceGrant)})
	a = emailAccount(t, s, NewStore())
	actFails(t, a, begins(ipc.EmailModeSignInCode), 100, services.ErrUnconfigured)
	if len(s.Requests()) != 1 {
		t.Fatal("ninguna credencial antes de validar")
	}
}

func TestIdentityMismatchOrPendingNeverPersists(t *testing.T) {
	for _, stillPending := range []bool{false, true} {
		s, store := emailServer(t), NewStore()
		s.Script(metadata(s), empty, attemptReply("complete", false))
		tail := completion()
		if stillPending {
			tail = append(tail[:2], waiting)
		} else {
			tail[3] = Reply{200, `{"sub":"user_other"}`}
		}
		s.Script(tail...)
		a := emailAccount(t, s, store)
		act(t, a, begins(ipc.EmailModeSignInPassword), 100)
		if _, err := act(t, a, finish, 101).Run(HTTP(t), 101); err == nil {
			t.Fatal("aceptado")
		}
		if a.Identity() != nil || store.Docs["account"] != nil || count(s, "POST /oauth/token") != 1 {
			t.Fatal("sin sondeo ni sesión")
		}
	}
}

func ready(t *testing.T, tail ...Reply) (*Server, *Store, *Account) {
	s, store := emailServer(t), NewStore()
	s.Script(metadata(s), empty, attemptReply("complete", false))
	s.Script(tail...)
	a := emailAccount(t, s, store)
	act(t, a, begins(ipc.EmailModeSignInPassword), 100)
	return s, store, a
}

func TestExpiredCodeReturnsToForm(t *testing.T) {
	s, store := emailServer(t), NewStore()
	s.Script(metadata(s), empty, attemptReply("needs_first_factor", false), attemptReply("needs_first_factor", false))
	a := emailAccount(t, s, store)
	act(t, a, begins(ipc.EmailModeSignInCode), 100)
	actFails(t, a, verify, 701, services.ErrExpired)
	for _, err := range []error{services.ErrExpired, services.ErrCanceled} {
		r := a.EmailReply(702, err)
		if r.Stage != ipc.EmailStageForm || r.Error == nil || !strings.Contains(r.Message, "Pide otro código") {
			t.Fatal(r.Stage, r.Message)
		}
	}
	actFails(t, a, verify, 703, services.ErrCanceled)
	actFails(t, a, resend, 703, services.ErrCanceled)
}

func TestPendingAuthorizationUsesTheInjectedClock(t *testing.T) {
	tail := append([]Reply{authorized, empty, waiting, {400, `{"error":"slow_down"}`}}, completion()[2:]...)
	s, _, a := ready(t, append(tail, empty)...)
	h := HTTP(t)
	ticket := act(t, a, finish, 101)
	step := func(ticket *Exchange, now uint64, done bool) *Completion {
		t.Helper()
		c, err := a.ExchangeEmail(h, ticket, now)
		if err != nil || (c != nil) != done {
			t.Fatal(now, err)
		}
		return c
	}
	step(ticket, 101, false)
	if a.EmailReply(102, nil).Stage != ipc.EmailStageAuthorizing {
		t.Fatal("autorizando")
	}
	step(nil, 105, false)
	step(nil, 106, false)
	step(nil, 115, false)
	done := step(nil, 116, true)
	if done.Identity().Subject != "user_fixture" || count(s, "POST /oauth/device_authorization") != 1 || count(s, "POST /oauth/token") != 3 {
		t.Fatal("un solo grant, 5 s y slow_down +5 s")
	}
}

func TestPendingExhaustionAndCancellationLeaveNoSession(t *testing.T) {
	for _, cancelled := range []bool{false, true} {
		tail := []Reply{authorized, empty, waiting}
		if !cancelled {
			for range 6 {
				tail = append(tail, waiting)
			}
		}
		s, store, a := ready(t, append(tail, empty)...)
		h := HTTP(t)
		ticket := act(t, a, finish, 101)
		if _, err := a.ExchangeEmail(h, ticket, 101); err != nil {
			t.Fatal(err)
		}
		tokenCalls := 7
		if cancelled {
			tokenCalls = 1
			act(t, a, cancel, 102)
			_, err := a.ExchangeEmail(h, nil, 106)
			IsErr(t, err, services.ErrCanceled)
			if a.EmailPending() {
				t.Fatal("sigue")
			}
		} else {
			for _, now := range []uint64{106, 111, 116, 121, 126} {
				if c, err := a.ExchangeEmail(h, nil, now); err != nil || c != nil {
					t.Fatal(now, err)
				}
			}
			_, err := a.ExchangeEmail(h, nil, 131)
			IsErr(t, err, services.ErrPending)
			if a.EmailReply(131, services.ErrPending).Stage != ipc.EmailStageConsent || a.email.session == "" {
				t.Fatal("puede reintentar Autorizar")
			}
			a.EndEmailSession(h)
		}
		requests := s.Requests()
		if count(s, "POST /oauth/token") != tokenCalls || !strings.HasPrefix(requests[len(requests)-1].URI, "/v1/client/sessions/sess_fixture/end?") ||
			a.Identity() != nil || store.Docs["account"] != nil {
			t.Fatal(cancelled, count(s, "POST /oauth/token"))
		}
	}
}

func TestFailedSaveRestartsInsteadOfReusingClosedFAPI(t *testing.T) {
	s, store, a := ready(t, append(completion(), empty)...)
	store.Fail["account"] = true
	done, err := a.ExchangeEmail(HTTP(t), act(t, a, finish, 101), 101)
	if err != nil || done == nil {
		t.Fatal(err)
	}
	err = a.Complete(done, store)
	IsErr(t, err, services.ErrStorage)
	r := a.EmailReply(102, err)
	if a.Identity() != nil || r.Stage != ipc.EmailStageForm || !strings.Contains(r.Message, "Vuelve a iniciar") {
		t.Fatal(r.Message)
	}
	actFails(t, a, finish, 102, services.ErrCanceled)
	if count(s, "POST /oauth/device_authorization") != 1 || count(s, "POST /oauth/token") != 1 ||
		count(s, "POST /v1/client/sessions/sess_fixture/end") != 1 {
		t.Fatal("peticiones")
	}
}

func TestPasswordPolicyAndRejectionMessages(t *testing.T) {
	cases := []struct {
		status        int
		code          string
		mode          ipc.EmailMode
		want          error
		text, without string
	}{
		{422, "form_password_pwned", ipc.EmailModeSignUpPassword, services.ErrCompromisedPassword, "filtración", "débil"},
		{422, "form_password_length_too_short", ipc.EmailModeSignUpPassword, services.ErrWeakPassword, "débil", "filtración"},
		{422, "form_password_incorrect", ipc.EmailModeSignUpPassword, services.ErrInvalidCredential, "Revisa el email", "débil"},
		{422, "form_identifier_not_found", ipc.EmailModeSignInCode, services.ErrNotFound, "Esta cuenta no existe: crea una cuenta", "private"},
		{400, "unexpected_provider_error", ipc.EmailModeSignInCode, services.ErrDenied, "El servicio de acceso", "private"},
		{403, "native_api_disabled", ipc.EmailModeSignInCode, services.ErrDenied, "El servicio de acceso", "private"},
	}
	for _, c := range cases {
		s := emailServer(t)
		s.Script(metadata(s), empty, Reply{c.status, `{"errors":[{"code":"` + c.code + `","message":"private-provider-body@example.com"}]}`})
		a := emailAccount(t, s, NewStore())
		actFails(t, a, begins(c.mode), 100, c.want)
		r := a.EmailReply(100, c.want)
		if !strings.Contains(r.Message, c.text) || strings.Contains(r.Message, c.without) {
			t.Error(c.code, r.Message)
		}
	}
}

func TestLocalRateLimitSurvivesGoingBack(t *testing.T) {
	s := emailServer(t)
	s.Script(metadata(s), empty, attemptReply("needs_first_factor", false), Reply{429, "{}"})
	a := emailAccount(t, s, NewStore())
	actFails(t, a, begins(ipc.EmailModeSignInCode), 100, services.ErrBusy)
	act(t, a, cancel, 101)
	actFails(t, a, begins(ipc.EmailModeSignInCode), 102, services.ErrBusy)
}

func TestBlockedDeviceGrantDoesNotCallAgain(t *testing.T) {
	s, _, a := ready(t, authorized, Reply{429, "{}"})
	actFails(t, a, finish, 101, services.ErrBusy)
	actFails(t, a, finish, 102, services.ErrBusy)
	if count(s, "POST /oauth/device_authorization") != 1 {
		t.Fatal("una sola llamada durante el bloqueo")
	}
}

func TestEmailDiagnosticExcludesRemoteText(t *testing.T) {
	token := services.Secret("secret-client-token")
	for _, code := range []string{"form_identifier_not_found", `private@example.com\nsecret`} {
		response := &services.Response{Status: 422, ClientToken: &token,
			Body: []byte(`{"errors":[{"code":"` + code + `","message":"secret password OTP 123456","meta":{"email":"private@example.com"}}]}`)}
		line := diagnostic("v1/client/sign_ins/sia_private/prepare_first_factor", response)
		want := "clerk_code=unrecognized"
		if code == "form_identifier_not_found" {
			want = "clerk_code=form_identifier_not_found"
		}
		if !strings.Contains(line, "stage=prepare_first_factor status=422") || !strings.Contains(line, want) {
			t.Fatal(line)
		}
		for _, private := range []string{"private", "secret", "123456", "@", "\n"} {
			if strings.Contains(line, private) {
				t.Fatal(line)
			}
		}
	}
}
