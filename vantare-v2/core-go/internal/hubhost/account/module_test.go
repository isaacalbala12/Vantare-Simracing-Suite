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

type sent struct {
	id      uint32
	command ipc.ServicesCommand
	remote  *module.Remote
}

type host struct {
	module.Host
	status     module.CoreStatus
	subscribed bool
	sent       []sent
	background []func(module.Host, any, error) error
	commands   []string
	events     int
	refuse     error
}

func (h *host) Status() module.CoreStatus { return h.status }
func (h *host) Closing() bool             { return false }
func (h *host) Now() time.Time            { return time.Now() }
func (h *host) Subscribed(string) bool    { return h.subscribed }
func (h *host) Policy() any               { return nil }
func (h *host) Emit(string, any) error    { h.events++; return nil }
func (h *host) Ask(id uint32, _ string, r *module.Remote) error {
	if h.refuse != nil {
		return h.refuse
	}
	h.sent = append(h.sent, sent{id, r.Command.(ipc.ServicesCommand), r})
	return nil
}
func (h *host) Background(command any, done func(module.Host, any, error) error) error {
	h.commands = append(h.commands, command.(ipc.ServicesCommand).Command)
	h.background = append(h.background, done)
	return nil
}

func start(t *testing.T) (*Module, *host) {
	t.Helper()
	m := New(Options{})
	m.copy = func(string) error { t.Fatal("portapapeles"); return nil }
	m.state.reducer.configured, m.state.reducer.sessionChecked, m.state.statusDone = true, true, true
	return m, &host{status: module.CoreStatus{Services: module.Connected}}
}

func ask(m *Module, h *host, id uint32, method, fields string) (any, error) {
	return m.Request(h, id, method, json.RawMessage(`{"method":"`+method+`"`+fields+`}`))
}

func done(h *host, i int, value ipc.ServicesReply) (any, error) {
	return h.sent[i].remote.Done(h, value, nil)
}

func TestEmailCancelIsPrioritizedAndLateReplyIsDenied(t *testing.T) {
	m, h := start(t)
	_, err := ask(m, h, 1, "account.email", `,"action":{"action":"open","mode":"signInCode"}`)
	must(t, err)
	_, err = ask(m, h, 2, "account.email", `,"action":{"action":"begin","mode":"signInCode","email":"qa@example.invalid","password":""}`)
	is(t, err, module.ErrLater)
	_, err = ask(m, h, 3, "account.email", `,"action":{"action":"cancel"}`)
	is(t, err, module.ErrLater)
	if h.sent[1].command.Command != ipc.ServicesCommandAccountCancel || m.view(h).Email != nil {
		t.Fatal(h.sent)
	}
	_, err = done(h, 0, emailReply(ipc.EmailStageCode, 30, "late"))
	is(t, err, module.ErrDenied)
	if v := m.view(h); v.Email != nil || v.Gate != gateCanceling {
		t.Fatal(v)
	}
	_, err = done(h, 1, accountReply(out))
	must(t, err)
	if m.view(h).Gate != gateChoose {
		t.Fatal(m.view(h).Gate)
	}
}

func TestRejectedBeforeTheServiceQueue(t *testing.T) {
	m, h := start(t)
	_, err := ask(m, h, 1, "account.email", `,"action":{"action":"verify","code":"123456"}`)
	is(t, err, errInvalid)
	for _, method := range []string{"account.copyLink", "account.photoRefresh", "account.deviceReset", "account.back", "account.portal"} {
		fields := ""
		if method == "account.portal" {
			fields = `,"page":"profile"`
		}
		_, err := ask(m, h, 2, method, fields)
		is(t, err, module.ErrDenied)
	}
	_, err = ask(m, h, 3, "account.purchase", `,"product":"founders"`)
	is(t, err, module.ErrDenied)
	m.state.reducer.configured = false
	for _, method := range []string{"account.begin", "account.logout", "account.choose", "account.check"} {
		_, err := ask(m, h, 4, method, "")
		is(t, err, module.ErrDenied)
	}
	for _, params := range []string{`{"method":"account.purchase","product":"free"}`, `{"method":"account.get","x":1}`, `{"method":"account.portal","page":"billing"}`} {
		var head struct {
			Method string `json:"method"`
		}
		_ = json.Unmarshal([]byte(params), &head)
		if _, err := m.Request(h, 5, head.Method, json.RawMessage(params)); err == nil {
			t.Error(params)
		}
	}
	if len(h.sent) != 0 {
		t.Fatal(h.sent)
	}
}

