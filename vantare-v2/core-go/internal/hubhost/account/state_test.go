package account

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/ipc"
	"vantare/core/internal/services"
)

const (
	out     = ipc.AccountSessionSignedOut
	in      = ipc.AccountSessionSignedIn
	needs   = ipc.AccountSessionNeedsSignIn
	waiting = ipc.AccountSessionPending
)

func observe(r *reducer, session ipc.AccountSession) {
	r.session.observe(session, session == waiting)
}

func configured(session ipc.AccountSession) *state {
	s := newState()
	s.reducer.configured, s.reducer.sessionChecked, s.statusDone = true, true, true
	observe(&s.reducer, session)
	return s
}

func accountReply(session ipc.AccountSession) ipc.ServicesReply {
	return ipc.ServicesReply{Result: ipc.ServicesReplyAccount, AccountSession: session,
		CopyLink: session == waiting, SignedIn: session == in, Pending: session == waiting}
}

func command(name string) observation {
	return observationOf(ipc.ServicesCommand{Command: name})
}

func emailReply(stage ipc.EmailStage, seconds uint64, message string) ipc.ServicesReply {
	return ipc.ServicesReply{Result: ipc.ServicesReplyEmail, Stage: stage, RetryAfterSeconds: seconds, Message: message}
}

func view(s *state, now time.Time) View { return s.view(module.AccessView{}, now, 0) }

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func is(t *testing.T, got, want error) {
	t.Helper()
	if got != want && !(got != nil && want != nil && got.Error() == want.Error()) {
		t.Fatalf("%v, se esperaba %v", got, want)
	}
}

func TestLogoutFailureIsUncertainAndPollsWithoutReplaying(t *testing.T) {
	now := time.Now()
	s := configured(in)
	s.accepted(opLogout, loggedOut)
	s.failed(opLogout, module.ErrCoreUnavailable, false, now)
	if view(s, now).Gate != gateLogoutFailed || s.nextBackground(now) != opPoll {
		t.Fatal(view(s, now).Gate)
	}
	s.backgroundAccepted(opPoll, now)
	must(t, s.complete(opPoll, accountReply(in), true, now))
	if v := view(s, now); v.Gate != gateLogoutFailed || v.Session != "signedIn" {
		t.Fatal(v.Gate, v.Session)
	}
	s.accepted(opLogout, loggedOut)
	must(t, s.complete(opLogout, accountReply(out), false, now))
	if view(s, now).Session != "signedOut" || len(s.pending) != 0 {
		t.Fatal("no cerró")
	}
}

func TestBusyNeedsManualRetryAndCancelLogoutReserveTheirIntent(t *testing.T) {
	now := time.Now()
	s := configured(out)
	s.accepted(opBegin, begin)
	is(t, s.canStart(opBegin), module.ErrBusy)
	s.failed(opBegin, module.ErrBusy, false, now)
	if e := view(s, now).Error; e == nil || !strings.Contains(*e, "Inténtalo de nuevo") {
		t.Fatal(e)
	}
	s.accepted(opBegin, begin)
	must(t, s.canStart(opCancel))
	s.accepted(opCancel, cancelled)
	is(t, s.canStart(opCancel), module.ErrBusy)
	must(t, s.canStart(opLogout))
	s.failed(opBegin, module.ErrBusy, false, now)
	if v := view(s, now); v.Gate != gateCanceling || v.Error != nil || s.nextBackground(now) == opBegin {
		t.Fatal(v.Gate, v.Error)
	}
}

func TestEmailNeverLeaksCredentialsOrURLs(t *testing.T) {
	now := time.Now()
	s := configured(out)
	must(t, s.openEmail("signInPassword", now))
	intent := EmailIntent{Action: "begin", Mode: "signInPassword", Email: "qa@example.invalid", Password: "private-password"}
	c, err := s.emailCommand(intent, now)
	must(t, err)
	s.accepted(opEmail, observationOf(c))
	must(t, s.complete(opEmail, emailReply(ipc.EmailStageCode, 0, "https://private.invalid/code"), false, now))
	raw, _ := json.Marshal(view(s, now))
	for _, private := range []string{"private-password", "qa@example.invalid", "https://", "code_challenge"} {
		if strings.Contains(string(raw), private) {
			t.Error(private)
		}
	}
	_, err = s.emailCommand(EmailIntent{Action: "finish"}, now)
	is(t, err, errInvalid)
}

