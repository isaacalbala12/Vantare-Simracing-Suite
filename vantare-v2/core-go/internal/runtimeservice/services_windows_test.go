package runtimeservice

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"sync"
	"testing"
	"time"

	"vantare/core/internal/ipc"
	"vantare/core/internal/ipc/pipe"
	"vantare/core/internal/services/process"
)

// fakeHelper hace de vantare-services.
type fakeHelper struct {
	mu        sync.Mutex
	replies   map[string]ipc.ServicesReply
	sent      []string
	dead      bool
	closed    int
	cancelled int
	probeErr  error
	block     chan struct{} // si existe, la orden bloqueada espera a Cancel
}

func (f *fakeHelper) Running() bool { f.mu.Lock(); defer f.mu.Unlock(); return !f.dead }
func (f *fakeHelper) Request(c ipc.ServicesCommand) (ipc.ServicesReply, error) {
	f.mu.Lock()
	f.sent = append(f.sent, c.Command)
	reply, ok := f.replies[c.Command]
	probe, block := f.probeErr, f.block
	f.mu.Unlock()
	if c.Command == ipc.ServicesCommandStatus && probe != nil {
		return ipc.ServicesReply{}, probe
	}
	if block != nil && c.Command == ipc.ServicesCommandRoadmapRefresh {
		<-block
		return ipc.ServicesReply{}, &HelperError{Message: "cancelada", Diagnostic: "services-disconnected"}
	}
	if !ok {
		reply = ipc.ServicesReply{Result: ipc.ServicesReplyStatus, Message: "ok"}
	}
	return reply, nil
}
func (f *fakeHelper) Cancel() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cancelled++
	if f.block != nil && f.cancelled == 1 {
		close(f.block)
	}
}
func (f *fakeHelper) Close()               { f.mu.Lock(); f.closed++; f.mu.Unlock() }
func (f *fakeHelper) SetBackground() error { return nil }

type harness struct {
	*ServicesHost
	helper  *fakeHelper
	starts  int
	policy  ipc.Policy
	readErr error
	clock   time.Time
}

func newHarness(t *testing.T) *harness {
	stop, err := pipe.NewEvent()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stop.Close() })
	h := &harness{helper: &fakeHelper{replies: map[string]ipc.ServicesReply{}}, clock: start, policy: activePolicy()}
	h.ServicesHost = newServicesHost(ServicesOptions{
		StartHelper: func(string, string, ipc.CoreLink) (Helper, error) { h.starts++; return h.helper, nil },
		ReadPolicy: func(ipc.CoreLink, *pipe.Event) (ipc.Policy, error) {
			p := h.policy
			p.CheckedAtMs = uint64(time.Now().UnixMilli())
			return p, h.readErr
		},
		now:  func() time.Time { return h.clock },
		wall: ipc.WallMS,
	})
	h.stop = stop
	return h
}

func (h *harness) do(name string) ipc.ServicesReply { return h.handle(command(name)) }

func (h *harness) session() {
	h.helper.replies[ipc.ServicesCommandAccountPoll] = accountReply(ipc.AccountSessionSignedIn)
	h.do(ipc.ServicesCommandAccountPoll)
}

func TestGameClosesServicesOnlyWithASavedLicenseAndNoSignIn(t *testing.T) {
	p := activePolicy()
	p.Live = true
	for _, c := range []struct {
		live, access, signingIn, closes bool
	}{
		{true, true, false, true}, {true, true, true, false}, {true, false, false, false}, {false, true, false, false},
	} {
		p.Live, p.State.Kind = c.live, ipc.AccessStateActive
		if !c.access {
			p.State.Kind = ipc.AccessStateNoCredential
		}
		if closesForGame(p, c.signingIn) != c.closes {
			t.Error(c)
		}
	}
}

func TestHelperAdmission(t *testing.T) {
	stale := basePolicy() // no vigente
	for _, c := range []struct {
		name  string
		allow bool
	}{
		{ipc.ServicesCommandLogout, true}, {ipc.ServicesCommandAccountBegin, true},
		{ipc.ServicesCommandDeviceReset, true}, {ipc.ServicesCommandRoadmapRefresh, false},
	} {
		if helperAllowed(stale, command(c.name)) != c.allow {
			t.Error(c.name)
		}
	}
}

