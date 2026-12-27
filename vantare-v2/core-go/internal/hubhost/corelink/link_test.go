package corelink

import (
	"encoding/json"
	"errors"
	"io"
	"net"
	"testing"
	"time"

	"vantare/core/internal/domain"
	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/ipc"
)

func command(name string) ipc.ServicesCommand { return ipc.ServicesCommand{Command: name} }

var (
	pilot  = command(ipc.ServicesCommandPilotLoad)
	mail   = command(ipc.ServicesCommandMailConsentGet)
	logout = command(ipc.ServicesCommandLogout)
	cancel = command(ipc.ServicesCommandAccountCancel)
	probe  = command(ipc.ServicesCommandProbe)
)

type q struct {
	t *testing.T
	queue
	now time.Time
}

func newQueue(t *testing.T) *q { return &q{t: t, now: time.Now()} }

func (q *q) add(id uint32, c ipc.ServicesCommand, from origin) error {
	return q.submit(id, c, from, q.now)
}

func (q *q) start(want uint32) {
	q.t.Helper()
	w := q.next(q.now)
	if got := uint32(0); w != nil && w.id != want || w == nil && want != got {
		q.t.Fatalf("next %+v, want %d", w, want)
	}
}

func (q *q) fails(id uint32, err *module.Error) {
	q.t.Helper()
	f, ok := q.failure()
	if !ok || f.id != id || f.err != err {
		q.t.Fatalf("failure %+v %v, want %d %v", f, ok, id, err)
	}
}

func TestAccountBarriersRejectOldIntentsAndKeepLogout(t *testing.T) {
	q := newQueue(t)
	q.add(1, command(ipc.ServicesCommandAccountPoll), fromUser)
	q.start(1)
	q.add(2, command(ipc.ServicesCommandStatus), fromBackground)
	q.add(3, pilot, fromUser)
	q.add(4, cancel, fromUser)
	q.fails(3, module.ErrDenied)
	q.fails(2, module.ErrDenied)
	q.add(5, logout, fromUser)
	q.fails(4, module.ErrDenied)
	q.start(0)
	if !q.finish(1) {
		t.Fatal("finish")
	}
	q.start(5)
	q.add(6, pilot, fromUser)
	q.finish(5)
	q.fails(6, module.ErrDenied)
	q.start(0)
}

func TestOneWaiterPerPriorityAndNoForeignCompletion(t *testing.T) {
	q := newQueue(t)
	q.add(1, pilot, fromUser)
	q.start(1)
	if q.add(1, logout, fromUser) != module.ErrBusy || q.finish(2) {
		t.Fatal("duplicate id or foreign completion")
	}
	q.add(2, mail, fromUser)
	if q.add(3, mail, fromUser) != module.ErrBusy || q.add(2, cancel, fromUser) != module.ErrBusy {
		t.Fatal("one user intent waits")
	}
	q.failAll()
	q.fails(1, module.ErrCoreUnavailable)
	q.fails(2, module.ErrCoreUnavailable)
}

func TestCancelAndExpiry(t *testing.T) {
	q := newQueue(t)
	q.add(1, pilot, fromUser)
	q.start(1)
	q.add(2, mail, fromUser)
	q.cancel(1)
	q.cancel(2)
	if q.add(2, logout, fromUser) != module.ErrBusy {
		t.Fatal("id not yet reported")
	}
	q.fails(2, module.ErrCoreUnavailable)
	q.add(2, logout, fromUser)
	q.add(3, pilot, fromContinuation)
	q.finish(1)
	q.now = q.now.Add(waitBudget)
	q.start(0)
	// Un Logout caducado también descarta lo aceptado mientras esperaba.
	q.fails(2, module.ErrBusy)
	q.fails(3, module.ErrDenied)
	if waitBudget+responseTimeout+3*time.Second > module.RequestTimeoutMs*time.Millisecond {
		t.Fatal("budget")
	}
}

