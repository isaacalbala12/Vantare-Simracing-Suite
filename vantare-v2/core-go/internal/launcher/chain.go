package launcher

import (
	"errors"
	"fmt"
	"math"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"vantare/core/internal/ipc"

	"golang.org/x/sys/windows"
)

// Status es el estado de un aviso de progreso.
type Status int

const (
	StatusPending Status = iota
	StatusWaiting
	StatusLaunching
	StatusReady
	StatusFailed
	StatusCancelled
	StatusDone
)

// NoStep marca un aviso de la cadena entera.
const NoStep = -1

// Progress es un aviso del worker; PID 0 significa sin proceso.
type Progress struct {
	Step     int
	Status   Status
	PID      uint32
	Message  string
	Success  bool
	Decision *ipc.Decision
}

// Cancellation es la orden de parar, compartida con el worker.
type Cancellation struct {
	mu                        sync.Mutex
	stopped, closed, finished bool
	done, shutdown            chan struct{}
}

func newCancellation() *Cancellation {
	return &Cancellation{done: make(chan struct{}), shutdown: make(chan struct{})}
}

// Cancel pide parar; no promete cuál será el final.
func (c *Cancellation) Cancel() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.stop()
}

func (c *Cancellation) stop() {
	if !c.stopped {
		c.stopped = true
		close(c.done)
	}
}

func (c *Cancellation) Cancelled() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.stopped
}

func (c *Cancellation) prepareShutdown() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.closed {
		c.closed = true
		close(c.shutdown)
	}
	c.stop()
}

func (c *Cancellation) isShutdown() bool {
	select {
	case <-c.shutdown:
		return true
	default:
		return false
	}
}

// commitTerminal decide el final: desde aquí no se aceptan cancelaciones.
func (c *Cancellation) commitTerminal() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.finished = true
	return c.stopped
}

// wait espera delay; true si la cadena se canceló.
func (c *Cancellation) wait(delay time.Duration) bool {
	if delay > 0 {
		timer := time.NewTimer(delay)
		defer timer.Stop()
		select {
		case <-c.done:
		case <-timer.C:
		}
	}
	return c.Cancelled()
}

// ErrFinished rechaza cancelar una cadena cuyo final ya está decidido.
var ErrFinished = errors.New("la cadena ya terminó")

// eventsPerStep es holgado: el peor reintento emite unos 20 avisos por paso. Si
// el canal se llena es que nadie lo lee y la cadena termina como fallo interno.
const eventsPerStep = 32

type run struct {
	resultsMu sync.Mutex
	results   *StepSnapshot
	cancel    *Cancellation
	progress  chan Progress
	pending   *pending
	processes *Processes
	selected  []int
	// Solo los toca el worker.
	nextDecision  uint64
	failure       ipc.ChainFailure
	trustDeclined bool
}

func newRun(results *StepSnapshot, processes *Processes, selected []int) *run {
	return &run{results: results, cancel: newCancellation(), progress: make(chan Progress, eventsPerStep*(len(selected)+1)),
		pending: newPending(), processes: processes, selected: selected, nextDecision: 1}
}

func (r *run) send(p Progress) bool {
	select {
	case r.progress <- p:
		return true
	default:
		return false
	}
}

func (r *run) emit(step int, status Status, pid uint32, message string, success bool) bool {
	return r.send(Progress{Step: step, Status: status, PID: pid, Message: message, Success: success})
}

var stepStates = [...]ipc.StepState{
	StatusPending: ipc.StepStateWaiting, StatusWaiting: ipc.StepStateWaiting, StatusLaunching: ipc.StepStateLaunching,
	StatusReady: ipc.StepStateReady, StatusFailed: ipc.StepStateFailed, StatusCancelled: ipc.StepStateCancelled, StatusDone: ipc.StepStateReady,
}

func (r *run) emitStep(index int, status Status, pid uint32, message string, success bool) bool {
	r.mark(index, stepStates[status])
	sent := r.emit(index, status, pid, message, success)
	if !sent {
		r.failure = ipc.ChainFailureInternal
	}
	return sent
}