func TestTheHelperIsOnDemandAndClosedForTheGame(t *testing.T) {
	h := newHarness(t)
	if reply := h.do(ipc.ServicesCommandLicenseStatus); reply.Result != ipc.ServicesReplyLicenseStatus || h.starts != 0 {
		t.Fatal(reply, h.starts)
	}
	if reply := h.do(ipc.ServicesCommandProbe); reply.Result != ipc.ServicesReplyLicense || reply.Message != "Política vigente del núcleo" {
		t.Fatal(reply)
	}
	h.do(ipc.ServicesCommandAccountPoll)
	h.do(ipc.ServicesCommandAccountPoll)
	// Sondeo local antes de la orden solo con el auxiliar ya arrancado.
	if h.starts != 1 || !slices.Equal(h.helper.sent, []string{"AccountPoll", "Status", "AccountPoll"}) {
		t.Fatal(h.starts, h.helper.sent)
	}
	h.policy.Live = true
	reply := h.do(ipc.ServicesCommandRoadmapRefresh)
	if reply.Message != "servicios cerrados durante el juego" || h.helper.closed != 1 || h.helper.sent[len(h.helper.sent)-1] != "Shutdown" {
		t.Fatal(reply, h.helper.sent)
	}
	h.readErr = errors.New("sin núcleo")
	if reply := h.do(ipc.ServicesCommandAccountPoll); reply.Message != "núcleo de derechos no disponible" {
		t.Fatal(reply)
	}
	h.readErr = fmt.Errorf("control: %w", ipc.VersionMismatch{})
	if reply := h.do(ipc.ServicesCommandLicenseStatus); reply.Message != ipc.VersionErrorMessage {
		t.Fatal(reply)
	}
}

func TestADeadOrBrokenHelperIsReplacedBeforeTheUserRequest(t *testing.T) {
	h := newHarness(t)
	h.do(ipc.ServicesCommandAccountPoll)
	h.helper.dead = true
	h.helper.replies[ipc.ServicesCommandAccountPoll] = accountReply(ipc.AccountSessionSignedIn)
	h.do(ipc.ServicesCommandAccountPoll)
	if h.starts != 2 {
		t.Fatal(h.starts)
	}
	h.helper.dead = false
	h.helper.probeErr = &HelperError{Reconnect: true}
	if reply := h.do(ipc.ServicesCommandRoadmapRefresh); reply.Result != ipc.ServicesReplyStatus || h.starts != 3 {
		t.Fatal(reply, h.starts)
	}
	h.helper.probeErr = &HelperError{Message: "respuesta de servicios inválida"}
	if reply := h.do(ipc.ServicesCommandRoadmapRefresh); reply.Message != "respuesta de servicios inválida" || h.starts != 3 {
		t.Fatal(reply, h.starts)
	}
}

func TestSignInProtectsServicesAndLogoutResets(t *testing.T) {
	h := newHarness(t)
	h.helper.replies[ipc.ServicesCommandAccountBegin] = accountReply(ipc.AccountSessionPending)
	h.do(ipc.ServicesCommandAccountBegin)
	if !h.signingIn() {
		t.Fatal("OAuth pendiente")
	}
	h.policy.Live = true
	if reply := h.do(ipc.ServicesCommandAccountPoll); reply.Result == ipc.ServicesReplyError {
		t.Fatal("un acceso a medias se sigue sirviendo", reply)
	}
	h.clock = h.clock.Add(signInWindow)
	if h.signingIn() {
		t.Fatal("un OAuth abandonado caduca")
	}
	h.policy.Live = false
	h.helper.replies[ipc.ServicesCommandAccountEmail] = ipc.ServicesReply{Result: ipc.ServicesReplyEmail, Stage: ipc.EmailStageCode}
	h.handle(ipc.ServicesCommand{Command: ipc.ServicesCommandAccountEmail, Action: ipc.EmailAction{Action: ipc.EmailActionBegin}})
	if !h.signingIn() {
		t.Fatal("código pendiente")
	}
}

