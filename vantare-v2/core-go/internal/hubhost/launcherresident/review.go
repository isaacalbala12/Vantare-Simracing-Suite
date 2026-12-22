package launcherresident

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"time"

	"vantare/core/internal/hubhost/launcher"
	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/ipc"
)

const (
	ticketLifetime = 180 * time.Second
	receiptTimeout = 5 * time.Second
)

// ReviewTarget es la pregunta que se quiere revisar.
type ReviewTarget struct {
	Instance          string `json:"instance"`
	AccountGeneration string `json:"accountGeneration"`
	Run               string `json:"run"`
	Revision          string `json:"revision"`
	Decision          string `json:"decision"`
}

func (t ReviewTarget) answer(action ipc.LauncherAction) *AnswerTarget {
	return &AnswerTarget{t.Instance, t.AccountGeneration, t.Run, t.Revision, t.Decision, action}
}

type ticketReply struct {
	Ticket string `json:"ticket"`
}

// reviewContent es el texto privado: solo para el proceso principal.
type reviewContent struct {
	Pages []string `json:"pages"`
}

// reviewChoice es "trust" o "cancel".
type reviewChoice string

const (
	chooseTrust  reviewChoice = "trust"
	chooseCancel reviewChoice = "cancel"
)

func (c *reviewChoice) UnmarshalJSON(data []byte) error {
	var text string
	if err := json.Unmarshal(data, &text); err != nil {
		return err
	}
	if v := reviewChoice(text); v == chooseTrust || v == chooseCancel {
		*c = v
		return nil
	}
	return fmt.Errorf("launcher: unknown review choice %q", text)
}

type reviewDecision struct {
	Ticket   string       `json:"ticket"`
	Decision reviewChoice `json:"decision"`
	// IssuedMs lo pone el proceso principal al confirmar el usuario.
	IssuedMs *uint64 `json:"issuedMs,omitempty"`
}

// reviewFailure es changed, expired o unavailable; "" es éxito.
type reviewFailure string

const (
	failureChanged     reviewFailure = "changed"
	failureExpired     reviewFailure = "expired"
	failureUnavailable reviewFailure = "unavailable"
)

const (
	stateTrusted  = "trusted"
	stateDeclined = "declined"
)

type reviewOutcome struct {
	Question string `json:"question"`
	State    string `json:"state"`
}

// changedRejections son los rechazos que significan que la pregunta ya es otra.
var changedRejections = []ipc.AnswerRejection{
	ipc.AnswerRejectionWrongInstance, ipc.AnswerRejectionWrongRun, ipc.AnswerRejectionAccountChanged,
	ipc.AnswerRejectionRevisionMismatch, ipc.AnswerRejectionUnscopedRun, ipc.AnswerRejectionStaleQuestion,
	ipc.AnswerRejectionInvalidAction,
}

func failureOf(err error) reviewFailure {
	var failure *module.Error
	if errors.As(err, &failure) {
		if r, ok := failure.Data.(reason[ipc.AnswerRejection]); ok && slices.Contains(changedRejections, r.Reason) {
			return failureChanged
		}
	}
	return failureUnavailable
}

type ticket struct {
	id     string
	target ReviewTarget
	digest string
	opened time.Time // cero: aún no se enseñó
}

func (t *ticket) expired(now time.Time) bool {
	return !t.opened.IsZero() && now.Sub(t.opened) >= ticketLifetime
}

// outcome es el final de una revisión ya consumida: una orden en cola o un fallo.
type outcome struct {
	target    ReviewTarget
	failure   reviewFailure
	request   ipc.RequestID
	choice    reviewChoice
	submitted time.Time
}

// review admite un solo ticket vivo.
type review struct {
	ticket  *ticket
	outcome *outcome
}

type checkedReview struct {
	scope scope
	pages []string
}

func digest(pages []string) string { return launcher.Revision(ipc.FramePages(pages)) }

// checkedReview comprueba la pregunta y que su contenido admite confianza.
func (s *state) checkedReview(observation *ipc.AccountObservation, target ReviewTarget) (checkedReview, error) {
	found, err := s.scoped(observation, target.answer(ipc.LauncherActionTrust))
	if err != nil {
		return checkedReview{}, err
	}
	pages, err := ipc.ReviewPages(found.decision.Message)
	if err != nil || !ipc.CanTrust(pages) {
		return checkedReview{}, rejectedAnswer(ipc.AnswerRejectionUnavailable)
	}
	return checkedReview{found, pages}, nil
}

func (s *state) permitsReview(observation *ipc.AccountObservation) error {
	if observation == nil {
		return module.ErrCoreUnavailable
	}
	if !ipc.PermitsReviewedTrust(observation.Policy, s.wall()) {
		return rejectedAnswer(ipc.AnswerRejectionDenied)
	}
	return nil
}

func (s *state) openReview(observation *ipc.AccountObservation, target ReviewTarget) (ticketReply, error) {
	checked, err := s.checkedReview(observation, target)
	if err == nil {
		err = s.permitsReview(observation)
	}
	if err != nil {
		return ticketReply{}, err
	}
	id, err := launcher.NewRequestID()
	if err != nil {
		return ticketReply{}, err
	}
	s.review = review{ticket: &ticket{id: string(id), target: target, digest: digest(checked.pages)}}
	return ticketReply{string(id)}, nil
}

func (s *state) check(t *ticket, observation *ipc.AccountObservation, now time.Time) (checkedReview, reviewFailure) {
	if t.expired(now) {
		return checkedReview{}, failureExpired
	}
	checked, err := s.checkedReview(observation, t.target)
	if err != nil {
		return checkedReview{}, failureOf(err)
	}
	if digest(checked.pages) != t.digest {
		return checkedReview{}, failureChanged
	}
	return checked, ""
}