func TestARefusedRequestLeavesNoTrace(t *testing.T) {
	m, h := start(t)
	h.refuse = module.ErrCoreUnavailable
	changed := 0
	m.options.IdentityChanging = func() { changed++ }
	_, err := ask(m, h, 1, "account.begin", "")
	is(t, err, module.ErrCoreUnavailable)
	if len(m.state.pending) != 0 || changed != 0 {
		t.Fatal("anotada sin aceptarse")
	}
	h.refuse = nil
	_, err = ask(m, h, 1, "account.begin", "")
	is(t, err, module.ErrLater)
	_, err = ask(m, h, 2, "account.retry", "")
	is(t, err, module.ErrBusy)
	if len(h.sent) != 1 || changed != 1 {
		t.Fatal(h.sent)
	}
}

func TestLateCopyLinkNeverReachesTheClipboard(t *testing.T) {
	m, h := start(t)
	must(t, m.state.complete(opPoll, accountReply(waiting), true, time.Now()))
	_, err := ask(m, h, 10, "account.copyLink", "")
	is(t, err, module.ErrLater)
	_, err = ask(m, h, 11, "account.cancel", "")
	is(t, err, module.ErrLater)
	_, err = done(h, 0, ipc.ServicesReply{Result: ipc.ServicesReplyAccountLink, AccountLinkURL: "https://issuer.invalid/authorize?state=private-qa"})
	is(t, err, module.ErrDenied)
}

func TestCopyLinkAndCheckoutGoThroughClosedDestinations(t *testing.T) {
	defer func(issuer string) { services.ClerkIssuer = issuer }(services.ClerkIssuer)
	services.ClerkIssuer = "https://issuer.invalid"
	m, h := start(t)
	var copied, opened []string
	m.copy = func(v string) error { copied = append(copied, v); return nil }
	m.options.Browser = func(v string) error { opened = append(opened, v); return nil }
	link := func(url ipc.LoginLink) error {
		m.state.reducer.requested(begin)
		must(t, m.state.complete(opPoll, accountReply(waiting), true, time.Now()))
		_, err := ask(m, h, 1, "account.copyLink", "")
		is(t, err, module.ErrLater)
		_, err = done(h, len(h.sent)-1, ipc.ServicesReply{Result: ipc.ServicesReplyAccountLink, AccountLinkURL: url})
		return err
	}
	is(t, link("https://evil.invalid/a"), module.ErrDenied)
	must(t, link("https://issuer.invalid/a?state=qa"))
	if len(copied) != 1 || !m.view(h).CopyLink.Copied {
		t.Fatal(copied)
	}
	checkout := func(url string) error {
		m.state.browserAfter = time.Time{}
		m.state.reducer.transition, m.state.reducer.loginRequested = idle, false
		observe(&m.state.reducer, in)
		_, err := ask(m, h, 2, "account.purchase", `,"product":"founders"`)
		is(t, err, module.ErrLater)
		_, err = done(h, len(h.sent)-1, ipc.ServicesReply{Result: ipc.ServicesReplyCheckout, URL: url})
		return err
	}
	is(t, checkout("https://evil.invalid/checkout/a"), module.ErrDenied)
	must(t, checkout("https://polar.sh/checkout/qa"))
	if len(opened) != 1 || !m.view(h).Purchase.Waiting {
		t.Fatal(opened)
	}
	raw, _ := json.Marshal(m.view(h))
	if strings.Contains(string(raw), "https://") {
		t.Fatal(string(raw))
	}
}

func TestPollingPublishesOnlyChangesAndNeverOnTrack(t *testing.T) {
	m, h := start(t)
	m.state.statusDone = false
	must(t, m.Tick(h))
	if len(h.commands) != 0 {
		t.Fatal("sondea sin que nadie mire")
	}
	h.subscribed, h.status.Live = true, true
	must(t, m.Tick(h))
	if len(h.commands) != 0 || h.events != 1 {
		t.Fatal(h.commands, h.events)
	}
	h.status.Live = false
	h.status.Services = module.Unavailable
	must(t, m.Tick(h))
	h.status.Services = module.Connected
	must(t, m.Tick(h))
	if len(h.commands) != 1 || h.commands[0] != ipc.ServicesCommandStatus || h.events != 1 {
		t.Fatal(h.commands, h.events)
	}
	must(t, m.Tick(h))
	if len(h.commands) != 1 {
		t.Fatal("solo un sondeo a la vez")
	}
	must(t, h.background[0](h, ipc.ServicesReply{Result: ipc.ServicesReplyStatus, AccountConfigured: true, Message: "listo"}, nil))
	must(t, m.Tick(h))
	if !m.state.statusDone || h.events != 2 {
		t.Fatal(h.events)
	}
}
