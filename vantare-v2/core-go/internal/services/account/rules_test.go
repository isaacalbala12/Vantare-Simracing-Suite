package account

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"vantare/core/internal/ipc"
	"vantare/core/internal/services"
	. "vantare/core/internal/services/servicestest"
)

func TestDiscoveryBelongsToTheConfiguredIssuer(t *testing.T) {
	s := Start(t)
	s.Script(Reply{200, fmt.Sprintf(`{"issuer":"https://other.invalid","authorization_endpoint":%q,"token_endpoint":%q,"userinfo_endpoint":%q,"code_challenge_methods_supported":["S256"]}`,
		s.URL("authorize"), s.URL("token"), s.URL("userinfo"))})
	redirect, _ := services.ParseURL("http://127.0.0.1:0/callback")
	_, err := Discover(HTTP(t), s.Base, "fixture", redirect)
	IsErr(t, err, services.ErrProtocol)
}

func TestSignInDeadlines(t *testing.T) {
	a := restore(t, testOAuth(Start(t), ""), NewStore())
	params := begin(t, a)
	if left := time.Until(a.attempt.deadline); left > 3*time.Minute || left < 3*time.Minute-10*time.Second {
		t.Fatal("el acceso vive tres minutos", left)
	}
	// Un emisor local que no termina su petición retiene como mucho 3 s.
	conn := dial(t, params.Get("redirect_uri"))
	fmt.Fprint(conn, "GET /callback")
	done := make(chan error, 1)
	start := time.Now()
	go func() {
		_, err := a.PollLogin()
		done <- err
	}()
	select {
	case err := <-done:
		IsErr(t, err, services.ErrProtocol)
		if time.Since(start) < 2*time.Second {
			t.Fatal("cortó antes de tiempo")
		}
	case <-time.After(6 * time.Second):
		conn.Close()
		<-done
		t.Fatal("sigue leyendo")
	}
}

func TestTheSignInCannotChangeMidway(t *testing.T) {
	other := attemptReply("needs_first_factor", false)
	other[1] = strings.Replace(other[1].(string), "sia_fixture", "sia_other", 1)
	s := emailServer(t)
	s.Script(metadata(s), empty, attemptReply("needs_first_factor", false), other)
	actFails(t, emailAccount(t, s, NewStore()), begins(ipc.EmailModeSignInCode), 100, services.ErrProtocol)
}

func TestAnInactiveSessionNeedsTheBrowser(t *testing.T) {
	reply := attemptReply("complete", false)
	reply[1] = strings.Replace(reply[1].(string), `"status":"active"`, `"status":"pending"`, 1)
	s := emailServer(t)
	s.Script(metadata(s), empty, reply)
	a := emailAccount(t, s, NewStore())
	actFails(t, a, begins(ipc.EmailModeSignInPassword), 100, services.ErrUnsupported)
	if a.EmailReply(100, nil).Stage != ipc.EmailStageHostedRequired {
		t.Fatal("etapa")
	}
}

func TestTheRemoteWaitIsBounded(t *testing.T) {
	for header, want := range map[string]uint64{"100000": 600, "0": 1, "45": 45} {
		s := emailServer(t)
		s.RetryAfter = header
		s.Script(metadata(s), Reply{429, "{}"})
		a := emailAccount(t, s, NewStore())
		actFails(t, a, begins(ipc.EmailModeSignInCode), 100, services.ErrBusy)
		if got := a.EmailReply(100, nil).RetryAfterSeconds; got != want {
			t.Error(header, got)
		}
	}
}

// La aprobación no se espera más allá de lo que vive el código del dispositivo.
func TestTheDeviceCodeBoundsTheWait(t *testing.T) {
	short := Reply{200, `{"device_code":"d","user_code":"C","expires_in":10,"interval":5}`}
	_, _, a := ready(t, short, empty, waiting, waiting, waiting, waiting, waiting)
	h := HTTP(t)
	ticket := act(t, a, finish, 101)
	for _, step := range []struct {
		ticket *Exchange
		now    uint64
	}{{ticket, 101}, {nil, 106}} {
		if _, err := a.ExchangeEmail(h, step.ticket, step.now); err != nil {
			t.Fatal(step.now, err)
		}
	}
	_, err := a.ExchangeEmail(h, nil, 111)
	IsErr(t, err, services.ErrPending)
}

func TestADevicePollingIntervalIsBounded(t *testing.T) {
	_, _, a := ready(t, Reply{200, `{"device_code":"d","user_code":"C","expires_in":300,"interval":61}`}, empty)
	actFails(t, a, finish, 101, services.ErrProtocol)
}
