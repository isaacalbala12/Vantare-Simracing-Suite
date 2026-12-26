package supervisor

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"vantare/core/internal/guard"
	"vantare/core/internal/ipc"
	"vantare/core/internal/ipc/files"
	"vantare/core/internal/ipc/pipe"
	"vantare/core/internal/launcher"
	"vantare/core/internal/services"
	"vantare/core/internal/services/diagnostics"
)

const (
	residentVersion  = 2
	requestLimit     = 4096
	residentTick     = 50 * time.Millisecond
	authorityTimeout = 750 * time.Millisecond
	// noticeFor covers a long stint: the Hub is usually closed when a trigger fails.
	noticeFor = 2 * time.Hour
)

// residentWorker is the handle the session keeps: the resident itself lives on
// its own goroutine and only shares the process registry and the close policy.
type residentWorker struct {
	cancel context.CancelFunc
	done   chan struct{}
	failed error // valid after done: a panic or a close that lost the status
	// deadline is when the session gives up on the close; nil until it starts.
	deadline  atomic.Pointer[time.Time]
	processes launcher.Processes

	policy        sync.Mutex
	closeProfiles []string
}

// serve is the life of the resident goroutine: a panic is reported, never fatal
// to the supervisor.
func (w *residentWorker) serve(run func()) {
	defer close(w.done)
	defer func() {
		if value := recover(); value != nil {
			w.failed = fmt.Errorf("Launcher residente terminó con panic: %v", value)
			logf("%v", w.failed)
		}
	}()
	defer diagnostics.CapturePanic() // records, then the recover above reports
	run()
}

func (w *residentWorker) RequestShutdown() { w.cancel() }

func (w *residentWorker) closeBy(deadline time.Time) { w.deadline.Store(&deadline) }

func (w *residentWorker) PollShutdown() (bool, error) {
	w.cancel()
	select {
	case <-w.done:
		return true, w.failed
	default:
		return false, nil
	}
}

// ForceOnExit only asks the apps of close-on-exit profiles to terminate; it
// never waits more than 60 ms for a busy lock, even if the worker is stuck.
func (w *residentWorker) ForceOnExit() {
	w.cancel()
	if !w.policy.TryLock() {
		logf("cierre forzado de apps del Launcher: políticas Launcher ocupadas al cerrar")
		return
	}
	profiles := slices.Clone(w.closeProfiles)
	w.policy.Unlock()
	if err := w.processes.ForceClose(profiles); err != nil {
		logf("cierre forzado de apps del Launcher: %v", err)
	}
}

type activeScope struct {
	revision string
	account  ipc.AccountGeneration
}

type resident struct {
	worker     *residentWorker
	path       string
	startup    bool
	registered []int
	data       []byte // nil until the first successful load
	document   launcher.Document
	status     ipc.LauncherStatus
	serial     uint64
	question   uint64 // decision id inside the running chain
	active     ipc.RunID
	scope      *activeScope
	record     *runRecord
	chain      *launcher.Chain

	chainProfile string // perfil de la cadena en marcha
	lmu          launcher.LmuTrigger
	lmuOpen      func(launcher.Document) (bool, error)
	lmuEvery     time.Duration
	// lmuPending es el perfil de una apertura aún sin atender, hasta lmuUntil.
	lmuPending string
	lmuUntil   time.Time

	// notice is the last failed trigger. status.Error belongs to the document and
	// the orders, and every reload clears it.
	notice      string
	noticeUntil time.Time
	noticeFor   time.Duration

	observe func() (*ipc.AccountObservation, error)
	start   func(launcher.Document, launcher.Profile, []int) (*launcher.Chain, error)
	persist func(path string, next, observed []byte) error
	now     func() (uint64, error)
	save    func(raw []byte) // the status file
}

func newResident(path string, startup bool, worker *residentWorker) *resident {
	r := &resident{worker: worker, path: path, startup: startup, document: launcher.DefaultDocument(),
		serial: uint64(time.Now().UnixMilli()), now: ipc.WallMS}
	r.status.Profiles = []ipc.Registration{}
	r.lmuOpen, r.lmuEvery = launcher.LMUOpen, lmuEvery
	r.noticeFor = noticeFor
	if id, err := services.RandomID(); err == nil {
		r.status.Extension = newExecutionStatus(ipc.ResidentInstance(id))
	}
	r.save = func(raw []byte) { writeStatus(ipc.LauncherStatusPath(r.path), raw) }
	r.observe = func() (*ipc.AccountObservation, error) { return nil, errors.New("sin autoridad de cuenta") }
	r.start = func(document launcher.Document, profile launcher.Profile, selected []int) (*launcher.Chain, error) {
		scan := func(apps []launcher.App) launcher.Discovery { return launcher.Scan(apps, launcher.SystemSources()) }
		return launcher.Start(document, profile, scan, &r.worker.processes, selected, r.path)
	}
	r.persist = func(path string, next, observed []byte) error {
		return files.Save(path, next, files.Observed(observed), files.DefaultOptions())
	}
	return r
}