func (r *run) mark(index int, state ipc.StepState) {
	r.resultsMu.Lock()
	defer r.resultsMu.Unlock()
	r.results.mark(index, state)
}

func (r *run) finishSteps(cancelled bool) {
	r.resultsMu.Lock()
	defer r.resultsMu.Unlock()
	r.results.finish(cancelled)
}

func (r *run) ask(step int, message string, closing bool, actions ...ipc.LauncherAction) (ipc.LauncherAction, error) {
	if step != NoStep {
		r.mark(step, ipc.StepStateWaiting)
	}
	started := time.Now()
	return r.askWith(step, message, closing, func() time.Duration { return time.Since(started) }, actions)
}

func (r *run) askWith(step int, message string, closing bool, elapsed clock, actions []ipc.LauncherAction) (ipc.LauncherAction, error) {
	id := r.nextDecision
	if id == math.MaxUint64 {
		return "", errors.New("identificador de pregunta agotado")
	}
	r.nextDecision++
	q := &question{id: id, actions: actions, clock: elapsed, closing: closing}
	r.pending.open(q)
	if !r.send(Progress{Step: step, Status: StatusWaiting, Message: message,
		Decision: &ipc.Decision{ID: id, Message: message, Actions: actions}}) {
		r.pending.close(q)
		return "", errors.New("publicar decisión: nadie lee el progreso")
	}
	action, err := r.pending.await(q, r.cancel)
	if errors.Is(err, errDecisionExpired) {
		r.failure = ipc.ChainFailureDecisionExpired
	}
	return action, err
}

// RetrySteps son los índices que repetir a partir del progreso observado.
func RetrySteps(profile Profile, progress []Progress, scope ipc.RetryScope) []int {
	var steps []int
	for index := range profile.Steps {
		last := StatusPending
		for _, p := range progress {
			if p.Step == index && (p.Status == StatusReady || p.Status == StatusFailed || p.Status == StatusCancelled) {
				last = p.Status
			}
		}
		if scope == ipc.RetryScopeAll || last == StatusFailed {
			steps = append(steps, index)
		}
	}
	return steps
}

// Chain es una cadena en marcha. Hay que cerrarla con Shutdown.
type Chain struct {
	// Progress nunca bloquea al worker.
	Progress <-chan Progress
	run      *run
	done     chan struct{}
	result   ipc.ChainOutcome // válido tras done
	reported bool
}

// Start arranca la cadena en su propia goroutine. found se ejecuta allí.
// selected nil son todos los pasos. settings identifica el documento compartido.
func Start(document Document, profile Profile, found func([]App) Discovery, processes *Processes, selected []int, settings string) (*Chain, error) {
	if selected == nil {
		for i := range profile.Steps {
			selected = append(selected, i)
		}
	}
	invalid := len(selected) == 0
	for i, index := range selected {
		invalid = invalid || index < 0 || index >= len(profile.Steps) || i > 0 && selected[i-1] >= index
	}
	if invalid {
		return nil, &StartError{StartInvalid, "seleccion de reintento vacia o invalida"}
	}
	if err := document.Validate(); err != nil {
		return nil, &StartError{StartInvalid, err.Error()}
	}
	// Valida también el perfil temporal del lanzamiento de una sola app.
	checked := document
	checked.Profiles, checked.LmuTriggerProfile = []Profile{profile}, nil
	if err := checked.Validate(); err != nil {
		return nil, &StartError{StartInvalid, err.Error()}
	}
	lease, err := AcquireLease(settings)
	if err != nil {
		return nil, err
	}
	results := newSnapshot(len(profile.Steps), selected)
	if results == nil {
		lease.Close()
		return nil, &StartError{StartInvalid, "resultados de pasos fuera de limite"}
	}
	r := newRun(results, processes, slices.Clone(selected))
	document, profile = document.clone(), profile.clone()
	return spawn(r, lease, func() ipc.ChainOutcome {
		discovery := found(document.Apps)
		return r.run(&document, &profile, &discovery)
	}), nil
}

