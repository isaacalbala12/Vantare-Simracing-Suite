package ipc

import (
	"bytes"
	"errors"
	"io"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"vantare/core/internal/ipc/pipe"
)

func active(epoch, revision, checked uint64) Policy {
	return Policy{Version: ControlVersion, Epoch: epoch, Revision: revision, CheckedAtMs: checked,
		State: AccessState{Kind: AccessStateActive}, Catalog: CatalogAccessFree}
}

func stateOf(kind string) AccessState { return AccessState{Kind: kind} }

func TestFeedPublishesFreshDenialsAndRetainsThemOnlyForTheirTTL(t *testing.T) {
	cursor := cursorRights{epoch: 1, revision: 1}
	until := uint64(999)
	for _, state := range []AccessState{stateOf(AccessStateRevoked), stateOf(AccessStateExpired),
		stateOf(AccessStateUnavailable), stateOf(AccessStateUnconfigured), stateOf(AccessStateRecoveryRequired),
		{Kind: AccessStateClockBehind, UntilMs: 9000}} {
		denial := active(1, 2, 1000)
		denial.State, denial.SignedUntilMs = state, &until
		if denial.CurrentAt(1000) {
			t.Fatal(state.Kind)
		}
		observed := observeFeed(denial, nil, nil, &cursor, 1000)
		if observed == nil || observed.State != state || observed.State.PermitsAccess() {
			t.Fatal(state.Kind, observed)
		}
		held := observeFeed(Policy{}, os.ErrDeadlineExceeded, observed, &cursor, 2999)
		if held == nil || held.CheckedAtMs != 1000 {
			t.Fatal(state.Kind, "sin su vigencia original")
		}
		if observeFeed(Policy{}, os.ErrDeadlineExceeded, held, &cursor, 3000) != nil {
			t.Fatal(state.Kind, "renovó la vigencia")
		}
	}
}

func TestFeedKeepsTTLDuringTransientFailuresButDeniesDefinitiveChanges(t *testing.T) {
	fresh := active(1, 2, 10_000)
	var cursor cursorRights
	first := observeFeed(fresh, nil, nil, &cursor, 10_000)
	for _, err := range []error{os.ErrDeadlineExceeded, windows.ERROR_BROKEN_PIPE, windows.ERROR_FILE_NOT_FOUND,
		windows.ERROR_NO_DATA, windows.ERROR_CONNECTION_ABORTED, io.EOF, io.ErrUnexpectedEOF} {
		held := observeFeed(Policy{}, err, first, &cursor, 10_500)
		if held == nil || *held != fresh {
			t.Fatal(err, "cambió revisión o instante")
		}
		if observeFeed(Policy{}, err, held, &cursor, 12_000) != nil {
			t.Fatal(err, "conservó una política vieja")
		}
	}
	expired := fresh
	until := uint64(10_500)
	expired.SignedUntilMs = &until
	if observeFeed(Policy{}, os.ErrDeadlineExceeded, &expired, &cursor, 10_500) != nil {
		t.Fatal("conservó una firma caducada")
	}
	older, stale := fresh, fresh
	older.Revision, stale.CheckedAtMs = 1, 9000
	for _, policy := range []Policy{{}, older, stale} {
		if observeFeed(policy, nil, first, &cursor, 11_000) != nil {
			t.Fatal("aceptó una respuesta inválida", policy)
		}
	}
	for _, err := range []error{os.ErrPermission, windows.ERROR_ACCESS_DENIED, ErrInvalidData,
		RemoteError{Rejected}, windows.ERROR_PIPE_BUSY, windows.ERROR_PIPE_NOT_CONNECTED, errors.New("otro")} {
		if observeFeed(Policy{}, err, first, &cursor, 10_500) != nil {
			t.Fatal(err, "conservó derechos ante un fallo definitivo")
		}
	}
	mismatch := observeFeed(Policy{}, VersionMismatch{}, first, &cursor, 10_500)
	if mismatch == nil || mismatch.State.Kind != AccessStateUpdateRequired || mismatch.CurrentAt(10_500) {
		t.Fatal(mismatch)
	}
	denied := fresh
	denied.Revision, denied.State = 3, stateOf(AccessStateNoCredential)
	if got := observeFeed(denied, nil, first, &cursor, 10_500); got == nil || *got != denied {
		t.Fatal("la denegación no sustituyó a la concesión", got)
	}
	if observeFeed(active(2, 1, 10_000), nil, nil, &cursor, 10_500) == nil {
		t.Fatal("época nueva rechazada")
	}
	if observeFeed(active(1, 9, 10_000), nil, nil, &cursor, 10_500) != nil {
		t.Fatal("época antigua aceptada")
	}
}