// readAccountSession asks the authority served by image for the account scope.
func readAccountSession(name, image string, timeout time.Duration) (*ipc.AccountObservation, error) {
	stop, err := pipe.NewEvent()
	if err != nil {
		return nil, err
	}
	defer stop.Close()
	return ipc.ReadAccountSession(ipc.AuthorityLink{Pipe: name, Image: image}, stop, timeout)
}

// StartResident runs the Launcher resident: hotkeys, mailbox and chains survive
// the Hub closing its window.
func StartResident(path string, profile *string, startup bool, pipeName, image string) (Worker, error) {
	ctx, cancel := context.WithCancel(context.Background())
	worker := &residentWorker{cancel: cancel, done: make(chan struct{})}
	r := newResident(path, startup, worker)
	r.observe = func() (*ipc.AccountObservation, error) {
		return readAccountSession(pipeName, image, authorityTimeout)
	}
	guard.Go("Launcher residente", func() {
		worker.serve(func() {
			defer r.background(r.save)()
			// Hotkeys belong to the thread that registered them. The shutdown removes
			// them all and hands the thread back: Go never closes the events of a
			// thread that dies locked.
			runtime.LockOSThread()
			defer runtime.UnlockOSThread()
			r.run(ctx, profile)
		})
	})
	return worker, nil
}

func (r *resident) run(ctx context.Context, profile *string) {
	r.reload()
	if profile != nil && ctx.Err() == nil {
		r.launch(*profile)
	}
	ticker := time.NewTicker(residentTick)
	defer ticker.Stop()
	var nextLMU time.Time
	for ticks := 0; ctx.Err() == nil; ticks = (ticks + 1) % 10 {
		if ticks == 0 {
			r.reload()
		}
		pendingShortcuts(func(id int) {
			if slices.Contains(r.registered, id) && id > 0 && id <= len(r.document.Profiles) {
				r.launch(r.document.Profiles[id-1].ID)
			}
		})
		r.request()
		r.progress()
		if now := time.Now(); !now.Before(nextLMU) {
			nextLMU = now.Add(r.lmuEvery)
			r.watchLMU()
		}
		if ticks == 0 {
			r.publish()
		}
		select {
		case <-ctx.Done():
		case <-ticker.C:
		}
	}
	r.shutdown()
}

func (r *resident) clearShortcuts() {
	for _, id := range r.registered {
		unregisterShortcut(id)
	}
	r.registered = r.registered[:0]
	// A message already queued with an old id must not launch the new profile.
	pendingShortcuts(nil)
}

func (r *resident) reload() {
	data, err := files.Read(r.path, files.MaxDocument)
	missing := errors.Is(err, os.ErrNotExist)
	if err != nil && !missing {
		r.setError(err.Error())
		return
	}
	if missing || data == nil {
		data = []byte{}
	}
	if r.data != nil && bytes.Equal(r.data, data) && r.status.Error == nil &&
		!slices.ContainsFunc(r.status.Profiles, func(p ipc.Registration) bool { return p.Error != nil }) {
		return
	}
	document := launcher.DefaultDocument()
	if !missing {
		if document, err = launcher.DocumentFromBytes(data); err != nil {
			r.setError(err.Error())
			return
		}
	}
	// An edit means the user has been to the Launcher.
	if r.data != nil && !bytes.Equal(r.data, data) {
		r.notice = ""
	}
	r.data, r.document = data, document
	r.reconcile()
	r.publish()
}

func (r *resident) reconcile() {
	r.clearShortcuts()
	r.status.Error = nil
	r.status.Profiles = []ipc.Registration{}
	used := map[launcher.Hotkey]bool{}
	var startupProfile *string
	closeProfiles := []string{}
	for i, profile := range r.document.Profiles {
		registration := ipc.Registration{Profile: profile.ID, Hotkey: profile.Hotkey}
		fail := func(message string) { registration.Error = &message }
		switch hotkey, err := launcher.ParseHotkey(profile.Hotkey); {
		case err != nil:
			fail(err.Error())
		case hotkey == nil:
		case used[*hotkey]:
			fail("atajo asignado a otro perfil")
		default:
			if err := registerShortcut(i+1, *hotkey); err != nil {
				fail(fmt.Sprintf("atajo %s en conflicto o no disponible: %v", profile.Hotkey, err))
			} else {
				registration.Registered = true
				used[*hotkey] = true
				r.registered = append(r.registered, i+1)
			}
		}
		r.status.Profiles = append(r.status.Profiles, registration)
		if profile.LaunchOnWindowsStartup && startupProfile == nil {
			startupProfile = &profile.ID
		}
		if profile.EffectivePolicy().Exit == launcher.CloseStarted {
			closeProfiles = append(closeProfiles, profile.ID)
		}
	}
	if r.startup {
		if err := registerStartup(r.path, startupProfile); err != nil {
			r.setError("inicio Windows: " + err.Error())
		} else {
			r.status.StartupProfile = startupProfile
		}
	}
	r.worker.policy.Lock()
	r.worker.closeProfiles = closeProfiles
	r.worker.policy.Unlock()
}