func spawn(r *run, lease *Lease, work func() ipc.ChainOutcome) *Chain {
	c := &Chain{Progress: r.progress, run: r, done: make(chan struct{})}
	go func() {
		defer close(c.done)
		defer func() {
			if panicked := recover(); panicked != nil {
				c.result = failed(ipc.ChainFailureWorkerPanicked)
			}
			r.cancel.commitTerminal()
			if lease != nil {
				lease.Close()
			}
		}()
		c.result = work()
	}()
	return c
}

// Cancel pide parar la cadena.
func (c *Chain) Cancel() { c.run.cancel.Cancel() }

// CancelChecked acepta la cancelación solo si el final no está decidido.
func (c *Chain) CancelChecked() error {
	cancel := c.run.cancel
	cancel.mu.Lock()
	defer cancel.mu.Unlock()
	if cancel.finished || c.Finished() {
		return ErrFinished
	}
	cancel.stop()
	return nil
}

// StepResults es una copia de los resultados por paso.
func (c *Chain) StepResults() StepSnapshot {
	c.run.resultsMu.Lock()
	defer c.run.resultsMu.Unlock()
	s := *c.run.results
	s.Steps, s.lastTerminal = slices.Clone(s.Steps), slices.Clone(s.lastTerminal)
	return s
}

// Answer responde sin comprobar; una respuesta que no encaja se descarta.
func (c *Chain) Answer(id uint64, action ipc.LauncherAction) { c.run.pending.reply(id, action) }

// AnswerChecked responde y explica el rechazo; nunca concede confianza.
func (c *Chain) AnswerChecked(id uint64, action ipc.LauncherAction) error {
	if action == ipc.LauncherActionTrust {
		return ErrTrustRequiresEditor
	}
	return c.run.pending.commit(id, action, c.run.cancel)
}

// AnswerReviewed concede la confianza; solo tras validar la revisión mostrada.
func (c *Chain) AnswerReviewed(id uint64) error {
	return c.run.pending.commit(id, ipc.LauncherActionTrust, c.run.cancel)
}

func (c *Chain) Finished() bool {
	select {
	case <-c.done:
		return true
	default:
		return false
	}
}

// PrepareShutdown cancela como cierre: no pregunta ni cierra apps.
func (c *Chain) PrepareShutdown() { c.run.cancel.prepareShutdown() }

// Outcome es el final, si el worker terminó; no cancela.
func (c *Chain) Outcome() (ipc.ChainOutcome, bool) {
	if !c.Finished() {
		return ipc.ChainOutcome{}, false
	}
	c.reported = true
	return c.result, true
}

// Shutdown cancela y espera al worker.
func (c *Chain) Shutdown() error {
	c.PrepareShutdown()
	<-c.done
	first := !c.reported
	c.reported = true
	if first && c.result == failed(ipc.ChainFailureWorkerPanicked) {
		return errors.New("el worker Launcher terminó con panic")
	}
	return nil
}

func failed(reason ipc.ChainFailure) ipc.ChainOutcome {
	return ipc.ChainOutcome{Kind: ipc.ChainOutcomeFailed, Reason: reason}
}

// Variable solo para las pruebas bajo un Job que prohíbe salirse.
var createFlags uint32 = windows.CREATE_NO_WINDOW | windows.CREATE_BREAKAWAY_FROM_JOB

// command arranca la app fuera del Job, para que sobreviva al Hub o al supervisor.
func command(executable string, args []string) (*exec.Cmd, error) {
	if !IsExecutable(executable) {
		return nil, fmt.Errorf("ejecutable ausente: %s", executable)
	}
	// Windows entrega .bat y .cmd a cmd.exe, que reinterpretaría estos signos.
	if ext := lowerASCII(filepath.Ext(executable)); (ext == ".bat" || ext == ".cmd") &&
		slices.ContainsFunc(args, func(a string) bool { return strings.ContainsAny(a, "&|<>^%!\"()\r\n") }) {
		return nil, fmt.Errorf("arrancar %s: argumentos no admitidos para un script", executable)
	}
	cmd := &exec.Cmd{Path: executable, Args: append([]string{executable}, args...), Dir: filepath.Dir(executable),
		SysProcAttr: &syscall.SysProcAttr{CreationFlags: createFlags}}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("arrancar %s: %w", executable, err)
	}
	return cmd, nil
}

