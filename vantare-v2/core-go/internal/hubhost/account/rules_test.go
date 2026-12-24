package account

import (
	"testing"
	"time"

	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/ipc"
	"vantare/core/internal/services"
)

// Si el acceso termina antes de que llegue el enlace, no se copia (start hace
// fallar la prueba si se toca el portapapeles).
func TestALinkThatIsNoLongerOfferedIsNotCopied(t *testing.T) {
	// El enlace es válido: lo único que lo rechaza es que ya no se ofrece.
	defer func(issuer string) { services.ClerkIssuer = issuer }(services.ClerkIssuer)
	services.ClerkIssuer = "https://issuer.invalid"
	m, h := start(t)
	must(t, m.state.complete(opPoll, accountReply(waiting), true, time.Now()))
	_, err := ask(m, h, 1, "account.copyLink", "")
	is(t, err, module.ErrLater)
	must(t, m.state.complete(opPoll, accountReply(in), true, time.Now()))
	_, err = done(h, 0, ipc.ServicesReply{Result: ipc.ServicesReplyAccountLink, AccountLinkURL: "https://issuer.invalid/a"})
	is(t, err, module.ErrDenied)
}

type closingHost struct{ *host }

func (closingHost) Closing() bool { return true }

func TestAClosingHubDoesNotPollTheAccount(t *testing.T) {
	m, h := start(t)
	m.state.statusDone = false
	h.subscribed = true
	must(t, m.Tick(closingHost{h}))
	if len(h.commands) != 0 {
		t.Fatal(h.commands)
	}
}

func TestTheProfileNameNeverCarriesAnAddress(t *testing.T) {
	reply := accountReply(in)
	reply.Profile = &ipc.AccountProfile{Name: "https://qa.invalid"}
	if got := sanitize(reply).Profile.Name; got != "https qa.invalid" {
		t.Fatal(got)
	}
	m, _ := start(t)
	must(t, m.state.complete(opPoll, reply, true, time.Now()))
	if m.state.name != "https qa.invalid" {
		t.Fatal(m.state.name)
	}
}