func deviceLimit() ipc.ServicesReply {
	return ipc.ServicesReply{Result: ipc.ServicesReplyDeviceLimit, Message: "límite de equipos"}
}

func licenseStatusNotice(h *harness) *ipc.LicenseNotice {
	return h.do(ipc.ServicesCommandLicenseStatus).Notice
}

func TestTheActionableNoticeIsKeptUntilResolved(t *testing.T) {
	transient := ipc.ServicesReply{Result: ipc.ServicesReplyLicenseFailure, Outcome: flaky, Message: "sin conexión"}
	for _, resolve := range []string{"verificada", "reset", "logout", "login"} {
		h := newHarness(t)
		h.helper.replies[ipc.ServicesCommandLicenseRenew] = deviceLimit()
		h.do(ipc.ServicesCommandLicenseRenew)
		h.helper.replies[ipc.ServicesCommandLicenseRenew] = transient
		h.do(ipc.ServicesCommandLicenseRenew)
		n := licenseStatusNotice(h)
		if n == nil || n.Kind != ipc.LicenseNoticeDeviceLimit || licenseStatusNotice(h) == nil {
			t.Fatal("leer no consume y un transitorio no desmiente", n)
		}
		switch resolve {
		case "verificada":
			h.helper.replies[ipc.ServicesCommandLicenseRenew] = ipc.ServicesReply{Result: ipc.ServicesReplyLicense, Policy: activePolicy()}
			h.do(ipc.ServicesCommandLicenseRenew)
		case "reset":
			h.helper.replies[ipc.ServicesCommandDeviceReset] = ipc.ServicesReply{Result: ipc.ServicesReplyLicense, Policy: basePolicy()}
			h.do(ipc.ServicesCommandDeviceReset)
		case "logout":
			h.helper.replies[ipc.ServicesCommandLogout] = accountReply(ipc.AccountSessionSignedOut)
			h.do(ipc.ServicesCommandLogout)
		case "login":
			h.helper.replies[ipc.ServicesCommandAccountPoll] = accountReply(ipc.AccountSessionPending)
			h.do(ipc.ServicesCommandAccountPoll)
			h.helper.replies[ipc.ServicesCommandAccountPoll] = accountReply(ipc.AccountSessionSignedIn)
			h.do(ipc.ServicesCommandAccountPoll)
		}
		if n := licenseStatusNotice(h); n != nil {
			t.Fatal(resolve, n)
		}
	}
}

func TestHubAutomaticRenewalObeysTheLiveWindowAndPurchase(t *testing.T) {
	h := newHarness(t)
	h.session()
	h.policy.Live = true
	h.policy.SignedUntilMs = until(uint64(time.Now().UnixMilli()) + ahead)
	h.helper.sent = nil
	if reply := h.do(ipc.ServicesCommandLicenseRenewAutomatic); reply.Result != ipc.ServicesReplyLicenseStatus || len(h.helper.sent) != 0 && h.helper.sent[0] != "Shutdown" {
		t.Fatal("en carrera con margen no hay red", reply, h.helper.sent)
	}
	h.policy.Live = false
	h.helper.replies[ipc.ServicesCommandPurchase] = ipc.ServicesReply{Result: ipc.ServicesReplyCheckout, URL: "https://example.invalid"}
	h.do(ipc.ServicesCommandPurchase)
	h.policy.Live = true
	h.clock = h.clock.Add(time.Minute)
	h.helper.sent = nil
	h.helper.replies[ipc.ServicesCommandLicenseRenewAutomatic] = ipc.ServicesReply{Result: ipc.ServicesReplyLicense, Policy: activePolicy()}
	h.do(ipc.ServicesCommandLicenseRenewAutomatic)
	if !slices.Contains(h.helper.sent, "LicenseRenewAutomatic") || !slices.Contains(h.helper.sent, "AccountPoll") {
		t.Fatal(h.helper.sent)
	}
	if h.state.client != nil || h.signingIn() {
		t.Fatal("en carrera el auxiliar se cierra al terminar")
	}
}