func (r *run) resolveOpen(executable string, app *App, profile *Profile, index int) (uint32, error) {
	running, err := RunningAll(executable)
	if err != nil || len(running) == 0 {
		return 0, err
	}
	owns, err := r.processes.Owns(executable, running)
	if err != nil {
		return 0, err
	}
	var action ipc.LauncherAction
	switch profile.EffectivePolicy().AlreadyRunning {
	case RunningReuse:
		action = ipc.LauncherActionReuse
	case RunningRestart:
		action = ipc.LauncherActionRestart
	default:
		actions := []ipc.LauncherAction{ipc.LauncherActionReuse, ipc.LauncherActionCancel}
		if owns {
			actions = []ipc.LauncherAction{ipc.LauncherActionReuse, ipc.LauncherActionRestart, ipc.LauncherActionCancel}
		}
		if action, err = r.ask(index, app.Name+" ya está abierta", false, actions...); err != nil {
			return 0, err
		}
	}
	switch action {
	case ipc.LauncherActionReuse:
		return running[0], nil
	case ipc.LauncherActionRestart:
		return 0, r.processes.Restart(executable, running)
	}
	r.cancel.Cancel()
	return 0, errCancelled
}

var errCancelled = errors.New("cadena cancelada")

func (r *run) launch(app *App, step *Step, profile *Profile, discovery *Discovery, index int) (uint32, error) {
	detected := discovery.App(app.ID)
	if detected == nil {
		return 0, errors.New("app sin descubrimiento")
	}
	executable := detected.Executable
	if !IsExecutable(executable) {
		return 0, errors.New("app sin ejecutable verificable")
	}
	if pid, err := r.resolveOpen(executable, app, profile, index); err != nil || pid != 0 {
		return pid, err
	}
	if err := r.processes.Available(); err != nil {
		return 0, err
	}
	identity, err := Canonicalize(executable)
	if err != nil {
		return 0, fmt.Errorf("identidad del ejecutable: %w", err)
	}
	program, args, steam, err := effectiveCommand(app, step, discovery)
	if err != nil {
		return 0, err
	}
	cmd, err := command(program, args)
	if err != nil {
		return 0, err
	}
	pid := uint32(cmd.Process.Pid)
	var dispatcher *child
	if steam {
		// Steam no es nuestro: se observa y se suelta, nunca se cierra.
		dispatcher = &child{cmd}
		defer dispatcher.release()
	} else {
		r.processes.Record(profile.ID, app.ID, identity, cmd)
	}
	if !r.emit(index, StatusLaunching, pid, app.Name, false) {
		return 0, errors.New("vista Launcher cerrada")
	}
	return r.probe(executable, pid, dispatcher)
}

// effectiveCommand resuelve lo que se muestra en la revisión y lo que se ejecuta.
func effectiveCommand(app *App, step *Step, discovery *Discovery) (string, []string, bool, error) {
	detected := discovery.App(app.ID)
	if detected == nil || detected.Executable == "" {
		return "", nil, false, errors.New("Ruta de aplicación no encontrada")
	}
	args := []string(app.Args)
	if step.ArgsOverride != nil {
		args = *step.ArgsOverride
	}
	args = append([]string{}, args...)
	if app.ID == "discord" && equalASCII(filepath.Base(detected.Executable), "Update.exe") && len(args) == 0 {
		args = []string{"--processStart", "Discord.exe"}
	}
	if known := catalogApp(app.ID); known != nil && known.SteamID != 0 {
		if discovery.SteamExecutable == "" {
			return "", nil, false, errors.New("Steam no encontrado; no se puede lanzar el juego")
		}
		return discovery.SteamExecutable, append([]string{"-applaunch", fmt.Sprint(known.SteamID)}, args...), true, nil
	}
	return detected.Executable, args, false, nil
}

