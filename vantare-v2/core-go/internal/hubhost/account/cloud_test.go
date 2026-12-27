package account

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/ipc"
)

const mail = "piloto@example.com"

func cloudReply(state string) ipc.ServicesReply {
	result := ipc.CloudResult{State: state}
	switch state {
	case ipc.CloudReady:
		result.Data = &ipc.CloudData{Email: mail, Plan: ipc.CloudPlan{Kind: "tester"}}
	case ipc.CloudDeleted:
		result.SignedOut = true
	}
	return ipc.ServicesReply{Result: ipc.ServicesReplyCloudAccount, Cloud: result}
}

// loaded es un módulo con sesión y la cuenta del servidor en el estado dado.
func loaded(t *testing.T, status string) (*Module, *host) {
	t.Helper()
	m, h := start(t)
	observe(&m.state.reducer, in)
	h.subscribed = true
	_, err := ask(m, h, 1, "account.refresh", "")
	must(t, err)
	must(t, m.Tick(h))
	if len(h.commands) != 1 || h.commands[0] != ipc.ServicesCommandCloudAccount {
		t.Fatal(h.commands)
	}
	must(t, h.background[0](h, cloudReply(status), nil))
	return m, h
}

func erase(m *Module, h *host, confirm string) error {
	_, err := ask(m, h, 2, "account.delete", `,"confirmEmail":"`+confirm+`"`)
	return err
}

func TestAccountDataArrivesInTheBackground(t *testing.T) {
	m, h := loaded(t, ipc.CloudReady)
	v := m.view(h)
	if v.Cloud.Status != ipc.CloudReady || v.Cloud.Account.Email != mail || v.Cloud.Deletion != deletionIdle {
		t.Fatal(v.Cloud)
	}
	// Releer y fallar no borra lo que ya se sabía.
	_, err := ask(m, h, 3, "account.refresh", "")
	must(t, err)
	must(t, m.Tick(h))
	must(t, h.background[len(h.background)-1](h, cloudReply(ipc.CloudFailed), nil))
	if v := m.view(h); v.Cloud.Status != ipc.CloudReady || v.Cloud.Account == nil {
		t.Fatal(v.Cloud)
	}
}

func TestDeleteNeedsTheOfferAndTheRightEmail(t *testing.T) {
	m, h := loaded(t, ipc.CloudNotOffered)
	is(t, erase(m, h, mail), module.ErrDenied)
	m, h = loaded(t, ipc.CloudReady)
	is(t, erase(m, h, "otro@example.com"), errInvalid)
	if len(h.sent) != 0 {
		t.Fatal(h.sent)
	}
	is(t, erase(m, h, "PILOTO@example.com"), module.ErrLater)
	if m.view(h).Cloud.Deletion != deletionWorking || h.sent[0].command.ConfirmEmail != "PILOTO@example.com" {
		t.Fatal(m.view(h).Cloud)
	}
	// Mientras borra no se pide otra vez.
	if err := erase(m, h, mail); err == nil || len(h.sent) != 1 {
		t.Fatal(err)
	}
}

func TestOnlyTheServerConfirmationSaysDeleted(t *testing.T) {
	for _, state := range []string{ipc.CloudUnconfirmed, ipc.CloudIncomplete, ipc.CloudCheckoutPending,
		ipc.CloudProtected, ipc.CloudMismatch, ipc.CloudRateLimited, ipc.CloudForbidden, ipc.CloudFailed, "cut", "error"} {
		m, h := loaded(t, ipc.CloudReady)
		is(t, erase(m, h, mail), module.ErrLater)
		reply, want := cloudReply(state), state
		var failed error
		switch state {
		case "cut":
			failed, want = module.ErrLater, ipc.CloudUnconfirmed
		case "error":
			message := "sin respuesta"
			reply, want = ipc.ServicesReply{Result: ipc.ServicesReplyError, Error: &message}, ipc.CloudUnconfirmed
		}
		h.sent[0].remote.Done(h, reply, failed)
		v := m.view(h)
		if v.Cloud.Deletion != want || !m.SignedIn() {
			t.Fatal(state, v.Cloud.Deletion, v.Gate)
		}
		// Y deja reintentar.
		is(t, erase(m, h, mail), module.ErrLater)
	}
	m, h := loaded(t, ipc.CloudReady)
	is(t, erase(m, h, mail), module.ErrLater)
	_, err := done(h, 0, cloudReply(ipc.CloudDeleted))
	must(t, err)
	v := m.view(h)
	if v.Cloud.Deletion != ipc.CloudDeleted || v.Cloud.Account != nil || m.SignedIn() {
		t.Fatal(v.Cloud, v.Gate)
	}
	raw, _ := json.Marshal(v)
	if strings.Contains(string(raw), mail) {
		t.Fatal(string(raw))
	}
}

func TestIncompleteDeletionAcceptsTheEmailAsTyped(t *testing.T) {
	m, h := loaded(t, ipc.CloudIncomplete)
	is(t, erase(m, h, ""), errInvalid)
	is(t, erase(m, h, mail), module.ErrLater)
}

func TestDeviceCooldownShowsUntilWhen(t *testing.T) {
	s := configured(in)
	until := uint64(1798367400000)
	must(t, s.complete(opReset, ipc.ServicesReply{Result: ipc.ServicesReplyDeviceCooldown, ExpiresAt: &until}, false, time.Now()))
	if v := view(s, time.Now()); v.DeviceResetAtMs == nil || *v.DeviceResetAtMs != until {
		t.Fatal(v.DeviceResetAtMs)
	}
}

func TestBillingPortalOpensOnlyPolar(t *testing.T) {
	m, h := loaded(t, ipc.CloudReady)
	var opened []string
	m.options.Browser = func(v string) error { opened = append(opened, v); return nil }
	for i, c := range []struct {
		url   string
		opens int
	}{{"https://evil.invalid/portal", 0}, {"https://polar.sh/vantare/portal", 1}} {
		m.state.browserAfter = time.Time{}
		_, err := ask(m, h, uint32(10+i), "account.portal", `,"page":"billing"`)
		is(t, err, module.ErrLater)
		done(h, len(h.sent)-1, ipc.ServicesReply{Result: ipc.ServicesReplyBillingPortal, URL: c.url})
		if len(opened) != c.opens {
			t.Fatal(c.url, opened)
		}
	}
}