func TestLiveRenewsOnceOnUrgentWindowEntry(t *testing.T) {
	h := newHarness(t)
	h.session()
	h.state.connected = true
	h.policy.Live = true
	h.policy.SignedUntilMs = until(uint64(time.Now().UnixMilli()) + urgent - 1000)
	h.helper.replies[ipc.ServicesCommandLicenseRenewAutomatic] = ipc.ServicesReply{Result: ipc.ServicesReplyLicenseFailure, Outcome: flaky}
	h.helper.sent = nil
	for range 5 {
		h.tick()
		h.clock = h.clock.Add(250 * time.Millisecond)
	}
	renewals := 0
	for _, sent := range h.helper.sent {
		if sent == "LicenseRenewAutomatic" {
			renewals++
		}
	}
	if renewals != 1 || h.state.client != nil {
		t.Fatal(h.helper.sent)
	}
}

func TestACoreOutageBacksOffThirtySeconds(t *testing.T) {
	h := newHarness(t)
	h.session()
	h.state.connected = true
	h.readErr = errors.New("caído")
	h.tick()
	if h.state.coreRetryAt != h.clock.Add(30*time.Second) {
		t.Fatal(h.state.coreRetryAt)
	}
}

func TestGameExitDoesNotCancelAnAdmittedAccessRequest(t *testing.T) {
	h := newHarness(t)
	h.helper.block = make(chan struct{})
	h.setInflight(h.helper)
	h.mu.Lock()
	h.setSigningIn(true)
	if h.finishForGame() || h.helper.cancelled != 0 {
		t.Fatal("canceló un acceso admitido")
	}
	h.setSigningIn(false)
	// Sin protección: cancela la E/S antes de esperar al supervisor.
	done := make(chan bool)
	go func() { done <- h.finishForGame() }()
	select {
	case <-h.helper.block:
	case <-time.After(10 * time.Second):
		t.Fatal("no canceló")
	}
	h.mu.Unlock()
	if !<-done {
		t.Fatal("no cerró")
	}
}

func TestTruncatedRequestsAreErrorsAndCleanEOFIsNot(t *testing.T) {
	for _, c := range []struct {
		bytes []byte
		clean bool
	}{{nil, true}, {[]byte{1}, false}, {[]byte{8, 0, 0, 0, '{'}, false}, {[]byte{2, 0, 0, 0, '{', '}'}, false}} {
		_, err := readRequest(&sliceReader{c.bytes})
		if (err == io.EOF) != c.clean || err == nil {
			t.Error(c.bytes, err)
		}
	}
}

type sliceReader struct{ b []byte }

func (s *sliceReader) Read(p []byte) (int, error) {
	if len(s.b) == 0 {
		return 0, io.EOF
	}
	n := copy(p, s.b)
	s.b = s.b[n:]
	return n, nil
}

