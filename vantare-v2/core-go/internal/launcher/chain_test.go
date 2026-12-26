package launcher

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"syscall"
	"testing"
	"time"

	"vantare/core/internal/ipc"
)

const waitLimit = 10 * time.Second

type rig struct {
	root      string
	document  Document
	profile   Profile
	found     Discovery
	processes *Processes
}

func (r *rig) settings() string { return filepath.Join(r.root, "launcher.json") }
func (r *rig) exe() string      { return *r.document.Apps[len(r.document.Apps)-1].Executable }
func (r *rig) args(args ...string) {
	r.document.Apps[len(r.document.Apps)-1].Args = args
}
func (r *rig) step(args ...string) Step {
	list := List[string](args)
	return Step{AppID: r.profile.Steps[0].AppID, ArgsOverride: &list}
}
func (r *rig) start(t *testing.T, selected []int) *Chain {
	t.Helper()
	found := r.found
	chain, err := Start(r.document, r.profile, func([]App) Discovery { return found }, r.processes, selected, r.settings())
	check(t, err)
	t.Cleanup(func() { _ = chain.Shutdown() })
	return chain
}

// newRig prepara una app propia; al final solo cierra lo registrado.
func newRig(t *testing.T, exit string) *rig {
	t.Helper()
	root := t.TempDir()
	document := DefaultDocument()
	id, err := document.AddApp("Proceso de prueba", helperCopy(t, root))
	check(t, err)
	profile := NewProfile("test", "Prueba")
	profile.ReuseRunning = false
	profile.Steps = []Step{{AppID: id}}
	r := &rig{root: root, document: document, profile: profile, processes: &Processes{}}
	r.args("helper-exit", exit)
	r.found = Scan(document.Apps, Sources{})
	t.Cleanup(func() {
		check(t, r.processes.CloseProfile("test"))
	})
	return r
}

func next(t *testing.T, chain *Chain) Progress {
	t.Helper()
	select {
	case p := <-chain.Progress:
		return p
	case <-time.After(waitLimit):
		t.Fatal("sin progreso")
		return Progress{}
	}
}

func until(t *testing.T, chain *Chain, match func(Progress) bool) Progress {
	t.Helper()
	for {
		if p := next(t, chain); match(p) {
			return p
		}
	}
}

func asked(p Progress) bool { return p.Decision != nil }

func collect(t *testing.T, chain *Chain) []Progress {
	t.Helper()
	var all []Progress
	for {
		p := next(t, chain)
		all = append(all, p)
		if p.Step == NoStep && (p.Status == StatusDone || p.Status == StatusCancelled) {
			return all
		}
	}
}

func count(events []Progress, step int, status Status) int {
	n := 0
	for _, p := range events {
		if p.Step == step && p.Status == status {
			n++
		}
	}
	return n
}

func end(events []Progress) Progress { return events[len(events)-1] }

func TestChainRunsProcessesAndReportsFailures(t *testing.T) {
	t.Parallel()
	for _, exit := range []string{"0", "7"} {
		r := newRig(t, exit)
		events := collect(t, r.start(t, nil))
		if count(events, 0, StatusLaunching) != 1 || end(events).Success != (exit == "0") {
			t.Fatal(exit, events)
		}
		if exit == "7" && !slices.ContainsFunc(events, func(p Progress) bool {
			return p.Status == StatusFailed && p.Message == r.exe()+" terminó con exit code: 7"
		}) {
			t.Fatal(events)
		}
	}
	r := newRig(t, "0")
	check(t, os.WriteFile(r.exe(), []byte("not a PE"), 0o600))
	events := collect(t, r.start(t, nil))
	if count(events, 0, StatusFailed) != 1 || end(events).Success {
		t.Fatal(events)
	}
}

func TestRetryPolicies(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		retry         Retry
		first, second int
	}{{RetryFailed, 1, 3}, {RetryAll, 3, 3}, {RetryAsk, 1, 1}} {
		r := newRig(t, "0")
		r.profile.Steps = append(r.profile.Steps, r.step("helper-exit", "5"))
		policy := DefaultPolicy()
		policy.Retry, policy.MaxRetries, policy.Failure, policy.AlreadyRunning = c.retry, 2, FailureContinue, RunningReuse
		r.profile.Policy = &policy
		events := collect(t, r.start(t, nil))
		if count(events, 0, StatusLaunching) != c.first || count(events, 1, StatusLaunching) != c.second {
			t.Error(c.retry, events)
		}
	}
}