func TestOldVersionClockRollbackStaleOrExpiredPolicyDenies(t *testing.T) {
	policy := active(1, 1, 10_000)
	until := uint64(11_500)
	policy.SignedUntilMs = &until
	if !policy.CurrentAt(11_499) || policy.CurrentAt(11_500) || policy.CurrentAt(9_999) {
		t.Fatal("caducidad")
	}
	policy.SignedUntilMs = nil
	if policy.CurrentAt(12_000) {
		t.Fatal("vieja")
	}
	policy.Version++
	if policy.CurrentAt(10_000) {
		t.Fatal("otra versión")
	}
}

func frameOf(t *testing.T, body string) *bytes.Reader {
	t.Helper()
	var out bytes.Buffer
	if err := writeFramed(&out, []byte(body)); err != nil {
		t.Fatal(err)
	}
	return bytes.NewReader(out.Bytes())
}

func TestResponseVersionIsCheckedBeforeTheSchema(t *testing.T) {
	var version VersionMismatch
	for body, mismatch := range map[string]bool{
		`{"version":6,"new_envelope":true}`: true,
		`{"version":8,"new_envelope":true}`: true,
		`{"version":7,"sequence":1,"policy":{"version":8,"field_from_other_generation":true},"error":null}`: true,
		`{"version":7,"sequence":1,"policy":{"version":7,"field_from_other_generation":true},"error":null}`: false,
		`{"sequence":1}`:             false,
		`{"version":7,"sequence":1}`: false,
		`no es JSON`:                 false,
	} {
		_, err := readResponse(frameOf(t, body))
		if got := errors.As(err, &version); got != mismatch || !mismatch && !errors.Is(err, ErrInvalidData) {
			t.Error(body, err)
		}
	}
}

func TestAccountProbeStopsAfterThreeConsecutiveDisconnects(t *testing.T) {
	var probe accountProbe
	now := func() uint64 { return 0 }
	eof := func() (*AccountObservation, error) { return nil, io.EOF }
	if probe.observe(1, true, nil, eof, now) != nil {
		t.Fatal("eof")
	}
	seen := &AccountObservation{Generation: AccountGeneration(strings.Repeat("a", 64)), Policy: Denied(stateOf(AccessStateNoCredential))}
	if probe.observe(1, true, nil, func() (*AccountObservation, error) { return seen, nil }, now) != seen || probe.failures != 0 {
		t.Fatal("no se recuperó")
	}
	calls := 0
	for range 8 {
		probe.observe(1, true, nil, func() (*AccountObservation, error) { calls++; return nil, io.EOF }, now)
	}
	if calls != 3 {
		t.Fatal(calls)
	}
	if probe.observe(2, true, nil, func() (*AccountObservation, error) { return nil, nil }, now) != nil || probe.failures != 0 {
		t.Fatal("una autoridad nueva se puede volver a preguntar")
	}
}