func TestRightsComeOnlyFromTheFeed(t *testing.T) {
	now := time.Now()
	s := configured(in)
	must(t, s.complete(opPoll, accountReply(in), true, now))
	if v := view(s, now); v.Verified || v.Modules[2].Status != "unverified" || v.License != nil {
		t.Fatal(v)
	}
	access := module.AccessView{Verified: true, Calendar: true}
	if v := s.view(access, now, 0); !v.Verified || v.Modules[2].Status != "included" ||
		v.Modules[3].Status != "soon" || v.Modules[4].Status != "soon" {
		t.Fatal(v)
	}
	access.Strategy, access.Engineer = true, true
	if v := s.view(access, now, 0); v.Modules[3].Status != "included" || v.Modules[4].Status != "included" {
		t.Fatal(v.Modules)
	}
	access.Blocked = true
	v := s.view(access, now, 0)
	if v.Verified || v.Plan.Kind != "denied" || *v.Plan.Text != "Sin política vigente" ||
		v.Modules[3].Status != "soon" || v.Modules[4].Status != "soon" {
		t.Fatal(v.Plan, v.Modules)
	}
}

func TestUnexpectedRepliesAreDenied(t *testing.T) {
	now := time.Now()
	for op, result := range map[operation]string{
		opProfile: ipc.ServicesReplyClosed, opCopy: ipc.ServicesReplyCheckout, opBegin: ipc.ServicesReplyAccountLink,
		opLogout: ipc.ServicesReplyLicense, opPurchase: ipc.ServicesReplyAccount, opStatus: ipc.ServicesReplyRoadmap,
	} {
		s := configured(in)
		s.accepted(op, other)
		is(t, s.complete(op, ipc.ServicesReply{Result: result}, false, now), module.ErrDenied)
		if len(s.pending) != 0 {
			t.Error(op, "sigue pendiente")
		}
	}
}

func TestLateRepliesCannotUndoLogoutOrCancel(t *testing.T) {
	now := time.Now()
	t.Run("callback tardío", func(t *testing.T) {
		s := configured(in)
		s.accepted(opLogout, loggedOut)
		is(t, s.complete(opPoll, accountReply(in), true, now), module.ErrDenied)
		if view(s, now).Gate != gateLoggingOut || !s.pending[opLogout] {
			t.Fatal("perdió el cierre")
		}
	})
	t.Run("cancelar", func(t *testing.T) {
		s := configured(out)
		s.accepted(opBegin, begin)
		s.accepted(opCancel, cancelled)
		is(t, s.complete(opBegin, accountReply(waiting), false, now), module.ErrDenied)
		if view(s, now).Gate != gateCanceling {
			t.Fatal(view(s, now).Gate)
		}
		s.failed(opPoll, module.ErrCoreUnavailable, true, now)
		if v := view(s, now); v.Gate != gateCanceling || v.Error != nil {
			t.Fatal(v)
		}
		must(t, s.complete(opCancel, accountReply(out), false, now))
		if view(s, now).Gate != gateChoose {
			t.Fatal(view(s, now).Gate)
		}
	})
	t.Run("compra tras cerrar", func(t *testing.T) {
		s := configured(in)
		s.accepted(opPurchase, other)
		s.accepted(opLogout, loggedOut)
		is(t, s.complete(opPurchase, ipc.ServicesReply{Result: ipc.ServicesReplyCheckout, URL: "https://polar.sh/checkout/qa"}, false, now), module.ErrDenied)
		if v := view(s, now); v.Gate != gateLoggingOut || v.Purchase.Waiting {
			t.Fatal(v)
		}
	})
	t.Run("perfil tras el acuse", func(t *testing.T) {
		s := configured(in)
		s.accepted(opProfile, other)
		s.accepted(opLogout, loggedOut)
		must(t, s.complete(opLogout, accountReply(out), false, now))
		is(t, s.complete(opProfile, accountReply(in), false, now), module.ErrDenied)
		if view(s, now).Session != "signedOut" {
			t.Fatal("resucitó")
		}
		s.accepted(opBegin, begin)
		must(t, s.complete(opBegin, accountReply(in), false, now))
		if view(s, now).Session != "signedIn" {
			t.Fatal("no entra")
		}
	})
	t.Run("sondeo tras cancelar", func(t *testing.T) {
		s := configured(out)
		s.backgroundAccepted(opPoll, now)
		s.accepted(opCancel, cancelled)
		must(t, s.complete(opCancel, accountReply(out), false, now))
		is(t, s.complete(opPoll, accountReply(in), true, now), module.ErrDenied)
		if view(s, now).Session != "signedOut" {
			t.Fatal("resucitó")
		}
	})
	t.Run("solo SignedOut confirma", func(t *testing.T) {
		s := configured(in)
		s.accepted(opLogout, loggedOut)
		is(t, s.complete(opLogout, accountReply(in), false, now), module.ErrDenied)
		if view(s, now).Gate != gateLogoutFailed || len(s.pending) != 0 || s.nextBackground(now) != opPoll {
			t.Fatal(view(s, now).Gate)
		}
	})
}

