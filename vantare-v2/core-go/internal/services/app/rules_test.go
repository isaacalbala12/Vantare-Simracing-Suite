package app

import (
	"reflect"
	"testing"

	"vantare/core/internal/ipc"
	"vantare/core/internal/services"
	"vantare/core/internal/services/bridge"
	. "vantare/core/internal/services/servicestest"
)

func TestTheSessionIsRenewedOneMinuteEarly(t *testing.T) {
	// La sesión de la prueba caduca en 1000.
	for now, requests := range map[uint64]int{939: 0, 940: 2} {
		s := Start(t, tokenReply, userReply)
		a := fixtureApp(t, s, "user_fixture", now)
		a.AttachCore(startCore(t).link)
		if err := a.ensureOAuth(now, false); err != nil || len(s.Requests()) != requests {
			t.Error(now, err, len(s.Requests()))
		}
	}
}

// Salir, un 401 al enviar o un refresh rechazado olvidan la sesión de datos.
func TestTheDataSessionIsForgotten(t *testing.T) {
	needsSignIn := map[string]any{"state": "NeedsSignIn", "version": 1}
	for name, c := range map[string]struct {
		replies []Reply
		now     uint64
		command string
		signIn  bool
	}{
		"salir":            {command: ipc.ServicesCommandLogout, now: 100},
		"envío sin sesión": {command: ipc.ServicesCommandTriageSend, now: 100, signIn: true},
		"refresh rechazado": {replies: []Reply{{400, `{"error":"invalid_grant"}`}}, now: 1000,
			command: ipc.ServicesCommandAccountRenew},
	} {
		s := Start(t, c.replies...)
		a := fixtureApp(t, s, "user_fixture", c.now)
		a.AttachCore(startCore(t).link)
		if c.signIn {
			needsSignIn["session"] = map[string]any{"identity": map[string]string{"issuer": s.Base.String(), "subject": "user_fixture"},
				"client_id": "public-fixture", "access": "a", "refresh": "r", "expires_at": 1000}
			if err := a.store.Save("account", needsSignIn); err != nil {
				t.Fatal(err)
			}
			a.bridge = bridgeTo(s, s.Base)
		}
		a.dataSession = &bridge.Session{}
		a.Handle(command(c.command))
		if a.dataSession != nil {
			t.Error(name)
		}
	}
}

// El registro del triaje de una cuenta no pasa a la siguiente.
func TestAnotherAccountStartsWithAnEmptyTriageLog(t *testing.T) {
	s := Start(t, tokenReply, Reply{200, `{"sub":"user_other"}`})
	a := fixtureApp(t, s, "user_fixture", 100)
	a.AttachCore(startCore(t).link)
	var login string
	a.openBrowser = func(u string) error { login = u; return nil }
	a.triage.Record(100, true, "request")
	a.Handle(command(ipc.ServicesCommandAccountBegin))
	callback(t, login)
	a.Handle(command(ipc.ServicesCommandAccountPoll))
	// Solo queda la orden que cambió de cuenta.
	if got := reflect.ValueOf(&a.triage).Elem().FieldByName("logs").Len(); got != 1 {
		t.Fatal(got)
	}
}

func TestMailConsentNeedsAMatchingAcknowledgement(t *testing.T) {
	ack := func(ok, consent bool) Reply {
		return Reply{200, map[bool]map[bool]string{
			true:  {true: `{"version":1,"ok":true,"consent":true,"locale":"es","revision":2}`, false: `{"version":1,"ok":true,"consent":false,"locale":"es","revision":2}`},
			false: {true: `{"version":1,"ok":false,"consent":true,"locale":"es","revision":2}`},
		}[ok][consent]}
	}
	for name, c := range map[string]struct {
		reply Reply
		want  error
	}{"sin ok": {ack(false, true), services.ErrProtocol}, "otro permiso": {ack(true, false), services.ErrProtocol}, "acuse": {ack(true, true), nil}} {
		s := Start(t, c.reply)
		a := fixtureApp(t, s, "user_fixture", 100)
		_, err := mailConsent(a.http, a, "bearer", ipc.ServicesCommand{Command: ipc.ServicesCommandMailConsentSet, Consent: true})
		if err != c.want {
			t.Error(name, err)
		}
	}
}