// Una autoridad antigua, que corta sin contestar, deja de oír la pregunta por la
// cuenta hasta que cambia de época.
func TestAnOldAuthorityStopsBeingAskedForTheAccount(t *testing.T) {
	var probe accountProbe
	calls := 0
	hang := func() (*AccountObservation, error) { calls++; return nil, io.EOF }
	now := func() uint64 { return 1000 }
	for range 5 {
		probe.observe(1, true, nil, hang, now)
	}
	if calls != 3 {
		t.Fatal(calls)
	}
	probe.observe(2, true, nil, hang, now)
	if calls != 4 || probe.observe(0, false, nil, hang, now) != nil || calls != 4 {
		t.Fatal("una época nueva vuelve a preguntar; ninguna, no", calls)
	}
	// Un plazo vencido conserva la observación vigente; otro fallo, no.
	kept := &AccountObservation{Policy: active(1, 1, 1000)}
	late := func() (*AccountObservation, error) { return nil, os.ErrDeadlineExceeded }
	if probe.observe(1, true, kept, late, now) != kept {
		t.Fatal("se perdió")
	}
	if probe.observe(1, true, kept, func() (*AccountObservation, error) { return nil, errors.New("denegado") }, now) != nil {
		t.Fatal("se conservó")
	}
}

func observation() *AccountObservation {
	return &AccountObservation{Generation: AccountGeneration(strings.Repeat("a", 64)), Policy: active(1, 1, 10_000)}
}

func TestTransientAccountErrorsKeepOnlyAnObservableSnapshot(t *testing.T) {
	for _, failure := range []error{os.ErrDeadlineExceeded, windows.ERROR_CONNECTION_ABORTED, windows.ERROR_OPERATION_ABORTED} {
		previous := observation()
		probe := accountProbe{epoch: 1, known: true, failures: 2}
		clock := uint64(10_250)
		read := func() (*AccountObservation, error) { clock += 500; return nil, failure }
		if probe.observe(1, true, previous, read, func() uint64 { return clock }) != previous || probe.failures != 0 {
			t.Fatal(failure)
		}
		fail := func() (*AccountObservation, error) { return nil, failure }
		if probe.observe(1, true, observation(), fail, func() uint64 { return 12_000 }) != nil {
			t.Fatal(failure, "caducada")
		}
		if probe.observe(2, true, observation(), fail, func() uint64 { return 10_000 }) != nil {
			t.Fatal(failure, "otra época")
		}
	}
	var probe accountProbe
	now := func() uint64 { return 10_000 }
	if probe.observe(1, true, observation(), func() (*AccountObservation, error) { return nil, nil }, now) != nil {
		t.Fatal("ausencia definitiva")
	}
	for _, failure := range []error{os.ErrPermission, ErrInvalidData} {
		if probe.observe(1, true, observation(), func() (*AccountObservation, error) { return nil, failure }, now) != nil {
			t.Fatal(failure)
		}
	}
}

func TestAccountObservationNeedsCurrentRightsAndNoRevocation(t *testing.T) {
	observed := observation()
	observed.Policy.Revision = 2
	policy := observed.Policy
	f := &Feed{latest: &policy, account: observed}
	const now = 10_750
	if f.accountAt(now) == nil {
		t.Fatal("vigente")
	}
	for name, change := range map[string]func(*Policy){
		"revisión anterior": func(p *Policy) { p.Revision = 1 },
		"revocada":          func(p *Policy) { p.Revision, p.State = 3, stateOf(AccessStateRevoked) },
		"otra época":        func(p *Policy) { p.Epoch = 2 },
		"derechos viejos":   func(p *Policy) { p.CheckedAtMs = 1 },
	} {
		changed := observed.Policy
		change(&changed)
		f.latest = &changed
		if f.accountAt(now) != nil {
			t.Error(name)
		}
	}
	// Una lectura de derechos más reciente no renueva la cuenta.
	refreshed := observed.Policy
	refreshed.CheckedAtMs = 12_000
	f.latest = &refreshed
	if f.accountAt(12_250) != nil {
		t.Error("renovó la vigencia de la cuenta")
	}
}