func TestEmailForm(t *testing.T) {
	now := time.Now()
	t.Run("acceso confirmado cierra el formulario", func(t *testing.T) {
		s := configured(out)
		must(t, s.openEmail("signInCode", now))
		s.accepted(opEmail, emailStart)
		must(t, s.complete(opEmail, accountReply(in), false, now))
		if s.form != nil || view(s, now).Gate != gateNone {
			t.Fatal("sigue")
		}
		is(t, s.openEmail("signInCode", now), module.ErrDenied)
		s.accepted(opLogout, loggedOut)
		must(t, s.complete(opLogout, accountReply(out), false, now))
		if s.form != nil {
			t.Fatal("reaparece")
		}
	})
	t.Run("la espera sobrevive a reabrir", func(t *testing.T) {
		s := configured(out)
		must(t, s.openEmail("signInCode", now))
		must(t, s.complete(opEmail, emailReply(ipc.EmailStageCode, 30, ""), false, now))
		must(t, s.openEmail("signInPassword", now.Add(time.Second)))
		if got := s.form.view(now.Add(time.Second)).RetryAfterSeconds; got != 29 {
			t.Fatal(got)
		}
		s.form = nil
		must(t, s.openEmail("signInCode", now.Add(10*time.Second)))
		intent := EmailIntent{Action: "begin", Mode: "signInCode", Email: "qa@example.invalid"}
		_, err := s.emailCommand(intent, now.Add(10*time.Second))
		is(t, err, errInvalid)
		_, err = s.emailCommand(intent, now.Add(30*time.Second))
		must(t, err)
	})
	t.Run("NeedsSignIn puede abrirlo", func(t *testing.T) {
		s := configured(needs)
		must(t, s.openEmail("signInCode", now))
		if view(s, now).Gate != gateEmail {
			t.Fatal(view(s, now).Gate)
		}
	})
	t.Run("el sondeo lo cierra solo con SignedIn", func(t *testing.T) {
		s := configured(out)
		must(t, s.openEmail("signInCode", now))
		s.accepted(opEmail, emailStart)
		must(t, s.complete(opEmail, emailReply(ipc.EmailStageAuthorizing, 0, ""), false, now))
		if s.form == nil {
			t.Fatal("cerrado antes")
		}
		s.backgroundAccepted(opPoll, now)
		must(t, s.complete(opPoll, accountReply(in), true, now))
		if s.form != nil || view(s, now).Gate != gateNone {
			t.Fatal("sigue")
		}
	})
	t.Run("estado de licencia de fondo", func(t *testing.T) {
		s := configured(out)
		must(t, s.openEmail("signInCode", now))
		s.backgroundAccepted(opLicenseStatus, now)
		session := in
		must(t, s.complete(opLicenseStatus, ipc.ServicesReply{Result: ipc.ServicesReplyLicenseStatus, Session: &session}, true, now))
		if v := view(s, now); s.form != nil || v.Gate != gateNone || v.Email != nil {
			t.Fatal(v)
		}
		_, err := s.emailCommand(EmailIntent{Action: "finish"}, now)
		is(t, err, module.ErrDenied)
	})
}