const (
	startGrace = 3 * time.Second
	steamGrace = 2 * time.Minute
	probeEvery = 50 * time.Millisecond
	retryPause = 250 * time.Millisecond
)

// probe confirma el arranque; dispatcher solo existe al lanzar por Steam.
func (r *run) probe(executable string, pid uint32, dispatcher *child) (uint32, error) {
	start, steam := time.Now(), dispatcher != nil
	grace := startGrace
	if steam {
		grace = steamGrace
	}
	for {
		if r.cancel.Cancelled() {
			return 0, errCancelled
		}
		var code *uint32
		var err error
		if steam {
			game, err := FirstRunning(executable)
			if err != nil || game != 0 {
				return game, err
			}
			if code, err = dispatcher.poll(); err != nil {
				return 0, fmt.Errorf("observar dispatcher: %w", err)
			}
		} else if code, err = r.processes.Status(pid); err != nil {
			return 0, err
		}
		if code != nil {
			if *code != 0 {
				return 0, fmt.Errorf("%s terminó con %s", executable, exitText(*code))
			}
			// Steam puede salir con 0: solo el ejecutable del juego lo confirma.
			if !steam {
				return pid, nil
			}
		}
		if time.Since(start) >= grace {
			if steam {
				return 0, errors.New("Steam no produjo un proceso de juego en 120 segundos")
			}
			return pid, nil
		}
		if r.cancel.wait(probeEvery) {
			return 0, errCancelled
		}
	}
}

func (r *run) run(document *Document, profile *Profile, discovery *Discovery) ipc.ChainOutcome {
	return r.runWith(profile,
		func() error { return r.reviewImport(document, profile, discovery) },
		func() bool { return r.runPass(document, profile, discovery, r.launch, r.cancel.wait) },
		r.cancel.wait)
}

func (r *run) runWith(profile *Profile, review func() error, pass func() bool, wait func(time.Duration) bool) ipc.ChainOutcome {
	if profile.Imported {
		if err := review(); err != nil {
			r.emit(NoStep, StatusCancelled, 0, err.Error(), false)
			cancelled := r.cancel.commitTerminal() || r.trustDeclined
			r.finishSteps(cancelled)
			if cancelled {
				return r.cancelledOutcome()
			}
			if r.failure != "" {
				return failed(r.failure)
			}
			return failed(ipc.ChainFailureInternal)
		}
	}
	policy := profile.EffectivePolicy()
	var retries uint8
	if policy.Retry == RetryAll {
		retries = policy.MaxRetries
	}
	success := false
	for attempt := uint8(0); ; attempt++ {
		r.failure = ""
		success = pass()
		if success || r.cancel.Cancelled() || attempt == retries || wait(retryPause) {
			break
		}
	}
	return r.finish(profile, success)
}

type execute func(*App, *Step, *Profile, *Discovery, int) (uint32, error)