func registerStartup(path string, profile *string) error {
	if profile == nil {
		return syncStartup(nil)
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	cmd, err := startupCommand(exe, path, *profile)
	if err != nil {
		return err
	}
	return syncStartup(&cmd)
}

func (r *resident) setError(message string) { r.status.Error = &message }

// fail reports a launch that did not happen. Unlike setError it stays published
// until a chain starts, the document changes or noticeFor passes.
func (r *resident) fail(message string) {
	r.setError(message)
	r.notice, r.noticeUntil = message, time.Now().Add(r.noticeFor)
}

// currentScope is what a run is tied to; nil without a loaded document or account.
func (r *resident) currentScope() *activeScope {
	if r.data == nil {
		return nil
	}
	observation, err := r.observe()
	if err != nil || observation == nil {
		return nil
	}
	return &activeScope{services.ContentHash(r.data), observation.Generation}
}

// launch is the unchecked order: hotkeys, Windows startup and the old mailbox.
func (r *resident) launch(id string) {
	if r.chain != nil {
		r.fail("ya hay una cadena residente activa")
		return
	}
	index := slices.IndexFunc(r.document.Profiles, func(p launcher.Profile) bool { return p.ID == id })
	if index < 0 {
		r.fail("perfil inexistente")
		return
	}
	scope := r.currentScope()
	chain, err := r.start(r.document, r.document.Profiles[index], nil)
	if err != nil {
		r.fail(err.Error())
	} else {
		var run ipc.RunID
		if extension := r.status.Extension; extension != nil {
			run = beginRun(extension)
		}
		r.adopt(chain, run, scope, id, ipc.RunModeProfile, nil)
	}
	r.publish()
}

// adopt takes ownership of a started chain. A zero run means the execution ring
// is exhausted or absent: the chain still runs, without observation.
func (r *resident) adopt(chain *launcher.Chain, run ipc.RunID, scope *activeScope, profile string, mode ipc.RunMode, original []int) {
	r.status.Error, r.notice = nil, ""
	if run == 0 {
		r.status.Extension = nil
	}
	r.active, r.scope, r.chain, r.chainProfile = run, scope, chain, profile
	r.beginResults(profile, mode, original)
}

func (r *resident) request() {
	path := ipc.LauncherRequestPath(r.path)
	raw, err := files.Read(path, requestLimit)
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	if _, removeErr := removeOptional(path); removeErr != nil {
		r.setError("consumir petición: " + removeErr.Error())
		r.publish()
		return
	}
	var req ipc.LauncherRequest
	if err == nil {
		err = json.Unmarshal(raw, &req)
	}
	switch {
	case err != nil:
		r.setError("petición Launcher: " + err.Error())
	case req.Launch != nil:
		r.launch(req.Launch.Profile)
	case req.LaunchChecked != nil:
		r.launchChecked(*req.LaunchChecked)
	case req.AnswerChecked != nil:
		r.answerChecked(*req.AnswerChecked)
	case req.CancelChecked != nil:
		r.cancelChecked(*req.CancelChecked)
	case req.RehearseChecked != nil:
		r.rehearseChecked(*req.RehearseChecked)
	case req.RetryChecked != nil:
		r.retryChecked(*req.RetryChecked)
	case req.RemoveProfileChecked != nil:
		r.removeProfile(*req.RemoveProfileChecked)
	case req.Answer != nil:
		r.answer(*req.Answer)
	default:
		r.setError("petición Launcher no disponible")
	}
	r.publish()
}

func (r *resident) answer(answer ipc.LauncherRequestAnswer) {
	if answer.Action == ipc.LauncherActionTrust {
		r.setError("trust-requires-editor")
		return
	}
	current := r.status.Decision
	if r.chain == nil || current == nil || current.ID != answer.Decision {
		r.setError("decisión residente caducada o inválida")
		return
	}
	switch {
	case slices.Contains(current.Actions, answer.Action):
		r.chain.Answer(r.question, answer.Action)
	// Dismissing a Stop/Continue question cancels, although it has no Cancel
	// button; a closing question keeps its options.
	case answer.Action == ipc.LauncherActionCancel && !slices.Contains(current.Actions, ipc.LauncherActionLeave):
		r.chain.Cancel()
	default:
		r.setError("decisión residente caducada o inválida")
		return
	}
	r.clearQuestion()
}

func (r *resident) clearQuestion() {
	r.status.Decision = nil
	r.question = 0
	if r.status.Extension != nil {
		r.status.Extension.Question = nil
	}
}

func (r *resident) progress() {
	if r.chain == nil {
		return
	}
	changed := false
drain:
	for {
		select {
		case p, ok := <-r.chain.Progress:
			if !ok {
				break drain
			}
			changed = true
			r.status.Progress = p.Message
			if p.Decision == nil {
				continue
			}
			if r.serial == math.MaxUint64 {
				r.status.Extension = nil
				r.clearQuestion()
				continue
			}
			r.serial++
			r.question = p.Decision.ID
			decision := *p.Decision
			decision.ID = r.serial
			r.status.Decision = &decision
			if extension := r.status.Extension; extension != nil {
				extension.Question = nil
				if r.scope != nil && r.active != 0 {
					extension.Question = &ipc.QuestionScope{Decision: fmt.Sprint(r.serial), Run: r.active, Revision: r.scope.revision, Account: r.scope.account}
				}
			}
		default:
			break drain
		}
	}
	if r.chain.Finished() {
		r.finish()
		changed = true
	}
	if changed {
		r.publish()
	}
}

// finish collects the chain, waiting for its worker.
func (r *resident) finish() {
	chain := r.chain
	if err := chain.Shutdown(); err != nil {
		r.fail(err.Error())
	}
	run := r.active
	r.scope, r.active = nil, 0
	r.clearQuestion()
	if run != 0 {
		outcome, ok := chain.Outcome()
		if !ok {
			outcome = ipc.ChainOutcome{Kind: ipc.ChainOutcomeFailed, Reason: ipc.ChainFailureInternal}
		}
		r.finishResults(run, outcome, chain)
		if extension := r.status.Extension; extension != nil &&
			recordEvent(extension, ipc.EventKind{Kind: ipc.EventKindFinished, Run: run, FinishedOutcome: outcome}) == 0 {
			r.status.Extension = nil
		}
	}
	// El LMU que abrió esta cadena se da por visto antes de soltarla.
	if chosen := r.document.LmuTriggerProfile; chosen != nil && *chosen == r.chainProfile {
		r.watchLMU()
	}
	r.chain = nil
}

func (r *resident) publish() {
	r.refreshResults()
	if extension := r.status.Extension; extension != nil {
		extension.Ownership = r.ownership()
		extension.Results = nil
		if r.record != nil {
			summary := r.record.summary
			extension.Results = &summary
		}
		extension.Active = nil
		if r.chain != nil && r.scope != nil && r.active != 0 {
			extension.Active = &ipc.RunScope{Run: r.active, Revision: r.scope.revision, Account: r.scope.account}
		}
	}
	r.status.Running = r.chain != nil
	r.status.UpdatedMs = uint64(time.Now().UnixMilli())
	r.writeStatus()
}

func (r *resident) writeStatus() {
	r.status.Version = residentVersion
	status := r.status
	if status.Error == nil && r.notice != "" && time.Now().Before(r.noticeUntil) {
		status.Error, status.Notice = &r.notice, true
	}
	raw, err := ipc.LauncherStatusBytes(&status)
	if err != nil {
		logf("estado Launcher residente: %v", err)
		return
	}
	r.save(raw)
}

// Variable only so that a test can stall the disk.
var writeStatus = writeStatusFile

func writeStatusFile(path string, raw []byte) {
	current, err := files.ReadOptional(path, files.MaxDocument)
	if err == nil {
		err = files.Save(path, raw, files.Observed(current), files.DefaultOptions())
	}
	if err != nil {
		logf("estado Launcher residente: %v", err)
	}
}

// background hands the status file to a writer, so that a slow disk neither
// stalls the loop nor eats the shutdown budget.
func (r *resident) background(write func([]byte)) (stop func()) {
	writer := launcher.NewWriter(write)
	r.save = writer.Put
	return func() {
		deadline := time.Now().Add(launcher.WriterClose)
		if total := r.worker.deadline.Load(); total != nil {
			deadline = *total
		}
		if !writer.Close(deadline) {
			r.worker.failed = errors.New("estado final del Launcher sin escribir al agotarse el plazo")
			logf("%v", r.worker.failed)
		}
	}
}

// The Run entry is not revoked on shutdown: it must survive until next logon.
func (r *resident) shutdown() {
	r.clearShortcuts()
	if r.chain != nil {
		r.finish()
	}
	for _, profile := range r.document.Profiles {
		if profile.EffectivePolicy().Exit == launcher.CloseStarted {
			if err := r.worker.processes.CloseProfile(profile.ID); err != nil {
				logf("cerrar aplicaciones de %s: %v", profile.ID, err)
			}
		}
	}
	r.status.UpdatedMs = 0
	r.writeStatus()
}