func TestStalledAccountReadDoesNotBlockRightsAndCloseCancelsIt(t *testing.T) {
	reads := make(chan uint64, 64)
	cancelled := make(chan struct{})
	entered := make(chan struct{})
	var revision uint64
	f, err := startFeed(func(*pipe.Event) (Policy, error) {
		revision++
		policy := Denied(stateOf(AccessStateNoCredential))
		policy.Epoch, policy.Revision, policy.CheckedAtMs = 1, revision, wallOrNever()
		select {
		case reads <- revision:
		default:
		}
		return policy, nil
	}, func(stop *pipe.Event) (*AccountObservation, error) {
		close(entered)
		stop.Wait(time.Minute)
		close(cancelled)
		return nil, windows.ERROR_CONNECTION_ABORTED
	})
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	select {
	case <-entered:
	case <-time.After(testWait):
		t.Fatal("la lectura de cuenta no empezó")
	}
	for want := uint64(1); want <= 3; want++ {
		if got := <-reads; got != want {
			t.Fatal(got, want)
		}
	}
	if !f.WaitInitial(0) || f.Policy().Revision < 2 {
		t.Fatal("la cuenta frenó a los derechos")
	}
	f.Close()
	select {
	case <-cancelled:
	default:
		t.Fatal("Close no canceló la lectura de cuenta")
	}
}

// authority es un host de derechos de prueba: answer recibe cada orden y
// devuelve el cuerpo de la respuesta, o "" para cortar.
func authority(t testing.TB, photo string, answer func(ControlRequest) string) {
	t.Helper()
	stop, err := pipe.NewEvent()
	if err != nil {
		t.Fatal(err)
	}
	listener, err := pipe.NewListener(PipeName(photo), stop, testWait)
	if err != nil {
		t.Fatal(err)
	}
	server, err := listener.Instance()
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			// Falla si el cliente se fue antes de aceptarlo: se sigue sirviendo.
			accepted := server.Accept()
			if stop.IsSet() {
				server.Close()
				return
			}
			next, err := listener.Instance()
			if err != nil {
				t.Error(err)
				server.Close()
				return
			}
			if request, err := ReadRequest(server); accepted == nil && err == nil {
				if body := answer(request); body != "" {
					if writeFramed(server, []byte(body)) == nil {
						_, _ = io.Copy(io.Discard, server) // el cliente cierra primero
					}
				}
			}
			server.Close()
			server = next
		}
	}()
	t.Cleanup(func() { stop.Set(); <-done; stop.Close() })
}

func ownImage(t testing.TB) string {
	t.Helper()
	image, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return image
}

func responseBody(t testing.TB, policy Policy, failure *string) string {
	t.Helper()
	var out bytes.Buffer
	if err := ControlWrite(&out, ControlResponse{Version: ControlVersion, Sequence: 1, Policy: policy, Error: failure}); err != nil {
		t.Fatal(err)
	}
	return out.String()[4:]
}

func TestFeedFollowsAnAuthenticatedAuthorityAndDeniesWhenItGoes(t *testing.T) {
	name := pipeName("rights")
	granted := make(chan bool, 1)
	granted <- true
	authority(t, name, func(request ControlRequest) string {
		if request.Command.Command != ControlCommandRead || request.Nonce != "" || request.Sequence != 1 {
			return ""
		}
		grant := <-granted
		granted <- grant
		policy := active(5, 1, wallOrNever())
		policy.Engineer = grant
		return responseBody(t, policy, nil)
	})
	impostor, err := ConnectFeed(name, ownImage(t)+".otro")
	if err != nil {
		t.Fatal(err)
	}
	defer impostor.Close()
	f, err := ConnectFeed(name, ownImage(t))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if !f.WaitInitial(testWait) || !f.Policy().Engineer {
		t.Fatal("sin concesión", f.Policy())
	}
	if !impostor.WaitInitial(testWait) || impostor.Policy().Engineer {
		t.Fatal("concedió desde un núcleo que no es el esperado")
	}
	<-granted
	granted <- false
	eventually(t, "no cortó la concesión", func() bool { return !f.Policy().Engineer })
}

func TestCoreRejectionsAreClosedLabels(t *testing.T) {
	name := pipeName("rejections")
	failures := []string{Rejected, InvalidCredential, Unavailable, "texto del otro extremo"}
	next := 0
	authority(t, name, func(ControlRequest) string {
		failure := failures[next]
		next++
		return responseBody(t, active(1, 1, wallOrNever()), &failure)
	})
	stop, err := pipe.NewEvent()
	if err != nil {
		t.Fatal(err)
	}
	defer stop.Close()
	link := CoreLink{Pipe: PipeName(name), Image: ownImage(t)}
	for _, want := range []string{Rejected, InvalidCredential, Unavailable, ""} {
		_, err := RequestCore(link, ControlCommand{Command: ControlCommandInvalidate}, stop)
		var remote RemoteError
		if !errors.As(err, &remote) || remote.Code != want || strings.Contains(err.Error(), "texto") {
			t.Fatal(want, err)
		}
	}
}

