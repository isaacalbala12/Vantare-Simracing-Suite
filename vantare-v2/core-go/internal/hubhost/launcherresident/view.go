// Package launcherresident es la parte del Lanzador que habla con el residente:
// proyecta su estado sin rutas ni argumentos y le encola órdenes atadas a la
// instancia, la cuenta y la revisión que el usuario vio. Nunca abre ni cierra
// procesos.
package launcherresident

import (
	"errors"
	"math"
	"os"
	"reflect"
	"slices"
	"strconv"
	"time"

	"vantare/core/internal/hubhost"
	"vantare/core/internal/hubhost/launcher"
	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/hubhost/shortcuts"
	"vantare/core/internal/ipc"
	"vantare/core/internal/ipc/files"
	engine "vantare/core/internal/launcher"
)

const checkEvery = 500 * time.Millisecond

var actionLabels = map[ipc.LauncherAction]string{
	ipc.LauncherActionTrust: "Confiar y lanzar", ipc.LauncherActionReuse: "Reutilizar",
	ipc.LauncherActionRestart: "Reiniciar", ipc.LauncherActionCancel: "Cancelar",
	ipc.LauncherActionStop: "Parar", ipc.LauncherActionContinue: "Continuar",
	ipc.LauncherActionLeave: "Dejar abiertas", ipc.LauncherActionCloseStarted: "Cerrar solo las iniciadas",
}

type choice struct {
	ID    ipc.LauncherAction `json:"id"`
	Label string             `json:"label"`
}

// reviewState dice si la pregunta se puede revisar; el motivo de un bloqueo
// viaja cerrado y nunca la ruta.
type reviewState string

const (
	reviewAvailable          reviewState = "available"
	reviewUnavailable        reviewState = "unavailable"
	reviewTooLong            reviewState = "too-long"
	reviewBlockedLookalike   reviewState = "blocked-lookalike"
	reviewBlockedUnusualPath reviewState = "blocked-unusual-path"
)

type question struct {
	// ID decimal: JavaScript no alcanza todo u64.
	ID      string      `json:"id"`
	Kind    string      `json:"kind"`
	Actions []choice    `json:"actions"`
	Review  reviewState `json:"review"`
}

type activeRun struct {
	Run               ipc.RunID             `json:"run"`
	Revision          string                `json:"revision"`
	AccountGeneration ipc.AccountGeneration `json:"accountGeneration"`
}

type scopedQuestion struct {
	Decision          string                `json:"decision"`
	Run               ipc.RunID             `json:"run"`
	Revision          string                `json:"revision"`
	AccountGeneration ipc.AccountGeneration `json:"accountGeneration"`
}

type runResults struct {
	Run               ipc.RunID             `json:"run"`
	Profile           string                `json:"profile"`
	Revision          string                `json:"revision"`
	AccountGeneration ipc.AccountGeneration `json:"accountGeneration"`
	Mode              ipc.RunMode           `json:"mode"`
	Outcome           *ipc.ChainOutcome     `json:"outcome"`
	RetryFailed       bool                  `json:"retryFailed"`
	Steps             []ipc.StepResult      `json:"steps"`
}

// results: unsupported, unknown o known con value.
type results struct {
	Kind  string      `json:"kind"`
	Value *runResults `json:"value,omitempty"`
}

type execution struct {
	Instance              ipc.ResidentInstance `json:"instance"`
	RevisionCheckedLaunch bool                 `json:"revisionCheckedLaunch"`
	CheckedAnswer         bool                 `json:"checkedAnswer"`
	CheckedControl        bool                 `json:"checkedControl"`
	Results               results              `json:"results"`
	Active                *activeRun           `json:"active"`
	Question              *scopedQuestion      `json:"question"`
	FirstRetainedSeq      ipc.RunID            `json:"firstRetainedSeq"`
	Events                []ipc.ExecutionEvent `json:"events"`
}

type profileOwnership struct {
	Profile   string `json:"profile"`
	OwnedLive bool   `json:"ownedLive"`
}

// ownership: unsupported, unknown o known con el resto.
type ownership struct {
	Kind              string                `json:"kind"`
	Instance          ipc.ResidentInstance  `json:"instance,omitempty" strict:"default"`
	AccountGeneration ipc.AccountGeneration `json:"accountGeneration,omitempty" strict:"default"`
	Revision          string                `json:"revision,omitempty" strict:"default"`
	Profiles          *[]profileOwnership   `json:"profiles,omitempty"`
}

var (
	unsupportedOwnership = ownership{Kind: "unsupported"}
	unknownOwnership     = ownership{Kind: "unknown"}
)