func TestBrowserClock(t *testing.T) {
	now := time.Now()
	at := func(s int) time.Time { return now.Add(time.Duration(s) * time.Second) }
	s := configured(in)
	must(t, s.reserveBrowser(at(0), false))
	is(t, s.reserveBrowser(at(4), true), module.ErrBusy)
	must(t, s.reserveBrowser(at(5), true))
	s.checkoutOpened(at(5))
	is(t, s.reserveBrowser(at(10), true), module.ErrBusy)
	must(t, s.reserveBrowser(at(10), false))
	s.stopPurchase("stopped")
	is(t, s.reserveBrowser(at(14), true), module.ErrBusy)
	must(t, s.reserveBrowser(at(15), true))
}

func TestDeniedBackgroundPollKeepsBrowserLogin(t *testing.T) {
	now := time.Now()
	s := configured(out)
	s.accepted(opBegin, begin)
	must(t, s.complete(opBegin, accountReply(waiting), false, now))
	s.backgroundAccepted(opPoll, now)
	s.failed(opPoll, module.ErrDenied, true, now)
	if v := view(s, now); v.Gate != gateWaitingBrowser || v.Error != nil {
		t.Fatal(v)
	}
}

const wall = uint64(1_796_000_000_000)
const hour = uint64(60 * 60 * 1000)

func policy(kind string, signed, grace *uint64) *ipc.Policy {
	return &ipc.Policy{Version: ipc.ControlVersion, Epoch: 1, Revision: 1, CheckedAtMs: wall,
		State: ipc.AccessState{Kind: kind}, SignedUntilMs: signed, GraceUntilMs: grace,
		Catalog: ipc.CatalogAccessPro, Tester: true}
}

func u(v uint64) *uint64 { return &v }

var verified = module.AccessView{Verified: true}

func TestLicenseView(t *testing.T) {
	license := func(p *ipc.Policy) *LicenseView { return licenseView(verified, in, p, wall) }
	for signed, status := range map[uint64]string{
		wall + WarnMs + 1: "active", wall + WarnMs: "expiring", wall + WarnMs - 1: "expiring",
		wall + 1: "expiring", wall + 14*24*hour: "active",
	} {
		v := license(policy(ipc.AccessStateActive, u(signed), nil))
		if v == nil || v.Status != status || *v.UntilMs != signed || !v.Tester {
			t.Error(signed, v)
		}
	}
	if v := license(policy(ipc.AccessStateActive, nil, nil)); v == nil || v.Status != "active" || v.UntilMs != nil {
		t.Error("sin fecha", v)
	}
	if v := license(policy(ipc.AccessStateGrace, u(wall-hour), u(wall+hour))); v == nil || v.Status != "grace" || *v.UntilMs != wall+hour {
		t.Error("gracia", v)
	}
	if v := license(policy(ipc.AccessStateGrace, u(wall+30*hour), nil)); v == nil || v.Status != "grace" {
		t.Error("gracia lejana", v)
	}
	if license(policy(ipc.AccessStateGrace, nil, nil)) != nil {
		t.Error("gracia sin fecha")
	}
	// tester sale solo de la política firmada.
	p := policy(ipc.AccessStateActive, u(wall+48*hour), nil)
	p.Tester = false
	if v := licenseView(module.AccessView{Verified: true, Tester: true}, in, p, wall); v == nil || v.Tester {
		t.Error("tester de la vista de acceso")
	}
}