// server contesta por el otro extremo de una tubería en memoria.
func server(t *testing.T, replies ...func(ipc.ServicesRequest) any) (*client, chan []string) {
	local, remote := net.Pipe()
	seen := make(chan []string, 1)
	go func() {
		var commands []string
		defer func() { seen <- commands }()
		for _, reply := range replies {
			request, err := ipc.ServicesRead[ipc.ServicesRequest](remote)
			if err != nil {
				return
			}
			commands = append(commands, request.Command.Command)
			if ipc.ServicesWrite(remote, reply(request)) != nil {
				return
			}
		}
		if request, err := ipc.ServicesRead[ipc.ServicesRequest](remote); err == nil {
			commands = append(commands, request.Command.Command)
		}
	}()
	t.Cleanup(func() { local.Close(); remote.Close() })
	return &client{conn: local, nonce: ""}, seen
}

func closed(r ipc.ServicesRequest) any {
	return ipc.ServicesResponse{Version: ipc.ServicesVersion, Sequence: r.Sequence, Reply: ipc.ServicesReply{Result: ipc.ServicesReplyClosed}}
}

func TestAnExpiredRequestNeverSendsTheEffect(t *testing.T) {
	c, _ := server(t)
	accepted := time.Now()
	if _, err := c.request(mail, accepted, func() time.Time { return accepted.Add(15 * time.Second) }); err != module.ErrBusy || c.sequence != 0 {
		t.Fatal(err, c.sequence)
	}
	// Un Probe que gasta el plazo tampoco deja pasar el efecto.
	c, seen := server(t, closed)
	calls := 0
	_, err := c.request(mail, accepted, func() time.Time {
		calls++
		if calls == 1 {
			return accepted
		}
		return accepted.Add(15 * time.Second)
	})
	if err != module.ErrBusy || c.sequence != 1 {
		t.Fatal(err, c.sequence)
	}
	c.conn.Close()
	if got := <-seen; len(got) != 1 || got[0] != probe.Command {
		t.Fatal(got)
	}
}

func TestProtocolFailuresStayDistinct(t *testing.T) {
	for name, reply := range map[string]func(ipc.ServicesRequest) any{
		"version": func(r ipc.ServicesRequest) any { return map[string]any{"version": ipc.ServicesVersion - 1} },
		"sequence": func(r ipc.ServicesRequest) any {
			return ipc.ServicesResponse{Version: ipc.ServicesVersion, Sequence: r.Sequence + 1, Reply: ipc.ServicesReply{Result: ipc.ServicesReplyClosed}}
		},
		"shape": func(ipc.ServicesRequest) any { return map[string]any{"version": ipc.ServicesVersion, "extra": 1} },
	} {
		c, _ := server(t, reply)
		_, err := c.request(probe, time.Now(), time.Now)
		var failure *module.Error
		if !errors.As(err, &failure) || (name == "version") != (failure.Kind == "incompatible") || name != "version" && failure != module.ErrRejected {
			t.Error(name, err)
		}
		if name == "version" {
			if data, _ := json.Marshal(failure); string(data) != `{"kind":"incompatible","expected":21,"found":20}` {
				t.Error(string(data))
			}
		}
	}
	if transportError(io.ErrUnexpectedEOF) != module.ErrCoreUnavailable {
		t.Error("eof")
	}
}

func TestALiveSourceStaysConnectedWhilePausedOrStalled(t *testing.T) {
	for state, want := range map[domain.SourceState]bool{
		domain.SourceStateWaiting: false, domain.SourceStateLive: true, domain.SourceStatePaused: true,
		domain.SourceStateStale: true, domain.SourceStateLost: false,
	} {
		var s domain.Snapshot
		s.Origin.Source.Kind, s.State.SourceState = domain.SourceKindLive, state
		if connected(&s) != want {
			t.Error(state)
		}
		s.Origin.Source.Kind = domain.SourceKindReplay
		if connected(&s) {
			t.Error("a replay owns no session", state)
		}
	}
}