func TestContinueStopAndSelectedRetry(t *testing.T) {
	t.Parallel()
	r := newRig(t, "5")
	r.profile.Steps = append(r.profile.Steps, r.step("helper-exit", "0"))
	events := collect(t, r.start(t, nil))
	if count(events, 1, StatusPending) != 0 || end(events).Success {
		t.Fatal("Stop no ejecuta lo siguiente", events)
	}
	r = newRig(t, "5")
	r.profile.ContinueOnError, r.profile.MaxRetries = true, 2
	r.profile.Steps = append(r.profile.Steps, r.step("helper-exit", "0"))
	chain := r.start(t, nil)
	events = collect(t, chain)
	if count(events, 0, StatusLaunching) != 3 || count(events, 1, StatusReady) != 1 || end(events).Success {
		t.Fatal(events)
	}
	if results := chain.StepResults(); !slices.Equal(results.FailedIndices(), []int{0}) {
		t.Fatal("selección de reintento", results)
	}
	check(t, chain.Shutdown())
	events = collect(t, r.start(t, []int{1}))
	if count(events, 0, StatusPending) != 0 || count(events, 1, StatusReady) != 1 || !end(events).Success {
		t.Fatal(events)
	}
}

func TestContinueWhenDiscoveryLacksFirstApp(t *testing.T) {
	t.Parallel()
	r := newRig(t, "0")
	r.profile.ContinueOnError = true
	r.profile.Steps = append(List[Step]{{AppID: "obs"}}, r.profile.Steps...)
	events := collect(t, r.start(t, nil))
	if count(events, 0, StatusFailed) != 1 || count(events, 1, StatusReady) != 1 || end(events).Success {
		t.Fatal(events)
	}
}

func TestExternalProcessIsNeverClosed(t *testing.T) {
	t.Parallel()
	r := newRig(t, "7")
	existing := external(t, r.exe())
	// Reutiliza sin lanzar.
	r.profile.ReuseRunning = true
	chain := r.start(t, nil)
	events := collect(t, chain)
	if count(events, 0, StatusLaunching) != 0 || !end(events).Success || events[len(events)-2].PID != uint32(existing.Process.Pid) {
		t.Fatal(events)
	}
	check(t, chain.Shutdown())
	// Al preguntar, un proceso ajeno no ofrece Reiniciar y las respuestas viejas no valen.
	policy := DefaultPolicy()
	r.profile.Policy = &policy
	chain = r.start(t, nil)
	decision := until(t, chain, asked).Decision
	if !slices.Equal(decision.Actions, []ipc.LauncherAction{ipc.LauncherActionReuse, ipc.LauncherActionCancel}) {
		t.Fatal(decision.Actions)
	}
	chain.Answer(decision.ID+1, ipc.LauncherActionReuse)
	chain.Answer(decision.ID, ipc.LauncherActionRestart)
	select {
	case p := <-chain.Progress:
		t.Fatal(p)
	case <-time.After(100 * time.Millisecond):
	}
	chain.Answer(decision.ID, ipc.LauncherActionReuse)
	if !end(collect(t, chain)).Success {
		t.Fatal("reutilizar")
	}
	check(t, chain.Shutdown())
	if r.processes.Restart(r.exe(), []uint32{uint32(existing.Process.Pid)}) == nil {
		t.Fatal("reinició un proceso ajeno")
	}
	has, err := r.processes.HasProfile("test")
	check(t, err)
	running, err := RunningAll(r.exe())
	check(t, err)
	if has || !slices.Contains(running, uint32(existing.Process.Pid)) {
		t.Fatal("se adueñó o cerró un proceso ajeno", running)
	}
}

