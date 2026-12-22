package launcherresident

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"vantare/core/internal/hubhost/launcher"
	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/hubhost/shortcuts"
	"vantare/core/internal/ipc"
	engine "vantare/core/internal/launcher"
)

type reason[T any] struct {
	Reason T `json:"reason"`
}

func rejectedAnswer(r ipc.AnswerRejection) *module.Error {
	return &module.Error{Kind: "residentAnswerRejected", Data: reason[ipc.AnswerRejection]{r}}
}

func rejectedOrder(r ipc.OrderRejection) *module.Error {
	return &module.Error{Kind: "residentControlRejected", Data: reason[ipc.OrderRejection]{r}}
}

func rejectedRemoval(r ipc.RemovalRejection) *module.Error {
	return &module.Error{Kind: "residentRemovalRejected", Data: reason[ipc.RemovalRejection]{r}}
}

// AnswerTarget es la respuesta a la pregunta exacta que se vio.
type AnswerTarget struct {
	Instance          string             `json:"instance"`
	AccountGeneration string             `json:"accountGeneration"`
	Run               string             `json:"run"`
	Revision          string             `json:"revision"`
	Decision          string             `json:"decision"`
	Action            ipc.LauncherAction `json:"action"`
}

// CancelTarget es la cadena activa que se quiere parar.
type CancelTarget struct {
	Instance          string `json:"instance"`
	AccountGeneration string `json:"accountGeneration"`
	Run               string `json:"run"`
	Revision          string `json:"revision"`
}

// ProfileTarget es un perfil en una revisión: ensayo y borrado.
type ProfileTarget struct {
	Instance          string `json:"instance"`
	AccountGeneration string `json:"accountGeneration"`
	Profile           string `json:"profile"`
	Revision          string `json:"revision"`
}

// RetryTarget repite una cadena terminada; los índices los pone el residente.
type RetryTarget struct {
	Instance          string         `json:"instance"`
	AccountGeneration string         `json:"accountGeneration"`
	Run               string         `json:"run"`
	Profile           string         `json:"profile"`
	Revision          string         `json:"revision"`
	Scope             ipc.RetryScope `json:"scope"`
}

func localOrRelative(path string) bool {
	return !filepath.IsAbs(path) || engine.IsLocalPath(path)
}