// El Hub de verdad por la tubería: saludo, secuencia estricta y cierre con una
// petición en vuelo.
func TestRealHubPipeSequenceAndShutdownWithARequestInFlight(t *testing.T) {
	photo := fmt.Sprintf("vantare-services-go-%d-%s", os.Getpid(), rand.Text())
	helper := &fakeHelper{replies: map[string]ipc.ServicesReply{}, block: make(chan struct{})}
	host, err := StartServicesHost(photo, ServicesOptions{
		StartHelper: func(string, string, ipc.CoreLink) (Helper, error) { return helper, nil },
		ReadPolicy: func(ipc.CoreLink, *pipe.Event) (ipc.Policy, error) {
			p := activePolicy()
			p.CheckedAtMs = uint64(time.Now().UnixMilli())
			return p, nil
		},
		Accept: func(pipe.Peer, string) bool { return true },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer host.Close()
	stop, _ := pipe.NewEvent()
	defer stop.Close()
	connect := func() (*pipe.Pipe, string) {
		var conn *pipe.Pipe
		for deadline := time.Now().Add(10 * time.Second); ; {
			if conn, err = pipe.Connect(ServicesPipeName(photo), stop, pipe.IOTimeout); err == nil {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal(err)
			}
			time.Sleep(10 * time.Millisecond)
		}
		hello, err := ipc.ServicesRead[ipc.SupervisorHello](conn)
		if err != nil || hello.Version != ipc.ServicesVersion || len(hello.Nonce) != 64 {
			t.Fatal(hello, err)
		}
		return conn, hello.Nonce
	}
	send := func(conn *pipe.Pipe, nonce string, sequence uint64, name string) {
		err := ipc.ServicesWrite(conn, ipc.ServicesRequest{Version: ipc.ServicesVersion, Sequence: sequence, Nonce: nonce, Command: command(name)})
		if err != nil {
			t.Fatal(err)
		}
	}
	conn, nonce := connect()
	send(conn, nonce, 1, ipc.ServicesCommandProbe)
	response, err := ipc.ServicesRead[ipc.ServicesResponse](conn)
	if err != nil || response.Sequence != 1 || response.Reply.Result != ipc.ServicesReplyLicense {
		t.Fatal(response, err)
	}
	send(conn, nonce, 3, ipc.ServicesCommandProbe) // salto de secuencia
	if _, err := ipc.ServicesRead[ipc.ServicesResponse](conn); err == nil {
		t.Fatal("secuencia saltada admitida")
	}
	conn.Close()
	conn, nonce = connect()
	defer conn.Close()
	send(conn, nonce, 1, ipc.ServicesCommandRoadmapRefresh)
	for deadline := time.Now().Add(10 * time.Second); ; {
		helper.mu.Lock()
		inflight := slices.Contains(helper.sent, "RoadmapRefresh")
		helper.mu.Unlock()
		if inflight {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("la orden no llegó al auxiliar")
		}
		time.Sleep(time.Millisecond)
	}
	// Cierre con el candado tomado por la petición: se cancela sin esperar.
	for deadline := time.Now().Add(10 * time.Second); ; {
		done, err := host.PollShutdown()
		if err != nil {
			t.Fatal(err)
		}
		if done {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("el cierre no termina")
		}
		time.Sleep(time.Millisecond)
	}
	if helper.closed == 0 {
		t.Fatal("auxiliar sin recoger")
	}
}

func TestOnlyATransportFailureOfTheRealClientAllowsAReplacement(t *testing.T) {
	for _, c := range []struct {
		err       process.ConnectionError
		reconnect bool
	}{{process.ConnectionError{}, true}, {process.ErrProtocol, false}, {process.ErrVersion, false}, {process.ErrSequence, false}} {
		var got *HelperError
		if !errors.As(helperError(c.err), &got) || got.Reconnect != c.reconnect || got.Message != c.err.Error() {
			t.Error(c.err, got)
		}
	}
}

func TestShutdownBeforeListenStillClosesThePipe(t *testing.T) {
	h := newHarness(t)
	name := fmt.Sprintf("vantare-test-cierre-%d", os.Getpid())
	listener, err := pipe.NewListener(name, h.stop, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	first, err := listener.Instance()
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	h.RequestShutdown()
	h.workers.Add(1)
	h.listen(listener, first)
	if client, err := pipe.Connect(name, h.stop, time.Second); err == nil {
		client.Close()
		t.Fatal("la tubería sigue abierta")
	}
}

// Un auxiliar cerrado no vuelve a recibir Cancel, tampoco si el cierre llega
// mientras arranca su sustituto.
func TestShutdownNeverCancelsAClosedHelper(t *testing.T) {
	cases := []struct {
		name  string
		spoil func(*fakeHelper)
	}{
		{"salió solo", func(f *fakeHelper) { f.dead = true }},
		{"sondeo roto", func(f *fakeHelper) { f.probeErr = &HelperError{Reconnect: true, Message: "caído"} }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			h.handle(command(ipc.ServicesCommandRoadmapRefresh))
			old := h.helper
			tc.spoil(old)
			h.options.StartHelper = func(string, string, ipc.CoreLink) (Helper, error) {
				h.RequestShutdown()
				return &fakeHelper{}, nil
			}
			h.handle(command(ipc.ServicesCommandRoadmapRefresh))
			if old.closed != 1 || old.cancelled != 0 {
				t.Fatalf("closed=%d cancelled=%d", old.closed, old.cancelled)
			}
		})
	}
}