func TestRestartNeedsOriginalHandle(t *testing.T) {
	t.Parallel()
	r := newRig(t, "0")
	r.args("helper-wait")
	chain := r.start(t, nil)
	events := collect(t, chain)
	check(t, chain.Shutdown())
	old := events[len(events)-2].PID
	other := &Processes{}
	if other.Restart(r.exe(), []uint32{old}) == nil {
		t.Fatal("otro registro reinició la app")
	}
	if code, err := r.processes.Status(old); err != nil || code != nil {
		t.Fatal("debería seguir viva", code, err)
	}
	// El propio registro reinicia y la propiedad pasa al hijo nuevo.
	policy := DefaultPolicy()
	policy.AlreadyRunning, policy.Cancel = RunningRestart, CloseStarted
	r.profile.Policy = &policy
	chain = r.start(t, nil)
	launched := until(t, chain, func(p Progress) bool { return p.Status == StatusLaunching }).PID
	chain.Cancel()
	collect(t, chain)
	has, err := r.processes.HasProfile("test")
	check(t, err)
	running, err := RunningAll(r.exe())
	check(t, err)
	if launched == old || has || len(running) != 0 {
		t.Fatal(old, launched, has, running)
	}
}

func TestClosePoliciesOnCancel(t *testing.T) {
	t.Parallel()
	for _, closing := range []Close{CloseLeave, CloseStarted, CloseAsk} {
		r := newRig(t, "0")
		r.args("helper-wait")
		policy := DefaultPolicy()
		policy.Cancel = closing
		r.profile.Policy = &policy
		// Un segundo paso lejano: la cadena no puede terminar antes de cancelarla,
		// por lento que vaya el equipo.
		r.profile.Steps = append(r.profile.Steps, Step{AppID: r.profile.Steps[0].AppID, DelaySeconds: 3600})
		r.profile.Advanced = true
		bystander := external(t, helperCopy(t, t.TempDir()))
		chain := r.start(t, nil)
		until(t, chain, func(p Progress) bool { return p.Status == StatusLaunching })
		check(t, chain.CancelChecked())
		if closing == CloseAsk {
			decision := until(t, chain, asked).Decision
			check(t, chain.AnswerChecked(decision.ID, ipc.LauncherActionCloseStarted))
		}
		if end(collect(t, chain)).Status != StatusCancelled {
			t.Fatal("cancelada")
		}
		outcome := func() ipc.ChainOutcome { check(t, chain.Shutdown()); o, _ := chain.Outcome(); return o }()
		if outcome.Kind != ipc.ChainOutcomeCancelled || outcome.CancelledReason != ipc.CancelReasonUser {
			t.Fatal(outcome)
		}
		owns, err := r.processes.HasProfile("test")
		check(t, err)
		if owns != (closing == CloseLeave) {
			t.Error(closing, owns)
		}
		running, err := RunningAll(bystander.Path)
		check(t, err)
		if len(running) != 1 {
			t.Error("se cerró un proceso ajeno")
		}
	}
}

func TestCancelInterruptsDelayAndProbe(t *testing.T) {
	for _, probing := range []bool{false, true} {
		r := newRig(t, "0")
		if probing {
			r.args("helper-wait")
		} else {
			r.profile.FirstStepDelay = 3600
		}
		r.profile.Steps = append(r.profile.Steps, r.profile.Steps[0])
		chain := r.start(t, nil)
		next(t, chain)
		if probing {
			until(t, chain, func(p Progress) bool { return p.Status == StatusLaunching })
		}
		start := time.Now()
		chain.Cancel()
		events := collect(t, chain)
		check(t, chain.Shutdown())
		if time.Since(start) > time.Second || count(events, 1, StatusPending) != 0 || end(events).Status != StatusCancelled || end(events).Success {
			t.Fatal(events)
		}
	}
}

// held arranca una cadena cuyo discovery espera a release.
func held(t *testing.T, r *rig, imported bool) (*Chain, chan struct{}) {
	t.Helper()
	entered, release := make(chan struct{}), make(chan struct{})
	r.profile.Imported = imported
	chain, err := Start(r.document, r.profile, func([]App) Discovery {
		close(entered)
		<-release
		return Discovery{}
	}, r.processes, nil, r.settings())
	check(t, err)
	<-entered
	return chain, release
}