func TestNoLicenseWithoutSessionAccessAndFreshPolicy(t *testing.T) {
	active := policy(ipc.AccessStateActive, u(wall+48*hour), nil)
	for name, got := range map[string]*LicenseView{
		"sin verificar": licenseView(module.AccessView{}, in, active, wall),
		"bloqueada":     licenseView(module.AccessView{Verified: true, Blocked: true}, in, active, wall),
		"sin política":  licenseView(verified, in, nil, wall),
		"cerrada":       licenseView(verified, out, active, wall),
		"pendiente":     licenseView(verified, waiting, active, wall),
		"fecha pasada":  licenseView(verified, in, policy(ipc.AccessStateActive, u(wall), nil), wall),
	} {
		if got != nil {
			t.Error(name, got)
		}
	}
	for _, kind := range []string{ipc.AccessStateNoCredential, ipc.AccessStateExpired, ipc.AccessStateRevoked,
		ipc.AccessStateRecoveryRequired, ipc.AccessStateUnavailable, ipc.AccessStateUpdateRequired, ipc.AccessStateClockBehind} {
		if licenseView(verified, in, policy(kind, u(wall+48*hour), nil), wall) != nil {
			t.Error(kind)
		}
	}
	stale := *active
	stale.CheckedAtMs = wall - 5000
	old := *active
	old.Version--
	if licenseView(verified, in, &stale, wall) != nil || licenseView(verified, in, &old, wall) != nil {
		t.Error("observación vieja")
	}
	if licenseView(verified, needs, active, wall) == nil {
		t.Error("NeedsSignIn conserva la licencia")
	}
}

func TestViewLicenseFollowsTheSessionPolicy(t *testing.T) {
	now := time.Now()
	s := configured(in)
	if s.view(verified, now, wall).License != nil {
		t.Fatal("sin política")
	}
	s.observePolicy(*policy(ipc.AccessStateActive, u(wall+WarnMs), nil), now)
	if v := s.view(verified, now, wall); v.License == nil || v.License.Status != "expiring" {
		t.Fatal(v.License)
	}
	if s.view(module.AccessView{}, now, wall).License != nil {
		t.Fatal("sin acceso")
	}
	observe(&s.reducer, out)
	if s.view(verified, now, wall).License != nil {
		t.Fatal("cerrada")
	}
}

// navigation es lo que la política del reductor permitiría.
func navigation(r *reducer, now uint64) bool {
	return r.transition == idle && !r.loginRequested && r.sessionKnown() && r.policy != nil &&
		verifies(r.session.current(), r.policy, now)
}

func pending(r *reducer) ipc.ServicesReply { return accountReply(waiting) }

func rights(checked uint64) ipc.ServicesReply {
	return ipc.ServicesReply{Result: ipc.ServicesReplyLicense, Policy: ipc.Policy{Version: ipc.ControlVersion,
		Revision: 1, CheckedAtMs: checked, State: ipc.AccessState{Kind: ipc.AccessStateActive}, Engineer: true}}
}

func feed(r *reducer, reply ipc.ServicesReply, account bool) {
	if reply.Result == ipc.ServicesReplyLicense {
		if r.transition == idle && !r.loginRequested && r.sessionKnown() {
			r.observeCorePolicy(reply.Policy)
		}
		return
	}
	r.reduce(&reply, account, false)
}