func revisionOf(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func hex64(text string) bool { return len(text) == 64 && strings.Trim(text, "0123456789abcdef") == "" }

func parseInstance(text string) (ipc.ResidentInstance, error) {
	if !hex64(text) {
		return "", module.ErrDenied
	}
	return ipc.ResidentInstance(text), nil
}

func parseAccount(text string) (ipc.AccountGeneration, error) {
	if !hex64(text) {
		return "", module.ErrDenied
	}
	return ipc.AccountGeneration(text), nil
}

func parseRun(text string) (ipc.RunID, error) {
	n, err := strconv.ParseUint(text, 10, 64)
	if err != nil || n == 0 || strconv.FormatUint(n, 10) != text {
		return 0, module.ErrDenied
	}
	return ipc.RunID(n), nil
}

// enqueue pone la orden con un identificador nuevo.
func (s *state) enqueue(build func(ipc.RequestID) ipc.LauncherRequest) (launcher.Queued, error) {
	id, err := launcher.NewRequestID()
	if err != nil {
		return launcher.Queued{}, err
	}
	if err := launcher.Enqueue(s.path, build(id)); err != nil {
		return launcher.Queued{}, err
	}
	return launcher.Queued{Kind: "queued", Request: id}, nil
}

func (s *state) status() *ipc.LauncherStatus {
	return shortcuts.ReadStatus(s.path, time.UnixMilli(int64(s.wall())))
}

type scope struct {
	instance ipc.ResidentInstance
	question ipc.QuestionScope
	decision *ipc.Decision
}

// checkedTarget comprueba que la pregunta viva es exactamente la del destino.
func (s *state) checkedTarget(target *AnswerTarget) (scope, error) {
	status := s.status()
	if status == nil {
		return scope{}, module.ErrCoreUnavailable
	}
	if !status.Running {
		return scope{}, rejectedAnswer(ipc.AnswerRejectionWrongRun)
	}
	e := status.Extension
	if e == nil || !slices.Contains(e.Capabilities, ipc.CapabilityCheckedAnswer) {
		return scope{}, module.ErrUnsupported
	}
	instance, err := parseInstance(target.Instance)
	if err != nil {
		return scope{}, err
	}
	if e.Instance != instance {
		return scope{}, rejectedAnswer(ipc.AnswerRejectionWrongInstance)
	}
	if e.Question == nil {
		return scope{}, rejectedAnswer(ipc.AnswerRejectionUnscopedRun)
	}
	run, err := parseRun(target.Run)
	switch {
	case err != nil:
		return scope{}, err
	case e.Question.Run != run:
		return scope{}, rejectedAnswer(ipc.AnswerRejectionWrongRun)
	case e.Question.Revision != target.Revision:
		return scope{}, rejectedAnswer(ipc.AnswerRejectionRevisionMismatch)
	}
	q := status.Decision
	if q == nil || strconv.FormatUint(q.ID, 10) != target.Decision || e.Question.Decision != target.Decision {
		return scope{}, rejectedAnswer(ipc.AnswerRejectionStaleQuestion)
	}
	if !slices.Contains(q.Actions, target.Action) {
		return scope{}, rejectedAnswer(ipc.AnswerRejectionInvalidAction)
	}
	return scope{instance, *e.Question, q}, nil
}

// scoped comprueba además que la cuenta actual es la de la pregunta.
func (s *state) scoped(observation *ipc.AccountObservation, target *AnswerTarget) (scope, error) {
	if !localOrRelative(s.path) {
		return scope{}, module.ErrDenied
	}
	if observation == nil {
		return scope{}, module.ErrCoreUnavailable
	}
	account, err := parseAccount(target.AccountGeneration)
	if err != nil {
		return scope{}, err
	}
	if observation.Generation != account {
		return scope{}, rejectedAnswer(ipc.AnswerRejectionAccountChanged)
	}
	found, err := s.checkedTarget(target)
	if err == nil && found.question.Account != account {
		err = rejectedAnswer(ipc.AnswerRejectionAccountChanged)
	}
	return found, err
}

func (s *state) writeAnswer(found scope, action ipc.LauncherAction, proof *ipc.ReviewProof) (launcher.Queued, error) {
	return s.enqueue(func(id ipc.RequestID) ipc.LauncherRequest {
		q := found.question
		return ipc.LauncherRequest{AnswerChecked: &ipc.AnswerChecked{Request: id, Instance: found.instance,
			Account: q.Account, Run: q.Run, Revision: q.Revision, Decision: q.Decision, Action: action, Review: proof}}
	})
}

// answer responde a una pregunta. Confiar solo entra por la revisión.
func (s *state) answer(observation *ipc.AccountObservation, target *AnswerTarget) (launcher.Queued, error) {
	if target.Action == ipc.LauncherActionTrust {
		return launcher.Queued{}, rejectedAnswer(ipc.AnswerRejectionTrustRequiresEditor)
	}
	found, err := s.scoped(observation, target)
	if err != nil {
		return launcher.Queued{}, err
	}
	if !ipc.PermitsAnswer(observation.Policy, target.Action, s.wall()) {
		return launcher.Queued{}, rejectedAnswer(ipc.AnswerRejectionDenied)
	}
	return s.writeAnswer(found, target.Action, nil)
}

// control comprueba la capacidad y la instancia antes que la cuenta: sin ellas
// la orden no está soportada.
func (s *state) control(instance string, capability ipc.Capability) (*ipc.LauncherStatus, ipc.ResidentInstance, error) {
	if !localOrRelative(s.path) {
		return nil, "", module.ErrDenied
	}
	status := s.status()
	if status == nil || status.Extension == nil || !slices.Contains(status.Extension.Capabilities, capability) {
		return nil, "", module.ErrUnsupported
	}
	parsed, err := parseInstance(instance)
	if err != nil {
		return nil, "", err
	}
	if status.Extension.Instance != parsed {
		return nil, "", rejectedOrder(ipc.OrderRejectionWrongInstance)
	}
	return status, parsed, nil
}

func current(observation *ipc.AccountObservation, captured string) (ipc.AccountGeneration, error) {
	if observation == nil {
		return "", module.ErrCoreUnavailable
	}
	account, err := parseAccount(captured)
	if err == nil && observation.Generation != account {
		err = rejectedOrder(ipc.OrderRejectionAccountChanged)
	}
	return account, err
}

// cancel para la cadena activa sin releer el documento, que pudo cambiar.
func (s *state) cancel(observation *ipc.AccountObservation, target *CancelTarget) (launcher.Queued, error) {
	var none launcher.Queued
	status, instance, err := s.control(target.Instance, ipc.CapabilityCheckedControl)
	if err != nil {
		return none, err
	}
	account, err := current(observation, target.AccountGeneration)
	if err != nil {
		return none, err
	}
	if !status.Running {
		return none, rejectedOrder(ipc.OrderRejectionWrongRun)
	}
	active := status.Extension.Active
	if active == nil {
		return none, rejectedOrder(ipc.OrderRejectionUnscopedRun)
	}
	run, err := parseRun(target.Run)
	switch {
	case err != nil:
		return none, err
	case active.Run != run:
		return none, rejectedOrder(ipc.OrderRejectionWrongRun)
	case active.Account != account:
		return none, rejectedOrder(ipc.OrderRejectionAccountChanged)
	case active.Revision != target.Revision:
		return none, rejectedOrder(ipc.OrderRejectionRevisionMismatch)
	case !ipc.PermitsAnswer(observation.Policy, ipc.LauncherActionCancel, s.wall()):
		return none, rejectedOrder(ipc.OrderRejectionDenied)
	}
	return s.enqueue(func(id ipc.RequestID) ipc.LauncherRequest {
		return ipc.LauncherRequest{CancelChecked: &ipc.CancelChecked{Request: id, Instance: instance, Account: account,
			Run: run, Revision: active.Revision}}
	})
}

// profileAt lee el perfil en la revisión mostrada; nil si no está.
func (s *state) profileAt(id, revision string) (*engine.Profile, error) {
	data, document, err := launcher.Open(s.path)
	switch {
	case err != nil:
		return nil, err
	case data == nil:
		return nil, module.ErrProtected
	case revisionOf(data) != revision:
		return nil, launcher.Conflict(launcher.Read(s.path, time.UnixMilli(int64(s.wall()))))
	}
	for i := range document.Profiles {
		if document.Profiles[i].ID == id {
			return &document.Profiles[i], nil
		}
	}
	return nil, nil
}

func validProfileID(id string) bool {
	return id != "" && len(id) <= ipc.IDLimit && !strings.ContainsRune(id, 0)
}

func (s *state) rehearse(observation *ipc.AccountObservation, target *ProfileTarget) (launcher.Queued, error) {
	var none launcher.Queued
	status, instance, err := s.control(target.Instance, ipc.CapabilityCheckedControl)
	if err != nil {
		return none, err
	}
	account, err := current(observation, target.AccountGeneration)
	if err != nil {
		return none, err
	}
	switch {
	case !observation.Policy.PermitsLaunch(s.wall()):
		return none, rejectedOrder(ipc.OrderRejectionDenied)
	case status.Running:
		return none, rejectedOrder(ipc.OrderRejectionBusy)
	case !validProfileID(target.Profile):
		return none, module.ErrDenied
	}
	profile, err := s.profileAt(target.Profile, target.Revision)
	switch {
	case err != nil:
		return none, err
	case profile == nil:
		return none, rejectedOrder(ipc.OrderRejectionDocumentUnavailable)
	case !slices.ContainsFunc(profile.Steps, func(step engine.Step) bool { return step.AppID != "lmu" }):
		// El ensayo no abre el juego.
		return none, rejectedOrder(ipc.OrderRejectionNoSteps)
	}
	return s.enqueue(func(id ipc.RequestID) ipc.LauncherRequest {
		return ipc.LauncherRequest{RehearseChecked: &ipc.RehearseChecked{Request: id, Instance: instance, Account: account,
			Profile: target.Profile, Revision: target.Revision}}
	})
}

// retained: el final de run sigue en el registro y no empezó otra cadena.
func retained(e *ipc.ExecutionStatus, run ipc.RunID, outcome ipc.ChainOutcome) bool {
	finished := false
	for _, event := range e.Events {
		if started, ok := startedRun(&event.Kind); ok && started > run {
			return false
		}
		finished = finished || event.Kind.Kind == ipc.EventKindFinished && event.Kind.Run == run && event.Kind.FinishedOutcome == outcome
	}
	return finished
}

// startedRun es la cadena que un evento anuncia.
func startedRun(event *ipc.EventKind) (ipc.RunID, bool) {
	switch {
	case event.Kind == ipc.EventKindStarted:
		return event.Run, true
	case event.Kind == ipc.EventKindReceived && event.ReceivedReceipt.Kind == ipc.LaunchReceiptAccepted:
		return event.ReceivedReceipt.Run, true
	case event.Kind == ipc.EventKindOrderReceived && event.OrderReceivedReceipt.Kind == ipc.OrderReceiptAccepted:
		return event.OrderReceivedReceipt.Run, true
	}
	return 0, false
}

func (s *state) retry(observation *ipc.AccountObservation, target *RetryTarget) (launcher.Queued, error) {
	var none launcher.Queued
	status, instance, err := s.control(target.Instance, ipc.CapabilityStepResultsRetry)
	if err != nil {
		return none, err
	}
	account, err := current(observation, target.AccountGeneration)
	if err != nil {
		return none, err
	}
	if !observation.Policy.PermitsLaunch(s.wall()) {
		return none, rejectedOrder(ipc.OrderRejectionDenied)
	}
	if status.Running {
		return none, rejectedOrder(ipc.OrderRejectionBusy)
	}
	summary := status.Extension.Results
	if summary == nil {
		return none, rejectedOrder(ipc.OrderRejectionUnknownRun)
	}
	run, err := parseRun(target.Run)
	switch {
	case err != nil:
		return none, err
	case summary.Run != run || summary.Profile != target.Profile || summary.Outcome == nil ||
		!retained(status.Extension, run, *summary.Outcome):
		return none, rejectedOrder(ipc.OrderRejectionUnknownRun)
	case summary.Account != account:
		return none, rejectedOrder(ipc.OrderRejectionAccountChanged)
	case summary.Revision != target.Revision:
		return none, rejectedOrder(ipc.OrderRejectionRevisionMismatch)
	}
	profile, err := s.profileAt(target.Profile, target.Revision)
	switch {
	case err != nil:
		return none, err
	case profile == nil || len(profile.Steps) == 0:
		return none, rejectedOrder(ipc.OrderRejectionDocumentUnavailable)
	case target.Scope == ipc.RetryScopeFailed && !summary.RetryFailed:
		return none, rejectedOrder(ipc.OrderRejectionNoFailedSteps)
	}
	return s.enqueue(func(id ipc.RequestID) ipc.LauncherRequest {
		return ipc.LauncherRequest{RetryChecked: &ipc.RetryChecked{Request: id, Instance: instance, Account: account,
			Run: run, Profile: target.Profile, Revision: target.Revision, Scope: target.Scope}}
	})
}

// remove pide al residente, dueño de los procesos, que borre el perfil.
func (s *state) remove(observation *ipc.AccountObservation, target *ProfileTarget) (launcher.Queued, error) {
	var none launcher.Queued
	closed := func(err error) error {
		switch {
		case isOrder(err, ipc.OrderRejectionWrongInstance):
			return rejectedRemoval(ipc.RemovalRejectionWrongInstance)
		case isOrder(err, ipc.OrderRejectionAccountChanged):
			return rejectedRemoval(ipc.RemovalRejectionAccountChanged)
		}
		return err
	}
	status, instance, err := s.control(target.Instance, ipc.CapabilityLiveProfileOwnership)
	if err != nil {
		return none, closed(err)
	}
	account, err := current(observation, target.AccountGeneration)
	if err != nil {
		return none, closed(err)
	}
	if !observation.Policy.PermitsLaunch(s.wall()) {
		return none, rejectedRemoval(ipc.RemovalRejectionDenied)
	}
	if status.Running {
		return none, rejectedRemoval(ipc.RemovalRejectionBusy)
	}
	owned := status.Extension.Ownership
	if owned == nil || owned.Kind != ipc.OwnershipKnown {
		return none, rejectedRemoval(ipc.RemovalRejectionOwnershipUnknown)
	}
	if owned.Revision != target.Revision {
		return none, rejectedRemoval(ipc.RemovalRejectionRevisionMismatch)
	}
	i := slices.IndexFunc(owned.Profiles, func(p ipc.ProfileOwnership) bool { return p.Profile == target.Profile })
	switch {
	case i < 0:
		return none, rejectedRemoval(ipc.RemovalRejectionDocumentUnavailable)
	case owned.Profiles[i].OwnedLive:
		return none, rejectedRemoval(ipc.RemovalRejectionOwnedLive)
	}
	profile, err := s.profileAt(target.Profile, target.Revision)
	switch {
	case err != nil:
		return none, err
	case profile == nil:
		return none, rejectedRemoval(ipc.RemovalRejectionDocumentUnavailable)
	}
	return s.enqueue(func(id ipc.RequestID) ipc.LauncherRequest {
		return ipc.LauncherRequest{RemoveProfileChecked: &ipc.RemoveProfileChecked{Request: id, Instance: instance,
			Account: account, Profile: target.Profile, Revision: target.Revision}}
	})
}

func isOrder(err error, r ipc.OrderRejection) bool {
	var failure *module.Error
	return errors.As(err, &failure) && failure.Data == any(reason[ipc.OrderRejection]{r})
}