func TestShutdownBeforeFirstStep(t *testing.T) {
	for _, imported := range []bool{false, true} {
		t.Setenv("VANTARE_NATIVE_DATA_ROOT", t.TempDir())
		r := newRig(t, "0")
		chain, release := held(t, r, imported)
		chain.PrepareShutdown()
		close(release)
		events := collect(t, chain)
		check(t, chain.Shutdown())
		want := "Cadena cancelada"
		if imported {
			want = "Ruta de aplicación no encontrada"
		}
		if end(events).Message != want || end(events).Status != StatusCancelled || count(events, 0, StatusLaunching) != 0 {
			t.Fatal(events)
		}
		if o, ok := chain.Outcome(); !ok || o.CancelledReason != ipc.CancelReasonShutdown {
			t.Fatal(o)
		}
	}
}

func startKind(err error) StartKind {
	var start *StartError
	if errors.As(err, &start) {
		return start.Kind
	}
	return 0
}

func TestStartClassifiesAndLeaseExcludes(t *testing.T) {
	r := newRig(t, "0")
	found := func([]App) Discovery { return r.found }
	for _, selected := range [][]int{{}, {1}, {0, 0}} {
		if _, err := Start(r.document, r.profile, found, r.processes, selected, r.settings()); startKind(err) != StartInvalid {
			t.Error(selected, err)
		}
	}
	if _, err := Start(r.document, r.profile, found, r.processes, nil, filepath.Join(r.root, "missing", "launcher.json")); startKind(err) != StartIO {
		t.Fatal(err)
	}
	chain, release := held(t, r, false)
	if _, ok := chain.Outcome(); ok {
		t.Fatal("observar no termina")
	}
	if _, err := Start(r.document, r.profile, found, r.processes, nil, r.settings()); startKind(err) != StartBusy {
		t.Fatal(err)
	}
	// Otra raíz no queda bloqueada.
	lease, err := AcquireLease(filepath.Join(t.TempDir(), "launcher.json"))
	check(t, err)
	check(t, lease.Close())
	chain.Cancel()
	close(release)
	check(t, chain.Shutdown())
	for range 2 {
		if o, ok := chain.Outcome(); !ok || o.Kind != ipc.ChainOutcomeCancelled {
			t.Fatal(o)
		}
	}
	if chain.CancelChecked() != ErrFinished {
		t.Fatal("cancelación tardía aceptada")
	}
	if _, err := os.Stat(filepath.Join(r.root, "launcher.chain-lock")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("queda el lock", err)
	}
}

func TestWorkerPanic(t *testing.T) {
	reports := crashReports(t)
	r := newRig(t, "0")
	chain, err := Start(r.document, r.profile, func([]App) Discovery { panic("scanner") }, r.processes, nil, r.settings())
	check(t, err)
	if chain.Shutdown() == nil || chain.Shutdown() != nil {
		t.Fatal("el panic se informa una vez")
	}
	if o, _ := chain.Outcome(); o != failed(ipc.ChainFailureWorkerPanicked) || reports() != 1 {
		t.Fatal(o, reports())
	}
	lease, err := AcquireLease(r.settings())
	check(t, err)
	check(t, lease.Close())
}

func TestLeaseIsCrossProcessAndSurvivesCrash(t *testing.T) {
	root := t.TempDir()
	cmd := exec.Command(must2(os.Executable()))
	cmd.Env = append(os.Environ(), "VANTARE_LOCK_HELPER="+root)
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createNoWindow}
	stdin := must2(cmd.StdinPipe())
	check(t, cmd.Start())
	t.Cleanup(func() {
		_ = stdin.Close()
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	deadline := time.Now().Add(15 * time.Second)
	for {
		if _, err := os.Stat(filepath.Join(root, "ready")); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("el ayudante no tomó el bloqueo")
		}
		time.Sleep(10 * time.Millisecond)
	}
	settings := filepath.Join(root, "launcher.json")
	if _, err := AcquireLease(settings); startKind(err) != StartBusy {
		t.Fatal(err)
	}
	check(t, cmd.Process.Kill())
	_ = cmd.Wait()
	lease, err := AcquireLease(settings)
	check(t, err)
	check(t, lease.Close())
}

// Las pruebas siguientes ejercitan el worker sin lanzar apps.