func TestReducerKeepsTheGate(t *testing.T) {
	failure := ipc.ServicesReply{Result: ipc.ServicesReplyError, Message: "sin red"}
	t.Run("OAuth solo no desbloquea y el supervisor renueva", func(t *testing.T) {
		r := newReducer()
		restored := accountReply(in)
		feed(&r, restored, true)
		if r.nextPoll(&restored) {
			t.Fatal("sondeo de más")
		}
		r.requested(begin)
		wait := pending(&r)
		for range 3 {
			feed(&r, wait, true)
			if !r.nextPoll(&wait) {
				t.Fatal("dejó de sondear")
			}
		}
		feed(&r, restored, true)
		if r.nextPoll(&restored) || navigation(&r, 1000) {
			t.Fatal("desbloqueó sin política")
		}
		r.observeCorePolicy(rights(1000).Policy)
		if !navigation(&r, 1000) || navigation(&r, 3000) {
			t.Fatal("la frescura del núcleo manda")
		}
	})
	t.Run("renovación fallida", func(t *testing.T) {
		for _, result := range []string{ipc.ServicesReplyError, ipc.ServicesReplyDeviceLimit} {
			r := newReducer()
			r.requested(begin)
			account := accountReply(in)
			feed(&r, account, true)
			r.nextPoll(&account)
			if r.renewalAcknowledged(&ipc.ServicesReply{Result: result, Message: "x"}) || r.err == nil || navigation(&r, 1000) {
				t.Fatal(result)
			}
			r.observeCorePolicy(rights(1000).Policy)
			if !navigation(&r, 1000) || navigation(&r, 4000) || r.nextPoll(&account) {
				t.Fatal(result, "política")
			}
		}
	})
	t.Run("ninguna respuesta de licencia deshace el cierre", func(t *testing.T) {
		r := newReducer()
		r.configured = true
		r.requested(begin)
		failed := accountReply(out)
		message := "denied fixture"
		failed.Error = &message
		feed(&r, failed, true)
		if r.nextPoll(&failed) {
			t.Fatal("sondea tras fallar")
		}
		r.requested(begin)
		r.requested(loggedOut)
		feed(&r, accountReply(in), true)
		if !r.required() {
			t.Fatal("entró")
		}
		late := rights(1000)
		for _, ack := range []ipc.ServicesReply{{Result: ipc.ServicesReplyError}, {Result: ipc.ServicesReplyDeviceLimit}, late} {
			if r.renewalAcknowledged(&ack) || r.transition != logout {
				t.Fatal("una renovación tardía canceló el cierre")
			}
		}
		feed(&r, late, false)
		closed := accountReply(out)
		feed(&r, closed, true)
		if r.nextPoll(&closed) {
			t.Fatal("sondeo")
		}
		feed(&r, late, false)
		if r.policy != nil || navigation(&r, 1000) {
			t.Fatal("derechos tras cerrar")
		}
	})
	t.Run("renovar relee la sesión", func(t *testing.T) {
		r := newReducer()
		feed(&r, accountReply(in), true)
		ack := rights(2000)
		if !r.renewalAcknowledged(&ack) {
			t.Fatal("no relee")
		}
		r.observeCorePolicy(ack.Policy)
		feed(&r, accountReply(in), true)
		if !navigation(&r, 2000) {
			t.Fatal("releer la misma sesión retiró la política")
		}
	})
	t.Run("arranque", func(t *testing.T) {
		for _, c := range []struct{ configured, signed bool }{{false, false}, {false, true}, {true, false}, {true, true}} {
			r := reducer{configured: c.configured, sessionChecked: true, session: sessionState{identity: out}}
			if c.signed {
				r.session.identity = in
			}
			if r.required() != (c.configured && !c.signed) {
				t.Fatal(c)
			}
		}
	})
	t.Run("errores", func(t *testing.T) {
		r := reducer{configured: true, session: sessionState{identity: out}}
		for _, signed := range []bool{true, false} {
			session := out
			if signed {
				session = in
			}
			feed(&r, accountReply(session), true)
			if r.required() == signed {
				t.Fatal(signed)
			}
		}
		r.loginRequested = true
		feed(&r, failure, true)
		if !r.required() || r.err == nil {
			t.Fatal("abrió con error")
		}
		feed(&r, ipc.ServicesReply{Result: ipc.ServicesReplyStatus}, true)
		if r.required() {
			t.Fatal("sin configurar no hay puerta")
		}
	})
	t.Run("error de cuenta", func(t *testing.T) {
		r := reducer{configured: true, loginRequested: true, session: sessionState{identity: out}}
		for _, session := range []ipc.AccountSession{waiting, out} {
			reply := accountReply(session)
			message := "error de prueba"
			reply.Error = &message
			feed(&r, reply, true)
			if r.loginRequested != (session == waiting) || r.err == nil || !r.required() || r.nextPoll(&reply) != (session == waiting) {
				t.Fatal(session)
			}
		}
	})
	t.Run("correo: sondea solo tras autorizar", func(t *testing.T) {
		r := newReducer()
		r.requested(emailStart)
		code := emailReply(ipc.EmailStageCode, 30, "")
		feed(&r, code, true)
		if r.loginRequested || r.nextPoll(&code) {
			t.Fatal("código")
		}
		authorizing := emailReply(ipc.EmailStageAuthorizing, 0, "")
		if !r.nextPoll(&authorizing) {
			t.Fatal("autorizando")
		}
		consent := emailReply(ipc.EmailStageConsent, 0, "")
		if r.nextPoll(&consent) {
			t.Fatal("consentimiento")
		}
		r.requested(emailCancel)
		if r.transition != idle {
			t.Fatal("cancelar")
		}
	})
}