// View es ResidentView.
type View struct {
	Execution     *execution          `json:"execution"`
	Ownership     ownership           `json:"ownership"`
	Protected     bool                `json:"protected"`
	Online        bool                `json:"online"`
	Running       bool                `json:"running"`
	Error         bool                `json:"error"`
	Decision      *question           `json:"decision"`
	ReviewOutcome *reviewOutcome      `json:"reviewOutcome"`
	Registrations []shortcuts.Profile `json:"registrations"`
}

type valueOf[T any] struct {
	Value T `json:"value"`
}

func emptyView() View {
	return View{Ownership: unknownOwnership, Registrations: []shortcuts.Profile{}}
}

func projectQuestion(decision *ipc.Decision) *question {
	if decision == nil || len(decision.Actions) == 0 || len(decision.Actions) > len(actionLabels) {
		return nil
	}
	choices := make([]choice, len(decision.Actions))
	for i, action := range decision.Actions {
		if slices.Contains(decision.Actions[:i], action) {
			return nil
		}
		choices[i] = choice{action, actionLabels[action]}
	}
	has := func(a ...ipc.LauncherAction) bool {
		return slices.ContainsFunc(a, func(a ipc.LauncherAction) bool { return slices.Contains(decision.Actions, a) })
	}
	kind := "generic"
	switch {
	case has(ipc.LauncherActionTrust):
		kind = "authorization"
	case has(ipc.LauncherActionReuse, ipc.LauncherActionRestart):
		kind = "alreadyRunning"
	case has(ipc.LauncherActionStop, ipc.LauncherActionContinue):
		kind = "failure"
	case has(ipc.LauncherActionLeave, ipc.LauncherActionCloseStarted):
		kind = "closing"
	}
	return &question{strconv.FormatUint(decision.ID, 10), kind, choices, reviewUnavailable}
}

func projectExecution(e *ipc.ExecutionStatus) *execution {
	if e == nil {
		return nil
	}
	has := func(c ipc.Capability) bool { return slices.Contains(e.Capabilities, c) }
	out := &execution{
		Instance: e.Instance, RevisionCheckedLaunch: has(ipc.CapabilityRevisionCheckedLaunch),
		CheckedAnswer: has(ipc.CapabilityCheckedAnswer), CheckedControl: has(ipc.CapabilityCheckedControl),
		Results: results{Kind: "unsupported"}, FirstRetainedSeq: e.FirstRetainedSeq,
		Events: append([]ipc.ExecutionEvent{}, e.Events...),
	}
	if has(ipc.CapabilityStepResultsRetry) {
		out.Results.Kind = "unknown"
		if r := e.Results; r != nil {
			out.Results = results{"known", &runResults{r.Run, r.Profile, r.Revision, r.Account, r.Mode, r.Outcome,
				r.RetryFailed, append([]ipc.StepResult{}, r.Steps...)}}
		}
	}
	if a := e.Active; a != nil {
		out.Active = &activeRun{a.Run, a.Revision, a.Account}
	}
	if q := e.Question; q != nil {
		out.Question = &scopedQuestion{q.Decision, q.Run, q.Revision, q.Account}
	}
	return out
}

// projectOwnership exige autoridad vigente: un permiso antiguo no la renueva.
func projectOwnership(e *ipc.ExecutionStatus, account *ipc.AccountObservation, now uint64) ownership {
	switch {
	case e == nil || !slices.Contains(e.Capabilities, ipc.CapabilityLiveProfileOwnership):
		return unsupportedOwnership
	case account == nil || !account.Policy.PermitsLaunch(now) || e.Ownership == nil || e.Ownership.Kind != ipc.OwnershipKnown:
		return unknownOwnership
	}
	profiles := []profileOwnership{}
	for _, p := range e.Ownership.Profiles {
		profiles = append(profiles, profileOwnership{p.Profile, p.OwnedLive})
	}
	return ownership{"known", e.Instance, account.Generation, e.Ownership.Revision, &profiles}
}

// cache guarda solo la proyección pública de los atajos, nunca el documento.
type cache struct {
	seen      bool
	exists    bool
	modified  time.Time
	size      int64
	protected bool
	revision  string
	profiles  []shortcuts.Profile
}