func fixture(imported bool) (*run, Document, Profile) {
	document := DefaultDocument()
	profile := NewProfile("terminal-qa", "QA")
	profile.Imported = imported
	profile.Steps = []Step{{AppID: document.Apps[0].ID}, {AppID: document.Apps[1].ID}}
	policy := DefaultPolicy()
	policy.Failure, policy.Cancel, policy.Exit = FailureContinue, CloseLeave, CloseLeave
	profile.SetPolicy(policy)
	return newRun(newSnapshot(2, []int{0, 1}), &Processes{}, []int{0, 1}), document, profile
}

func noWait(time.Duration) bool { return false }

func drain(r *run) (events []Progress) {
	for {
		select {
		case p := <-r.progress:
			events = append(events, p)
		default:
			return events
		}
	}
}

func TestOutcomeComesFromStepPipeline(t *testing.T) {
	for _, succeed := range []bool{true, false} {
		r, document, profile := fixture(false)
		calls := 0
		outcome := r.runWith(&profile, nil, func() bool {
			return r.runPass(&document, &profile, &Discovery{}, func(*App, *Step, *Profile, *Discovery, int) (uint32, error) {
				calls++
				if succeed {
					return 1, nil
				}
				return 0, errors.New("fallo")
			}, noWait)
		}, noWait)
		want := ipc.ChainOutcome{Kind: ipc.ChainOutcomeCompleted}
		if !succeed {
			want = failed(ipc.ChainFailureStepFailed)
		}
		events := drain(r)
		if calls != 2 || outcome != want || !r.results.Complete || !slices.Equal(r.results.FailedIndices(), map[bool][]int{false: {0, 1}}[succeed]) {
			t.Fatal(calls, outcome, events)
		}
	}
}

func TestRetryAllDoesNotKeepPreviousReady(t *testing.T) {
	r, document, profile := fixture(false)
	policy := profile.EffectivePolicy()
	policy.Retry, policy.MaxRetries = RetryAll, 1
	profile.SetPolicy(policy)
	pass := 0
	outcome := r.runWith(&profile, nil, func() bool {
		pass++
		return r.runPass(&document, &profile, &Discovery{}, func(_ *App, _ *Step, _ *Profile, _ *Discovery, index int) (uint32, error) {
			if index == 0 {
				return 0, errors.New("fallo")
			}
			return 1, nil
		}, func(time.Duration) bool {
			if pass == 2 {
				r.cancel.Cancel()
				return true
			}
			return false
		})
	}, noWait)
	if pass != 2 || outcome.CancelledReason != ipc.CancelReasonUser || r.results.Steps[1].State != ipc.StepStateNotRun ||
		!slices.Equal(r.results.FailedIndices(), []int{0}) {
		t.Fatal(pass, outcome, r.results)
	}
}

func TestStepSnapshot(t *testing.T) {
	s := newSnapshot(5, []int{1, 3, 4})
	s.mark(1, ipc.StepStateReady)
	s.mark(3, ipc.StepStateFailed)
	s.mark(3, ipc.StepStateWaiting)
	s.finish(false)
	states := func() (all []ipc.StepState) {
		for _, step := range s.Steps {
			all = append(all, step.State)
		}
		return
	}
	if !slices.Equal(states(), []ipc.StepState{ipc.StepStateNotSelected, ipc.StepStateReady, ipc.StepStateNotSelected, ipc.StepStateFailed, ipc.StepStateNotRun}) {
		t.Fatal(states())
	}
	s.reset([]int{1, 3, 4})
	s.mark(1, ipc.StepStateLaunching)
	s.mark(4, ipc.StepStateWaiting)
	s.finish(true)
	if s.Steps[1].State != ipc.StepStateCancelled || s.Steps[3].State != ipc.StepStateNotRun || s.Steps[4].State != ipc.StepStateCancelled ||
		!slices.Equal(s.FailedIndices(), []int{3}) || newSnapshot(StepLimit+1, nil) != nil {
		t.Fatal(states())
	}
}