func TestFormCommandsAreStageSpecific(t *testing.T) {
	now := time.Now()
	f := &form{mode: "signInPassword", stage: "form", retryAt: now}
	begin := func(mode, email, password string) EmailIntent {
		return EmailIntent{Action: "begin", Mode: mode, Email: email, Password: password}
	}
	ok := begin("signInPassword", "qa@example.invalid", "secret")
	_, err := f.command(ok, now)
	must(t, err)
	for i, intent := range []EmailIntent{
		begin("signInCode", "qa@example.invalid", ""), begin("signInPassword", "", "secret"),
		begin("signInPassword", "missing-at", "secret"), begin("signInPassword", "qa@exa mple.invalid", "secret"),
		begin("signInPassword", "qa@exa\u0085mple.invalid", "secret"),
		begin("signInPassword", strings.Repeat("x", EmailMax)+"@invalid", "secret"),
		begin("signInPassword", "qa@example.invalid", ""),
		begin("signInPassword", "qa@example.invalid", strings.Repeat("x", PasswordMax+1)),
		begin("signInPassword", "qa@example.invalid", "x\x00x"),
		{Action: "verify", Code: "123456"}, {Action: "finish"}, {Action: "reset", Password: "new", SignOutOthers: true},
		{Action: "resend"},
	} {
		if _, err := f.command(intent, now); err != error(errInvalid) {
			t.Error("forma", i, err)
		}
	}
	code := &form{mode: "signInCode", stage: "form", retryAt: now}
	_, err = code.command(begin("signInCode", "qa@example.invalid", ""), now)
	must(t, err)
	_, err = code.command(begin("signInCode", "qa@example.invalid", "unexpected"), now)
	is(t, err, errInvalid)

	f = &form{mode: "recovery", stage: "form", retryAt: now}
	f.accept("code", 2, "Check your email", false, now)
	_, err = f.command(EmailIntent{Action: "verify", Code: "123456"}, now)
	must(t, err)
	for _, bad := range []string{"12345", "1234567", "１２３４５６", "abcdef", "12345\n"} {
		_, err = f.command(EmailIntent{Action: "verify", Code: bad}, now)
		is(t, err, errInvalid)
	}
	_, err = f.command(EmailIntent{Action: "resend"}, now)
	is(t, err, errInvalid)
	if f.view(now.Add(1500*time.Millisecond)).RetryAfterSeconds != 1 {
		t.Fatal("redondeo")
	}
	_, err = f.command(EmailIntent{Action: "resend"}, now.Add(2*time.Second))
	must(t, err)
	f.accept("newPassword", 0, "", false, now)
	_, err = f.command(EmailIntent{Action: "reset", Password: "secret", SignOutOthers: true}, now)
	must(t, err)
	_, err = f.command(EmailIntent{Action: "verify", Code: "123456"}, now)
	is(t, err, errInvalid)
	f.accept("consent", 0, "", false, now)
	_, err = f.command(EmailIntent{Action: "finish"}, now)
	must(t, err)
	f.accept("form", 1<<63, "Restarted", true, now)
	if v := f.view(now); !v.Restarted || v.RetryAfterSeconds != RetryAfterMaxSeconds {
		t.Fatal(v)
	}
}

func TestServiceTextAndPhotos(t *testing.T) {
	if Clean("failed https://private.invalid/?code=secret") != "No se pudo completar el acceso." ||
		Clean("a\n\x00b") != "ab" || len(Clean(strings.Repeat("x", 301))) != 300 {
		t.Error("clean")
	}
	if SafeName("Pilot://qa") != "Pilot qa" || SafeName("Pilot:\n//qa") != "Pilot qa" || strings.Contains(Clean("message:\n//qa"), "://") {
		t.Error("nombre")
	}
	p := func(v string) *string { return photo(&v) }
	if p("/9j/AA==") == nil {
		t.Error("jpeg")
	}
	for _, bad := range []string{"iVBORw==", "/9j/AB==", "/9j/A=AA", "/9j/!!!!", "/9j/é", "/9j/\nAA=", "", strings.Repeat("A", PhotoBase64Max+4)} {
		if p(bad) != nil {
			t.Error("aceptada", bad[:min(len(bad), 12)])
		}
	}
}