func (r *run) runPass(document *Document, profile *Profile, discovery *Discovery, launch execute, wait func(time.Duration) bool) bool {
	r.resultsMu.Lock()
	r.results.reset(r.selected)
	r.resultsMu.Unlock()
	policy := profile.EffectivePolicy()
	success := true
	for index := range profile.Steps {
		if !slices.Contains(r.selected, index) {
			continue
		}
		step := &profile.Steps[index]
		delay := step.DelaySeconds
		if index == 0 {
			delay = policy.FirstStepDelay
		}
		if !r.emitStep(index, StatusPending, 0, fmt.Sprintf("%s · espera %d s", step.AppID, delay), false) {
			return false
		}
		if wait(time.Duration(delay) * time.Second) {
			return false
		}
		app := document.app(step.AppID)
		if app == nil {
			return false
		}
		var pid uint32
		err := errors.New("paso no ejecutado")
		var retries uint8
		if policy.Retry == RetryFailed {
			retries = policy.MaxRetries
		}
		for attempt := uint8(0); attempt <= retries && !r.cancel.Cancelled(); attempt++ {
			r.mark(index, ipc.StepStateLaunching)
			pid, err = launch(app, step, profile, discovery, index)
			if err == nil || r.cancel.Cancelled() || attempt < retries && wait(retryPause) {
				break
			}
		}
		if err == nil {
			if !r.emitStep(index, StatusReady, pid, app.Name, true) {
				return false
			}
			continue
		}
		success = false
		status := StatusFailed
		if r.cancel.Cancelled() {
			status = StatusCancelled
		}
		if !r.emitStep(index, status, 0, err.Error(), false) {
			return false
		}
		if r.cancel.Cancelled() || r.failureAction(profile, app.Name, index) != ipc.LauncherActionContinue {
			break
		}
	}
	return success
}

func (r *run) finish(profile *Profile, success bool) ipc.ChainOutcome {
	cancelled := r.cancel.commitTerminal()
	cleanupFailed := false
	if cancelled && !r.cancel.isShutdown() {
		if err := r.closeCancelled(profile); err != nil {
			cleanupFailed = true
			r.emit(NoStep, StatusFailed, 0, err.Error(), false)
		}
	}
	r.finishSteps(cancelled)
	status, message := StatusDone, "Cadena terminada con errores"
	switch {
	case cancelled:
		status, message = StatusCancelled, "Cadena cancelada"
	case success:
		message = "Cadena completada"
	}
	r.emit(NoStep, status, 0, message, success && !cancelled)
	switch {
	case cleanupFailed:
		return failed(ipc.ChainFailureCleanupFailed)
	case cancelled:
		return r.cancelledOutcome()
	case success:
		return ipc.ChainOutcome{Kind: ipc.ChainOutcomeCompleted}
	case r.failure != "":
		return failed(r.failure)
	}
	return failed(ipc.ChainFailureStepFailed)
}

func (r *run) cancelledOutcome() ipc.ChainOutcome {
	reason := ipc.CancelReasonUser
	switch {
	case r.cancel.isShutdown():
		reason = ipc.CancelReasonShutdown
	case r.trustDeclined:
		reason = ipc.CancelReasonTrustDeclined
	}
	return ipc.ChainOutcome{Kind: ipc.ChainOutcomeCancelled, CancelledReason: reason}
}

func (r *run) failureAction(profile *Profile, name string, index int) ipc.LauncherAction {
	switch profile.EffectivePolicy().Failure {
	case FailureContinue:
		return ipc.LauncherActionContinue
	case FailureAsk:
		if index+1 < len(profile.Steps) {
			action, err := r.ask(index, name+" ha fallado. ¿Continuar con el siguiente paso?", false,
				ipc.LauncherActionStop, ipc.LauncherActionContinue)
			if err == nil {
				return action
			}
			r.emit(index, StatusFailed, 0, err.Error(), false)
		}
	}
	return ipc.LauncherActionStop
}

// closeCancelled cierra, si la política lo pide, solo lo iniciado por el perfil.
func (r *run) closeCancelled(profile *Profile) error {
	has, err := r.processes.HasProfile(profile.ID)
	if err != nil || !has {
		return err
	}
	var action ipc.LauncherAction
	switch profile.EffectivePolicy().Cancel {
	case CloseLeave:
		return nil
	case CloseStarted:
		action = ipc.LauncherActionCloseStarted
	default:
		action, err = r.ask(NoStep, fmt.Sprintf("¿Cerrar las aplicaciones iniciadas por %s?", profile.Name), true,
			ipc.LauncherActionLeave, ipc.LauncherActionCloseStarted)
		if err != nil {
			return err
		}
	}
	if action == ipc.LauncherActionCloseStarted {
		return r.processes.CloseProfile(profile.ID)
	}
	return nil
}