func TestQuestions(t *testing.T) {
	yes := []ipc.LauncherAction{ipc.LauncherActionContinue, ipc.LauncherActionStop}
	cancel := newCancellation()
	p := newPending()
	elapsed := time.Duration(0)
	q := &question{id: 1, actions: yes, clock: func() time.Duration { return elapsed }}
	p.open(q)
	if p.commit(2, ipc.LauncherActionStop, cancel) != ErrStaleQuestion || p.commit(1, ipc.LauncherActionRestart, cancel) != ErrInvalidAction {
		t.Fatal("respuesta inválida aceptada")
	}
	elapsed = 119 * time.Second
	check(t, p.commit(1, ipc.LauncherActionContinue, cancel))
	if p.commit(1, ipc.LauncherActionStop, cancel) != ErrStaleQuestion {
		t.Fatal("sustituida")
	}
	// La comprometida gana a caducidad y parada posteriores.
	elapsed = DecisionTimeout
	cancel.prepareShutdown()
	if action, err := p.await(q, cancel); err != nil || action != ipc.LauncherActionContinue {
		t.Fatal(action, err)
	}
	// Caducada en el plazo exacto.
	cancel = newCancellation()
	q = &question{id: 2, actions: yes, clock: func() time.Duration { return DecisionTimeout }}
	p.open(q)
	if p.commit(2, ipc.LauncherActionStop, cancel) != ErrStaleQuestion {
		t.Fatal("caducada aceptada")
	}
	if _, err := p.await(q, cancel); err != errDecisionExpired {
		t.Fatal(err)
	}
	// Cancelar rechaza continuar pero la pregunta de cierre sigue contestable.
	cancel.Cancel()
	zero := func() time.Duration { return 0 }
	p.open(&question{id: 3, actions: yes, clock: zero})
	if p.commit(3, ipc.LauncherActionContinue, cancel) != ErrStaleQuestion {
		t.Fatal("continuar tras cancelar")
	}
	closing := &question{id: 4, actions: []ipc.LauncherAction{ipc.LauncherActionLeave, ipc.LauncherActionCloseStarted}, clock: zero, closing: true}
	p.open(closing)
	check(t, p.commit(4, ipc.LauncherActionCloseStarted, cancel))
	cancel.prepareShutdown()
	if p.commit(4, ipc.LauncherActionLeave, cancel) != ErrStaleQuestion {
		t.Fatal("tras cierre")
	}
}

func TestExpiryIsTypedAndQuestionIdsDoNotWrap(t *testing.T) {
	r, _, profile := fixture(false)
	if _, err := r.askWith(NoStep, "QA", false, func() time.Duration { return DecisionTimeout }, []ipc.LauncherAction{ipc.LauncherActionStop}); err == nil {
		t.Fatal("sin caducidad")
	}
	if o := r.finish(&profile, false); o != failed(ipc.ChainFailureDecisionExpired) {
		t.Fatal(o)
	}
	r, _, _ = fixture(false)
	r.nextDecision = ^uint64(0)
	if _, err := r.ask(NoStep, "QA", false, ipc.LauncherActionStop); err == nil || len(drain(r)) != 0 {
		t.Fatal("identificador reutilizado")
	}
}

// reply contesta la próxima pregunta y devuelve su mensaje.
func reply(r *run, action ipc.LauncherAction) chan *ipc.Decision {
	asked := make(chan *ipc.Decision, 1)
	go func() {
		p := <-r.progress
		r.pending.reply(p.Decision.ID, action)
		asked <- p.Decision
	}()
	return asked
}

func importedDiscovery(path string) *Discovery {
	return &Discovery{Apps: []Detected{{ID: "obs", Executable: path}}}
}

func TestTrustReview(t *testing.T) {
	root := filepath.Join(t.TempDir(), "trust")
	r, document, profile := fixture(true)
	profile.Steps = []Step{{AppID: "obs"}}
	found := importedDiscovery(`C:\QA\must-not-execute.exe`)
	asked := reply(r, ipc.LauncherActionCancel)
	if r.reviewAt(&document, &profile, found, root) == nil || !r.trustDeclined {
		t.Fatal("rechazo")
	}
	decision := <-asked
	if !slices.Equal(decision.Actions, []ipc.LauncherAction{ipc.LauncherActionTrust, ipc.LauncherActionCancel}) {
		t.Fatal(decision)
	}
	if _, err := os.Stat(root); err == nil {
		t.Fatal("cancelar no recuerda")
	}
	asked = reply(r, ipc.LauncherActionTrust)
	check(t, r.reviewAt(&document, &profile, found, root))
	<-asked
	check(t, r.reviewAt(&document, &profile, found, root))
	if len(drain(r)) != 0 {
		t.Fatal("repregunta lo confiado")
	}
	profile.Steps[0].ArgsOverride = &List[string]{"changed"}
	asked = reply(r, ipc.LauncherActionTrust)
	check(t, r.reviewAt(&document, &profile, found, root))
	<-asked
}