// content entrega las páginas del ticket vivo; el plazo corre desde la primera vez.
func (s *state) content(observation *ipc.AccountObservation, id string, now time.Time) (reviewContent, reviewFailure) {
	t := s.review.ticket
	if t == nil || t.id != id {
		return reviewContent{}, failureUnavailable
	}
	checked, failure := s.check(t, observation, now)
	if failure != "" {
		return reviewContent{}, failure
	}
	if err := s.permitsReview(observation); err != nil {
		return reviewContent{}, failureOf(err)
	}
	if t.opened.IsZero() {
		t.opened = now
	}
	return reviewContent{checked.pages}, ""
}

// decide consume el ticket, salga como salga.
func (s *state) decide(observation *ipc.AccountObservation, input *reviewDecision, now time.Time) reviewFailure {
	t := s.review.ticket
	if t == nil || t.id != input.Ticket {
		return failureUnavailable
	}
	s.review.ticket = nil
	request, failure := s.submit(t, observation, input, now)
	s.review.outcome = &outcome{t.target, failure, request, input.Decision, now}
	return failure
}

func (s *state) submit(t *ticket, observation *ipc.AccountObservation, input *reviewDecision, now time.Time) (ipc.RequestID, reviewFailure) {
	if t.opened.IsZero() {
		return "", failureUnavailable
	}
	checked, failure := s.check(t, observation, now)
	if failure != "" {
		return "", failure
	}
	var queued launcher.Queued
	var err error
	if input.Decision == chooseTrust {
		if input.IssuedMs == nil {
			return "", failureUnavailable
		}
		if !ipc.AuthorizationCurrent(*input.IssuedMs, s.wall()) {
			return "", failureExpired
		}
		if err = s.permitsReview(observation); err == nil {
			queued, err = s.writeAnswer(checked.scope, ipc.LauncherActionTrust,
				&ipc.ReviewProof{PagesDigest: t.digest, IssuedMs: *input.IssuedMs})
		}
	} else {
		if input.IssuedMs != nil {
			return "", failureUnavailable
		}
		queued, err = s.answer(observation, t.target.answer(ipc.LauncherActionCancel))
	}
	if err != nil {
		return "", failureOf(err)
	}
	return queued.Request, ""
}

// matching es la ejecución del residente si sigue siendo la del destino.
func matching(status *ipc.LauncherStatus, account *ipc.AccountObservation, target ReviewTarget) *ipc.ExecutionStatus {
	if status == nil || status.Extension == nil || account == nil || !status.Running {
		return nil
	}
	e := status.Extension
	run, err := parseRun(target.Run)
	generation := string(account.Generation)
	if err != nil || string(e.Instance) != target.Instance || generation != target.AccountGeneration ||
		status.Decision != nil && strconv.FormatUint(status.Decision.ID, 10) != target.Decision {
		return nil
	}
	if q := e.Question; q != nil && (string(q.Account) != generation || q.Run != run || q.Revision != target.Revision) {
		return nil
	}
	for i := len(e.Events) - 1; i >= 0; i-- {
		if started, ok := startedRun(&e.Events[i].Kind); ok {
			if started == run {
				return e
			}
			return nil
		}
	}
	return nil
}

// state es "" mientras la orden sigue sin recibo y en plazo.
func (o *outcome) state(e *ipc.ExecutionStatus, now time.Time) string {
	if o.failure != "" {
		return string(o.failure)
	}
	run, _ := parseRun(o.target.Run) // ya validado al encolar
	for i := len(e.Events) - 1; i >= 0; i-- {
		event := &e.Events[i].Kind
		if event.Kind != ipc.EventKindOrderReceived || event.Request != o.request {
			continue
		}
		receipt := event.OrderReceivedReceipt
		switch {
		case receipt.Kind == ipc.OrderReceiptAccepted && receipt.Run == run:
			if o.choice == chooseTrust {
				return stateTrusted
			}
			return stateDeclined
		case slices.Contains([]ipc.OrderRejection{ipc.OrderRejectionStaleQuestion, ipc.OrderRejectionRevisionMismatch,
			ipc.OrderRejectionAccountChanged, ipc.OrderRejectionWrongRun, ipc.OrderRejectionWrongInstance}, receipt.Reason):
			return string(failureChanged)
		}
		return string(failureUnavailable)
	}
	if now.Sub(o.submitted) >= receiptTimeout {
		return string(failureUnavailable)
	}
	return ""
}

// current caduca el ticket que ya no vale y da el resultado visible.
func (r *review) current(status *ipc.LauncherStatus, account *ipc.AccountObservation, now time.Time) *reviewOutcome {
	if t := r.ticket; t != nil {
		var failure reviewFailure
		switch {
		case t.expired(now):
			failure = failureExpired
		case matching(status, account, t.target) == nil || status.Decision == nil:
			failure = failureChanged
		default:
			if pages, err := ipc.ReviewPages(status.Decision.Message); err != nil || digest(pages) != t.digest {
				failure = failureChanged
			}
		}
		if failure != "" {
			r.ticket, r.outcome = nil, &outcome{target: t.target, failure: failure}
		}
	}
	o := r.outcome
	if o == nil {
		return nil
	}
	e := matching(status, account, o.target)
	if e == nil {
		r.outcome = nil
		return nil
	}
	if state := o.state(e, now); state != "" {
		return &reviewOutcome{o.target.Decision, state}
	}
	return nil
}