func (c *cache) read(path string) (bool, []shortcuts.Profile) {
	info, err := os.Stat(path)
	exists := err == nil
	if !exists && !errors.Is(err, os.ErrNotExist) {
		return true, []shortcuts.Profile{}
	}
	var modified time.Time
	var size int64
	if exists {
		modified, size = info.ModTime(), info.Size()
	}
	if !c.seen || c.exists != exists || !c.modified.Equal(modified) || c.size != size {
		*c = cache{seen: true, exists: exists, modified: modified, size: size, profiles: []shortcuts.Profile{}}
		c.load(path)
	}
	return c.protected, slices.Clone(c.profiles)
}

func (c *cache) load(path string) {
	data, err := files.ReadOptional(path, files.MaxDocument)
	if err != nil {
		c.protected = true
		return
	}
	if data == nil {
		return
	}
	document, err := engine.DocumentFromBytes(data)
	if err != nil {
		c.protected = true
		return
	}
	c.revision = launcher.Revision(data)
	c.profiles = shortcuts.Project(document, nil).Profiles
	if !fitsFrame(c.profiles) {
		c.protected, c.profiles = true, []shortcuts.Profile{}
	}
}

// fitsFrame reserva, una vez por documento, sitio para la mayor pregunta.
func fitsFrame(profiles []shortcuts.Profile) bool {
	view := emptyView()
	view.Registrations = profiles
	view.Decision = &question{ID: strconv.FormatUint(math.MaxUint64, 10), Kind: "alreadyRunning", Review: reviewUnavailable}
	for action, label := range actionLabels {
		view.Decision.Actions = append(view.Decision.Actions, choice{action, label})
	}
	message, err := module.Response(math.MaxUint32, "launcher.resident.get", valueOf[View]{view})
	return err == nil && len(message) <= hubhost.Limit-16<<10
}

// state observa al residente.
type state struct {
	path     string
	wall     func() uint64 // reloj de permisos y frescura
	document cache
	review   review
	last     time.Time
	observed *View
}

// view es la observación en el instante now.
func (s *state) view(account *ipc.AccountObservation, now time.Time) View {
	view := emptyView()
	if !localOrRelative(s.path) {
		view.Protected = true
		return view
	}
	wall := s.wall()
	status := shortcuts.ReadStatus(s.path, time.UnixMilli(int64(wall)))
	var extension *ipc.ExecutionStatus
	if status != nil {
		extension = status.Extension
		view.Online, view.Running, view.Error = true, status.Running, status.Error != nil
		view.Execution, view.Decision = projectExecution(extension), projectQuestion(status.Decision)
	}
	protected, registrations := s.document.read(s.path)
	for i := range registrations {
		r := &registrations[i]
		r.State = shortcuts.State(r.ID, r.Hotkey, status)
	}
	view.Protected, view.Registrations = protected, registrations
	if q := view.Decision; q != nil && q.Kind == "authorization" && account != nil && status.Running &&
		account.Policy.PermitsLaunch(wall) && extension != nil && slices.Contains(extension.Capabilities, ipc.CapabilityCheckedAnswer) &&
		extension.Question != nil && extension.Question.Decision == q.ID && extension.Question.Account == account.Generation {
		q.Review = reviewable(status.Decision.Message)
	}
	view.ReviewOutcome = s.review.current(status, account, now)
	view.Ownership = projectOwnership(extension, account, wall)
	if protected || view.Error && !status.Notice || view.Ownership.Kind == "known" && view.Ownership.Revision != s.document.revision {
		view.Ownership = unknownOwnership
	}
	return view
}

func reviewable(message string) reviewState {
	pages, err := ipc.ReviewPages(message)
	var blocked ipc.ReviewBlocked
	switch {
	case errors.As(err, &blocked):
		if blocked.Reason == ipc.BlockedReasonLookalike {
			return reviewBlockedLookalike
		}
		return reviewBlockedUnusualPath
	case errors.Is(err, ipc.ErrReviewTooLong):
		return reviewTooLong
	case err == nil && ipc.CanTrust(pages):
		return reviewAvailable
	}
	return reviewUnavailable
}

// observe es la vista que se manda al suscribirse.
func (s *state) observe(account *ipc.AccountObservation, now time.Time) View {
	view := s.view(account, now)
	s.last, s.observed = now, &view
	return view
}

// changed es la vista nueva, o nil.
func (s *state) changed(account *ipc.AccountObservation, now time.Time) *View {
	if !s.last.IsZero() && now.Sub(s.last) < checkEvery {
		return nil
	}
	s.last = now
	view := s.view(account, now)
	if s.observed != nil && reflect.DeepEqual(*s.observed, view) {
		return nil
	}
	s.observed = &view
	return &view
}

func (s *state) reset() { s.last, s.observed = time.Time{}, nil }