func TestTrustDeclineOutcome(t *testing.T) {
	r, document, profile := fixture(true)
	profile.Steps = []Step{{AppID: "obs"}}
	reply(r, ipc.LauncherActionCancel)
	outcome := r.runWith(&profile, func() error {
		return r.reviewAt(&document, &profile, importedDiscovery(`C:\QA\x.exe`), t.TempDir())
	}, func() bool { t.Fatal("no debe ejecutar"); return false }, noWait)
	if outcome.CancelledReason != ipc.CancelReasonTrustDeclined {
		t.Fatal(outcome)
	}
}

// La huella coincide con la que calcula Rust: la confianza ya guardada sigue valiendo.
func TestReviewFingerprintMatchesRust(t *testing.T) {
	document := DefaultDocument()
	document.Apps = append(document.Apps, App{ID: "custom:1", Name: "Aplicación de prueba", Args: []string{"--sample"}})
	profile := NewProfile("fixture", "Perfil QA")
	profile.Imported = true
	profile.Steps = []Step{{AppID: "custom:1"}}
	found := &Discovery{Apps: []Detected{{ID: "custom:1", Executable: "QA/app.exe"}}}
	hash, message, err := reviewContent(&document, &profile, found)
	check(t, err)
	if hash != "8d3feeb9425862c9edfe3968e9e6c17e6e43721fc251d075cbe4e271c81d541b" {
		t.Fatal(hash, message)
	}
	used := profile
	used.LaunchCount = 9
	if same, _, _ := reviewContent(&document, &used, found); same != hash {
		t.Fatal("las estadísticas no cambian la huella")
	}
	for i, change := range []func(*Profile){
		func(p *Profile) { p.Steps[0].DelaySeconds = 5 },
		func(p *Profile) { p.FirstStepDelay = 5 },
		func(p *Profile) { p.LaunchOnWindowsStartup = true },
		func(p *Profile) { p.Hotkey = "ctrl+l" },
		func(p *Profile) { p.MaxRetries = 2 },
	} {
		changed := profile.clone()
		change(&changed)
		if other, _, _ := reviewContent(&document, &changed, found); other == hash {
			t.Error("cambio", i)
		}
	}
}

// Al apagar no se aplica la política de cancelar: las apps quedan.
func TestShutdownNeverAppliesTheCancelPolicy(t *testing.T) {
	r, _, profile := fixture(false)
	policy := profile.EffectivePolicy()
	policy.Cancel = CloseStarted
	profile.SetPolicy(policy)
	owned(t, r.processes, profile.ID)
	r.cancel.prepareShutdown()
	outcome := r.finish(&profile, false)
	if outcome.CancelledReason != ipc.CancelReasonShutdown || !alive(t, r.processes, profile.ID) {
		t.Fatal("apagar cerró las apps", outcome)
	}
}

// La confianza concedida a la vez que se cancela no se recuerda.
func TestTrustCancelledAtOnceIsNotSaved(t *testing.T) {
	root := filepath.Join(t.TempDir(), "trust")
	r, document, profile := fixture(true)
	profile.Steps = []Step{{AppID: "obs"}}
	result := make(chan error, 1)
	go func() {
		result <- r.reviewAt(&document, &profile, importedDiscovery(`C:\QA\must-not-execute.exe`), root)
	}()
	<-r.progress
	// Ambas órdenes antes de que el worker pueda mirar ninguna.
	r.pending.mu.Lock()
	r.pending.q.selected = ipc.LauncherActionTrust
	r.cancel.Cancel()
	r.pending.mu.Unlock()
	r.pending.signal()
	if err := <-result; err == nil || r.trustDeclined {
		t.Fatal("cancelar gana a confiar, y no es un rechazo", err, r.trustDeclined)
	}
	if _, err := os.Stat(root); err == nil {
		t.Fatal("recordó la confianza")
	}
}