func TestWatchedSilenceLosesTheSource(t *testing.T) {
	var h heard
	now := time.Now()
	quiet := func(activity uint64, seconds int) (answer bool) {
		for range seconds {
			now = now.Add(time.Second)
			answer = h.observe(activity, false, false, now)
		}
		return answer
	}
	if h.observe(0, false, false, now) || !h.observe(2, true, true, now) {
		t.Fatal("first photo")
	}
	for activity := uint64(3); activity < 6; activity++ {
		if !quiet(activity-1, 4) || !h.observe(activity, false, false, now) {
			t.Fatal("a heartbeat renews it")
		}
	}
	if !quiet(5, 4) || !h.observe(5, false, false, now.Add(999*time.Millisecond)) {
		t.Fatal("inside the limit")
	}
	now = now.Add(time.Second)
	if h.observe(5, false, false, now) || h.observe(6, false, false, now) || !h.observe(7, true, true, now) {
		t.Fatal("timeout and recovery")
	}
	// El tiempo sin mirar no es silencio.
	quiet(7, 3)
	now = now.Add(time.Hour)
	if !h.observe(7, false, false, now) || !quiet(7, 1) || quiet(7, 1) {
		t.Fatal("suspension")
	}
}

func TestOnlyACurrentPermittedPolicyExposesCapabilities(t *testing.T) {
	policy := func(kind string) ipc.Policy {
		return ipc.Policy{Version: ipc.ControlVersion, Epoch: 1, Revision: 1, CheckedAtMs: 1000, State: ipc.AccessState{Kind: kind},
			Tester: true, Calendar: true, Engineer: true, Strategy: true, Analysis: true}
	}
	if accessView(policy(ipc.AccessStateNoCredential), 1000) != (module.AccessView{}) {
		t.Error("no credential")
	}
	for _, kind := range []string{ipc.AccessStateRevoked, ipc.AccessStateExpired, ipc.AccessStateUnconfigured, ipc.AccessStateUnavailable} {
		if accessView(policy(kind), 1000) != (module.AccessView{Blocked: true}) {
			t.Error(kind)
		}
	}
	active := policy(ipc.AccessStateActive)
	if v := accessView(active, 1000); !v.Verified || !v.Tester || !v.Analysis {
		t.Error("active", v)
	}
	if accessView(active, 3000) != (module.AccessView{}) {
		t.Error("stale")
	}
}

// Lo que esperaba era de la cuenta y los permisos de antes.
func TestAnAccountOrRightsChangeDropsWaitingOrders(t *testing.T) {
	for name, change := range map[string]func(*Link){
		"cuenta":  func(l *Link) { l.observeAccount("b") },
		"permiso": func(l *Link) { l.observeAuthority(module.AccessView{Blocked: true}) },
	} {
		l := &Link{}
		l.observeAccount("a")
		l.observeAuthority(module.AccessView{Verified: true})
		if err := l.queue.submit(1, pilot, fromUser, time.Now()); err != nil {
			t.Fatal(err)
		}
		l.observeAccount("a")
		l.observeAuthority(module.AccessView{Verified: true})
		if _, dropped := l.queue.failure(); dropped {
			t.Fatal(name, "sin cambio")
		}
		change(l)
		if f, ok := l.queue.failure(); !ok || f.id != 1 || f.err != module.ErrDenied {
			t.Error(name, f, ok)
		}
	}
}

// Si la goroutine de servicios cae, lo que estaba en vuelo se contesta.
func TestADeadServiceLoopAnswersWhatWaits(t *testing.T) {
	l := &Link{replies: make(chan response)}
	now := time.Now()
	if err := l.queue.submit(1, pilot, fromUser, now); err != nil || l.queue.next(now) == nil {
		t.Fatal(err)
	}
	if _, _, _, ok := l.Reply(now); ok {
		t.Fatal("aún está en vuelo")
	}
	l.dead.Store(true)
	if id, _, err, ok := l.Reply(now); !ok || id != 1 || err != module.ErrCoreUnavailable {
		t.Fatal(id, err, ok)
	}
}