func TestClosedDestinations(t *testing.T) {
	for _, ok := range []string{"https://polar.sh/checkout/one", "https://sandbox.polar.sh/checkout/one",
		"https://polar.sh/checkout/one?checkout_id=qa&redirect=true"} {
		if _, allowed := checkoutURL(ok); !allowed {
			t.Error(ok)
		}
	}
	for _, bad := range []string{"file:///C:/Windows/notepad.exe", "javascript:alert(1)", `\\server\share`,
		"ms-settings:privacy", "search-ms:query=test", "steam:run/1", "http://polar.sh/one",
		"https://polar.sh.evil.invalid/one", "https://user:password@polar.sh/checkout/one", "https://polar.sh:8443/checkout/one",
		"https://evil.invalid/checkout/one", "https://polar.sh/user?checkout_id=qa", "https://polar.sh/checkout/../user?checkout_id=qa",
		"https://polar.sh/checkout/%2e%2e/user", "https://polar.sh/\n", `https://polar.sh\@evil.invalid/checkout/qa`,
		"https://polar.sh/checkout/qa#fragment", "https://polar.sh./checkout/qa", "https://pоlar.sh/checkout/qa"} {
		if _, allowed := checkoutURL(bad); allowed {
			t.Error("abierta", bad)
		}
	}
	if got, _ := normalized("HTTPS://POLAR.SH:443/checkout/qa?state=qa", []string{"polar.sh"}); got != "https://polar.sh/checkout/qa?state=qa" {
		t.Error(got)
	}
}

func TestLoginLinkOnlyForTheBuildIssuer(t *testing.T) {
	const issuer = "https://issuer.invalid"
	got, ok := loginURL("HTTPS://ISSUER.INVALID:443/a/../oauth/authorize?state=qa&code_challenge=qa", issuer)
	if !ok || got != "https://issuer.invalid/oauth/authorize?state=qa&code_challenge=qa" {
		t.Fatal(got)
	}
	for _, bad := range []string{"javascript:alert(1)", "https://issuer.invalid/\x00", "", "https://other.invalid/authorize?state=qa",
		"https://user@issuer.invalid/a?state=qa", "https://issuer.invalid:8443/a?state=qa", `https://issuer.invalid\@evil.invalid/a`,
		`https://issuer.invalid/a?state=\qa`, "https://issuer.invalid/a#fragment", "https://issuer.invalid./a",
		"https://іssuer.invalid/a", "https://xn--issuer-9jg.invalid/a"} {
		if _, ok := loginURL(bad, issuer); ok {
			t.Error(bad)
		}
	}
	if _, ok := loginURL("https://issuer.invalid/a", ""); ok {
		t.Error("sin issuer")
	}
}

func TestPortalComesFromTheBuild(t *testing.T) {
	defer func(issuer, url string) { services.ClerkIssuer, services.AccountPortalURL = issuer, url }(services.ClerkIssuer, services.AccountPortalURL)
	services.ClerkIssuer, services.AccountPortalURL = "https://clerk.vantare.app", "https://accounts.vantare.app"
	if portal() != "https://accounts.vantare.app/user" || !clipboardConfigured() {
		t.Fatal(portal())
	}
	services.AccountPortalURL = "file:///portal"
	if portal() != "" {
		t.Fatal("una configuración inválida no cae a otra instancia")
	}
	services.ClerkIssuer = "file:///issuer"
	if clipboardConfigured() {
		t.Fatal("portapapeles sin issuer")
	}
}

func TestClipboardRetriesAreBounded(t *testing.T) {
	attempts := 0
	var waits []time.Duration
	wait := func(d time.Duration) { waits = append(waits, d) }
	if openWithRetry(func() bool { attempts++; return false }, wait) || attempts != 4 || len(waits) != 3 || waits[2] != 30*time.Millisecond {
		t.Fatal(attempts, waits)
	}
	attempts, waits = 0, nil
	if !openWithRetry(func() bool { attempts++; return attempts == 2 }, wait) || len(waits) != 1 {
		t.Fatal(attempts)
	}
}