func TestAccountReadHasATotalDeadlineAndChecksThePeer(t *testing.T) {
	name := pipeName("account")
	release := make(chan struct{})
	authority(t, name, func(ControlRequest) string { <-release; return "" })
	t.Cleanup(func() { close(release) })
	stop, err := pipe.NewEvent()
	if err != nil {
		t.Fatal(err)
	}
	defer stop.Close()
	link := AuthorityLink{Pipe: PipeName(name), Image: ownImage(t) + ".otro"}
	if _, err := ReadAccountSession(link, stop, time.Second); !errors.Is(err, os.ErrPermission) {
		t.Fatal(err)
	}
	link.Image = ownImage(t)
	// Una sola lectura no reintenta: se espera a que el host abra otra instancia.
	var began time.Time
	eventually(t, "la tubería siguió ocupada", func() bool {
		began = time.Now()
		_, err = ReadAccountSession(link, stop, 200*time.Millisecond)
		return !errors.Is(err, windows.ERROR_PIPE_BUSY)
	})
	if !errors.Is(err, os.ErrDeadlineExceeded) || time.Since(began) > time.Second {
		t.Fatal(err, time.Since(began))
	}
}

// Que otro lector ocupe la tubería un instante no puede hacer olvidar la cuenta.
func TestAccountReadWaitsWhileThePipeIsBusy(t *testing.T) {
	name := pipeName("account-busy")
	stop, err := pipe.NewEvent()
	if err != nil {
		t.Fatal(err)
	}
	defer stop.Close()
	listener, err := pipe.NewListener(PipeName(name), stop, testWait)
	if err != nil {
		t.Fatal(err)
	}
	server, err := listener.Instance()
	if err != nil {
		t.Fatal(err)
	}
	other, err := pipe.Connect(PipeName(name), stop, testWait)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	defer server.Close()
	served := make(chan struct{})
	defer func() { <-served }()
	time.AfterFunc(150*time.Millisecond, func() {
		defer close(served)
		next, err := listener.Instance()
		if err != nil {
			t.Error(err)
			return
		}
		defer next.Close()
		_ = next.Accept() // el cliente puede haber entrado ya
		if _, err := ReadRequest(next); err != nil {
			t.Error(err)
		} else if err := writeFramed(next, []byte("{}")); err == nil {
			_, _ = io.Copy(io.Discard, next)
		}
	})
	_, err = ReadAccountSession(AuthorityLink{Pipe: PipeName(name), Image: ownImage(t)}, stop, 5*time.Second)
	if !errors.Is(err, ErrInvalidData) {
		t.Fatal("no llegó a la autoridad:", err)
	}
}

func TestFeedLeavesNothingBehind(t *testing.T) {
	name := pipeName("feed-leak")
	authority(t, name, func(ControlRequest) string { return responseBody(t, active(1, 1, wallOrNever()), nil) })
	image := ownImage(t)
	cycle := func(i int) {
		photo := name
		if i%3 == 0 {
			photo += "-nadie" // se cierra mientras espera a la autoridad
		}
		f, err := ConnectAccountFeed(photo, image)
		if err != nil {
			t.Fatal(err)
		}
		if i%3 == 1 {
			f.WaitInitial(testWait)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 20 {
		cycle(i)
	}
	runtime.GC()
	time.Sleep(200 * time.Millisecond)
	goroutines, handles := runtime.NumGoroutine(), handleCount(t)
	for i := range 300 {
		cycle(i)
	}
	runtime.GC()
	eventually(t, "quedan goroutines", func() bool { return runtime.NumGoroutine() <= goroutines })
	if after := handleCount(t); after > handles+40 {
		t.Fatalf("handles: %d → %d", handles, after)
	}
}
