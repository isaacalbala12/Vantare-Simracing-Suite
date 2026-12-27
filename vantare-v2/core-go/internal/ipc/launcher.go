package ipc

import (
	"slices"

	"vantare/core/internal/jsonx"
)

type LauncherAction string

const (
	LauncherActionTrust        LauncherAction = "trust"
	LauncherActionReuse        LauncherAction = "reuse"
	LauncherActionRestart      LauncherAction = "restart"
	LauncherActionCancel       LauncherAction = "cancel"
	LauncherActionStop         LauncherAction = "stop"
	LauncherActionContinue     LauncherAction = "continue"
	LauncherActionLeave        LauncherAction = "leave"
	LauncherActionCloseStarted LauncherAction = "close-started"
)

func (LauncherAction) variants() []string {
	return []string{string(LauncherActionTrust), string(LauncherActionReuse), string(LauncherActionRestart), string(LauncherActionCancel), string(LauncherActionStop), string(LauncherActionContinue), string(LauncherActionLeave), string(LauncherActionCloseStarted)}
}
func (v *LauncherAction) UnmarshalJSON(data []byte) error { return strictJSON(data, v) }

type LauncherRequestLaunch struct {
	Profile string `json:"profile" required:"true"`
}

type LauncherRequestAnswer struct {
	Decision uint64         `json:"decision" required:"true"`
	Action   LauncherAction `json:"action" required:"true"`
}

type LauncherRequest struct {
	Launch               *LauncherRequestLaunch `json:"launch-v1"`
	LaunchChecked        *LaunchChecked         `json:"launch-v2"`
	CancelChecked        *CancelChecked         `json:"cancel-v1"`
	RehearseChecked      *RehearseChecked       `json:"rehearse-v1"`
	RemoveProfileChecked *RemoveProfileChecked  `json:"remove-profile-v1"`
	RetryChecked         *RetryChecked          `json:"retry-v1"`
	AnswerChecked        *AnswerChecked         `json:"answer-v3"`
	Answer               *LauncherRequestAnswer `json:"answer-v2"`
}

func (v LauncherRequest) MarshalJSON() ([]byte, error)     { return marshalExternal(v) }
func (v *LauncherRequest) UnmarshalJSON(data []byte) error { return decodeObject(data, v, false) }
func (LauncherRequest) externalEnum()                      {}

type Registration struct {
	Profile    string  `json:"profile" required:"true"`
	Hotkey     string  `json:"hotkey" required:"true"`
	Registered bool    `json:"registered" required:"true"`
	Error      *string `json:"error"`
}

type LauncherStatus struct {
	Version        uint32            `json:"version" required:"true"`
	UpdatedMs      uint64            `json:"updated_ms" required:"true"`
	Profiles       Vec[Registration] `json:"profiles" required:"true"`
	StartupProfile *string           `json:"startup_profile"`
	Error          *string           `json:"error"`
	Progress       string            `json:"progress" required:"true"`
	Running        bool              `json:"running" required:"true"`
	Decision       *Decision         `json:"decision"`
	Extension      *ExecutionStatus  `json:"extension,omitzero" tolerant:"strict"`
	// Notice: error es un lanzamiento que no salió; el resto del estado es fiable.
	Notice bool `json:"notice,omitzero"`
}

func (v *LauncherStatus) UnmarshalJSON(data []byte) error { return decodeObject(data, v, false) }

// LauncherStatusBytes escribe el estado; si la extensión no cabe, lo manda sin
// ella para que siga siendo legible.
func LauncherStatusBytes(status *LauncherStatus) ([]byte, error) {
	data, err := jsonx.Marshal(status)
	if err != nil || len(data) <= MaxStatusBytes || status.Extension == nil {
		return data, err
	}
	legacy := *status
	legacy.Extension = nil
	return jsonx.Marshal(legacy)
}

func orEmpty[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

func (v *Registration) UnmarshalJSON(data []byte) error { return decodeObject(data, v, false) }

func (v *Decision) UnmarshalJSON(data []byte) error { return decodeObject(data, v, false) }

type Decision struct {
	ID      uint64              `json:"id" required:"true"`
	Message string              `json:"message" required:"true"`
	Actions Vec[LauncherAction] `json:"actions" required:"true"`
}

type RequestID string

type LaunchChecked struct {
	Request  RequestID         `json:"request" required:"true"`
	Instance ResidentInstance  `json:"instance" required:"true"`
	Profile  string            `json:"profile" required:"true" checked:"profile"`
	Revision string            `json:"revision" required:"true" checked:"revision"`
	Account  AccountGeneration `json:"account" required:"true"`
}

func (v *LaunchChecked) UnmarshalJSON(data []byte) error { return strictJSON(data, v) }

type LaunchRejection string

const (
	LaunchRejectionBusy                 LaunchRejection = "busy"
	LaunchRejectionWrongInstance        LaunchRejection = "wrong-instance"
	LaunchRejectionRevisionMismatch     LaunchRejection = "revision-mismatch"
	LaunchRejectionDocumentUnavailable  LaunchRejection = "document-unavailable"
	LaunchRejectionAccountChanged       LaunchRejection = "account-changed"
	LaunchRejectionAuthorityUnavailable LaunchRejection = "authority-unavailable"
	LaunchRejectionDenied               LaunchRejection = "denied"
	LaunchRejectionStartFailed          LaunchRejection = "start-failed"
)

func (LaunchRejection) variants() []string {
	return []string{string(LaunchRejectionBusy), string(LaunchRejectionWrongInstance), string(LaunchRejectionRevisionMismatch), string(LaunchRejectionDocumentUnavailable), string(LaunchRejectionAccountChanged), string(LaunchRejectionAuthorityUnavailable), string(LaunchRejectionDenied), string(LaunchRejectionStartFailed)}
}

type LaunchReceipt struct {
	Kind   string          `wire:"kind"`
	Run    RunID           `wire:"run" required:"true"`
	Reason LaunchRejection `wire:"reason" required:"true"`
}

const (
	LaunchReceiptAccepted = "accepted"
	LaunchReceiptRejected = "rejected"
)

var launchReceiptFields = map[string][]string{
	LaunchReceiptAccepted: {"Run"},
	LaunchReceiptRejected: {"Reason"},
}

func (v LaunchReceipt) MarshalJSON() ([]byte, error)     { return marshalTagged(v) }
func (LaunchReceipt) variantFields() map[string][]string { return launchReceiptFields }
func (v *LaunchReceipt) UnmarshalJSON(data []byte) error { return strictJSON(data, v) }

type ResidentInstance string

type RunID uint64

type Capability string

const (
	CapabilityTypedTerminal         Capability = "typed-terminal"
	CapabilityRevisionCheckedLaunch Capability = "revision-checked-launch"
	CapabilityCheckedAnswer         Capability = "checked-answer"
	CapabilityCheckedControl        Capability = "checked-control"
	CapabilityStepResultsRetry      Capability = "step-results-retry"
	CapabilityLiveProfileOwnership  Capability = "live-profile-ownership"
	CapabilityUnknown               Capability = "unknown"
)

func (Capability) variants() []string {
	return []string{string(CapabilityTypedTerminal), string(CapabilityRevisionCheckedLaunch), string(CapabilityCheckedAnswer), string(CapabilityCheckedControl), string(CapabilityStepResultsRetry), string(CapabilityLiveProfileOwnership), string(CapabilityUnknown)}
}
func (Capability) fallback() string { return string(CapabilityUnknown) }

type ChainFailure string

const (
	ChainFailureStepFailed      ChainFailure = "step-failed"
	ChainFailureDecisionExpired ChainFailure = "decision-expired"
	ChainFailureCleanupFailed   ChainFailure = "cleanup-failed"
	ChainFailureWorkerPanicked  ChainFailure = "worker-panicked"
	ChainFailureInternal        ChainFailure = "internal"
)

func (ChainFailure) variants() []string {
	return []string{string(ChainFailureStepFailed), string(ChainFailureDecisionExpired), string(ChainFailureCleanupFailed), string(ChainFailureWorkerPanicked), string(ChainFailureInternal)}
}
func (v *ChainFailure) UnmarshalJSON(data []byte) error { return strictJSON(data, v) }

type CancelReason string

const (
	CancelReasonUser          CancelReason = "user"
	CancelReasonShutdown      CancelReason = "shutdown"
	CancelReasonTrustDeclined CancelReason = "trust-declined"
)

func (CancelReason) variants() []string {
	return []string{string(CancelReasonUser), string(CancelReasonShutdown), string(CancelReasonTrustDeclined)}
}
func (v *CancelReason) UnmarshalJSON(data []byte) error { return strictJSON(data, v) }

type ChainOutcome struct {
	Kind            string       `wire:"kind"`
	Reason          ChainFailure `wire:"reason" required:"true"`
	CancelledReason CancelReason `wire:"reason" required:"true"`
}

const (
	ChainOutcomeCompleted = "completed"
	ChainOutcomeFailed    = "failed"
	ChainOutcomeCancelled = "cancelled"
)

var chainOutcomeFields = map[string][]string{
	ChainOutcomeCompleted: nil,
	ChainOutcomeFailed:    {"Reason"},
	ChainOutcomeCancelled: {"CancelledReason"},
}

func (v ChainOutcome) MarshalJSON() ([]byte, error)     { return marshalTagged(v) }
func (ChainOutcome) variantFields() map[string][]string { return chainOutcomeFields }
func (v *ChainOutcome) UnmarshalJSON(data []byte) error { return strictJSON(data, v) }

type EventKind struct {
	Kind                 string         `wire:"kind"`
	Request              RequestID      `wire:"request" required:"true"`
	Receipt              RemovalReceipt `wire:"receipt" required:"true"`
	Outcome              RemovalOutcome `wire:"outcome" required:"true"`
	Run                  RunID          `wire:"run" required:"true"`
	ReceivedReceipt      LaunchReceipt  `wire:"receipt" required:"true"`
	FinishedOutcome      ChainOutcome   `wire:"outcome" required:"true"`
	OrderReceivedReceipt OrderReceipt   `wire:"receipt" required:"true"`
}

const (
	EventKindRemovalReceived = "removal-received"
	EventKindRemovalFinished = "removal-finished"
	EventKindStarted         = "started"
	EventKindReceived        = "received"
	EventKindFinished        = "finished"
	EventKindOrderReceived   = "order-received"
)

var eventKindFields = map[string][]string{
	EventKindRemovalReceived: {"Request", "Receipt"},
	EventKindRemovalFinished: {"Request", "Outcome"},
	EventKindStarted:         {"Run"},
	EventKindReceived:        {"Request", "ReceivedReceipt"},
	EventKindFinished:        {"Run", "FinishedOutcome"},
	EventKindOrderReceived:   {"Request", "OrderReceivedReceipt"},
}

func (v EventKind) MarshalJSON() ([]byte, error)     { return marshalTagged(v) }
func (EventKind) variantFields() map[string][]string { return eventKindFields }
func (v *EventKind) UnmarshalJSON(data []byte) error { return strictJSON(data, v) }

type ExecutionEvent struct {
	Seq  RunID     `json:"seq" required:"true"`
	Kind EventKind `json:"kind" required:"true"`
}

func (v *ExecutionEvent) UnmarshalJSON(data []byte) error { return strictJSON(data, v) }

type ExecutionStatus struct {
	Instance         ResidentInstance    `json:"instance" required:"true"`
	Capabilities     Vec[Capability]     `json:"capabilities" required:"true"`
	FirstRetainedSeq RunID               `json:"first_retained_seq" required:"true"`
	Events           Vec[ExecutionEvent] `json:"events" required:"true"`
	Question         *QuestionScope      `json:"question,omitzero"`
	Active           *RunScope           `json:"active,omitzero"`
	Results          *RunResults         `json:"results,omitzero"`
	Ownership        *Ownership          `json:"ownership,omitzero"`
}

func (v *ExecutionStatus) UnmarshalJSON(data []byte) error { return strictJSON(data, v) }

type QuestionScope struct {
	Decision string            `json:"decision" required:"true" checked:"decision"`
	Run      RunID             `json:"run" required:"true"`
	Revision string            `json:"revision" required:"true" checked:"revision"`
	Account  AccountGeneration `json:"account" required:"true"`
}

type AnswerChecked struct {
	Request  RequestID         `json:"request" required:"true"`
	Instance ResidentInstance  `json:"instance" required:"true"`
	Account  AccountGeneration `json:"account" required:"true"`
	Run      RunID             `json:"run" required:"true"`
	Revision string            `json:"revision" required:"true" checked:"revision"`
	Decision string            `json:"decision" required:"true" checked:"decision"`
	Action   LauncherAction    `json:"action" required:"true"`
	Review   *ReviewProof      `json:"review,omitzero"`
}

func (v *AnswerChecked) UnmarshalJSON(data []byte) error { return strictJSON(data, v) }

type ReviewProof struct {
	PagesDigest string `json:"pages_digest" required:"true" checked:"revision"`
	IssuedMs    uint64 `json:"issued_ms" required:"true"`
}

type AnswerRejection string

const (
	AnswerRejectionWrongInstance        AnswerRejection = "wrong-instance"
	AnswerRejectionAccountChanged       AnswerRejection = "account-changed"
	AnswerRejectionAuthorityUnavailable AnswerRejection = "authority-unavailable"
	AnswerRejectionDenied               AnswerRejection = "denied"
	AnswerRejectionRevisionMismatch     AnswerRejection = "revision-mismatch"
	AnswerRejectionUnscopedRun          AnswerRejection = "unscoped-run"
	AnswerRejectionWrongRun             AnswerRejection = "wrong-run"
	AnswerRejectionStaleQuestion        AnswerRejection = "stale-question"
	AnswerRejectionInvalidAction        AnswerRejection = "invalid-action"
	AnswerRejectionTrustRequiresEditor  AnswerRejection = "trust-requires-editor"
	AnswerRejectionUnavailable          AnswerRejection = "unavailable"
)

func (AnswerRejection) variants() []string {
	return []string{string(AnswerRejectionWrongInstance), string(AnswerRejectionAccountChanged), string(AnswerRejectionAuthorityUnavailable), string(AnswerRejectionDenied), string(AnswerRejectionRevisionMismatch), string(AnswerRejectionUnscopedRun), string(AnswerRejectionWrongRun), string(AnswerRejectionStaleQuestion), string(AnswerRejectionInvalidAction), string(AnswerRejectionTrustRequiresEditor), string(AnswerRejectionUnavailable)}
}

type OrderReceipt struct {
	Kind   string         `wire:"kind"`
	Run    RunID          `wire:"run" required:"true"`
	Reason OrderRejection `wire:"reason" required:"true"`
}

const (
	OrderReceiptAccepted = "accepted"
	OrderReceiptRejected = "rejected"
)

var orderReceiptFields = map[string][]string{
	OrderReceiptAccepted: {"Run"},
	OrderReceiptRejected: {"Reason"},
}

func (v OrderReceipt) MarshalJSON() ([]byte, error)     { return marshalTagged(v) }
func (OrderReceipt) variantFields() map[string][]string { return orderReceiptFields }
func (v *OrderReceipt) UnmarshalJSON(data []byte) error { return strictJSON(data, v) }

type RunScope struct {
	Run      RunID             `json:"run" required:"true"`
	Revision string            `json:"revision" required:"true" checked:"revision"`
	Account  AccountGeneration `json:"account" required:"true"`
}

type CancelChecked struct {
	Request  RequestID         `json:"request" required:"true"`
	Instance ResidentInstance  `json:"instance" required:"true"`
	Account  AccountGeneration `json:"account" required:"true"`
	Run      RunID             `json:"run" required:"true"`
	Revision string            `json:"revision" required:"true" checked:"revision"`
}

func (v *CancelChecked) UnmarshalJSON(data []byte) error { return strictJSON(data, v) }

type RehearseChecked struct {
	Request  RequestID         `json:"request" required:"true"`
	Instance ResidentInstance  `json:"instance" required:"true"`
	Account  AccountGeneration `json:"account" required:"true"`
	Profile  string            `json:"profile" required:"true" checked:"profile"`
	Revision string            `json:"revision" required:"true" checked:"revision"`
}

func (v *RehearseChecked) UnmarshalJSON(data []byte) error { return strictJSON(data, v) }

type OrderRejection string

const (
	OrderRejectionWrongInstance        OrderRejection = "wrong-instance"
	OrderRejectionAccountChanged       OrderRejection = "account-changed"
	OrderRejectionAuthorityUnavailable OrderRejection = "authority-unavailable"
	OrderRejectionDenied               OrderRejection = "denied"
	OrderRejectionRevisionMismatch     OrderRejection = "revision-mismatch"
	OrderRejectionUnscopedRun          OrderRejection = "unscoped-run"
	OrderRejectionWrongRun             OrderRejection = "wrong-run"
	OrderRejectionStaleQuestion        OrderRejection = "stale-question"
	OrderRejectionInvalidAction        OrderRejection = "invalid-action"
	OrderRejectionTrustRequiresEditor  OrderRejection = "trust-requires-editor"
	OrderRejectionUnavailable          OrderRejection = "unavailable"
	OrderRejectionBusy                 OrderRejection = "busy"
	OrderRejectionDocumentUnavailable  OrderRejection = "document-unavailable"
	OrderRejectionNoSteps              OrderRejection = "no-steps"
	OrderRejectionStartFailed          OrderRejection = "start-failed"
	OrderRejectionUnknownRun           OrderRejection = "unknown-run"
	OrderRejectionNoFailedSteps        OrderRejection = "no-failed-steps"
)

func (OrderRejection) variants() []string {
	return []string{string(OrderRejectionWrongInstance), string(OrderRejectionAccountChanged), string(OrderRejectionAuthorityUnavailable), string(OrderRejectionDenied), string(OrderRejectionRevisionMismatch), string(OrderRejectionUnscopedRun), string(OrderRejectionWrongRun), string(OrderRejectionStaleQuestion), string(OrderRejectionInvalidAction), string(OrderRejectionTrustRequiresEditor), string(OrderRejectionUnavailable), string(OrderRejectionBusy), string(OrderRejectionDocumentUnavailable), string(OrderRejectionNoSteps), string(OrderRejectionStartFailed), string(OrderRejectionUnknownRun), string(OrderRejectionNoFailedSteps)}
}

type ProfileOwnership struct {
	Profile   string `json:"profile" required:"true" checked:"profile"`
	OwnedLive bool   `json:"owned_live" required:"true"`
}

type Ownership struct {
	Kind     string                `wire:"kind"`
	Revision string                `wire:"revision" required:"true" checked:"revision"`
	Profiles Vec[ProfileOwnership] `wire:"profiles" required:"true"`
}

const (
	OwnershipUnknown = "unknown"
	OwnershipKnown   = "known"
)

var ownershipFields = map[string][]string{
	OwnershipUnknown: nil,
	OwnershipKnown:   {"Revision", "Profiles"},
}

func (v Ownership) MarshalJSON() ([]byte, error)     { return marshalTagged(v) }
func (Ownership) variantFields() map[string][]string { return ownershipFields }
func (v *Ownership) UnmarshalJSON(data []byte) error { return strictJSON(data, v) }

type RemoveProfileChecked struct {
	Request  RequestID         `json:"request" required:"true"`
	Instance ResidentInstance  `json:"instance" required:"true"`
	Account  AccountGeneration `json:"account" required:"true"`
	Profile  string            `json:"profile" required:"true" checked:"profile"`
	Revision string            `json:"revision" required:"true" checked:"revision"`
}

func (v *RemoveProfileChecked) UnmarshalJSON(data []byte) error { return strictJSON(data, v) }

type RemovalRejection string

const (
	RemovalRejectionWrongInstance        RemovalRejection = "wrong-instance"
	RemovalRejectionAccountChanged       RemovalRejection = "account-changed"
	RemovalRejectionAuthorityUnavailable RemovalRejection = "authority-unavailable"
	RemovalRejectionDenied               RemovalRejection = "denied"
	RemovalRejectionBusy                 RemovalRejection = "busy"
	RemovalRejectionRevisionMismatch     RemovalRejection = "revision-mismatch"
	RemovalRejectionDocumentUnavailable  RemovalRejection = "document-unavailable"
	RemovalRejectionOwnershipUnknown     RemovalRejection = "ownership-unknown"
	RemovalRejectionOwnedLive            RemovalRejection = "owned-live"
	RemovalRejectionWriteConflict        RemovalRejection = "write-conflict"
	RemovalRejectionIo                   RemovalRejection = "io"
)

func (RemovalRejection) variants() []string {
	return []string{string(RemovalRejectionWrongInstance), string(RemovalRejectionAccountChanged), string(RemovalRejectionAuthorityUnavailable), string(RemovalRejectionDenied), string(RemovalRejectionBusy), string(RemovalRejectionRevisionMismatch), string(RemovalRejectionDocumentUnavailable), string(RemovalRejectionOwnershipUnknown), string(RemovalRejectionOwnedLive), string(RemovalRejectionWriteConflict), string(RemovalRejectionIo)}
}

type RemovalReceipt struct {
	Kind   string           `wire:"kind"`
	Reason RemovalRejection `wire:"reason" required:"true"`
}

const (
	RemovalReceiptAccepted = "accepted"
	RemovalReceiptRejected = "rejected"
)

var removalReceiptFields = map[string][]string{
	RemovalReceiptAccepted: nil,
	RemovalReceiptRejected: {"Reason"},
}

func (v RemovalReceipt) MarshalJSON() ([]byte, error)     { return marshalTagged(v) }
func (RemovalReceipt) variantFields() map[string][]string { return removalReceiptFields }
func (v *RemovalReceipt) UnmarshalJSON(data []byte) error { return strictJSON(data, v) }

type RemovalOutcome struct {
	Kind     string           `wire:"kind"`
	Revision string           `wire:"revision" required:"true" checked:"revision"`
	Reason   RemovalRejection `wire:"reason" required:"true"`
}

const (
	RemovalOutcomeRemoved = "removed"
	RemovalOutcomeFailed  = "failed"
)

var removalOutcomeFields = map[string][]string{
	RemovalOutcomeRemoved: {"Revision"},
	RemovalOutcomeFailed:  {"Reason"},
}

func (v RemovalOutcome) MarshalJSON() ([]byte, error)     { return marshalTagged(v) }
func (RemovalOutcome) variantFields() map[string][]string { return removalOutcomeFields }
func (v *RemovalOutcome) UnmarshalJSON(data []byte) error { return strictJSON(data, v) }

type StepState string

const (
	StepStateNotSelected StepState = "not-selected"
	StepStatePending     StepState = "pending"
	StepStateWaiting     StepState = "waiting"
	StepStateLaunching   StepState = "launching"
	StepStateReady       StepState = "ready"
	StepStateFailed      StepState = "failed"
	StepStateCancelled   StepState = "cancelled"
	StepStateNotRun      StepState = "not-run"
)

func (StepState) variants() []string {
	return []string{string(StepStateNotSelected), string(StepStatePending), string(StepStateWaiting), string(StepStateLaunching), string(StepStateReady), string(StepStateFailed), string(StepStateCancelled), string(StepStateNotRun)}
}
func (v *StepState) UnmarshalJSON(data []byte) error { return strictJSON(data, v) }

type StepResult struct {
	Index uint16    `json:"index" required:"true"`
	State StepState `json:"state" required:"true"`
}

func (v *StepResult) UnmarshalJSON(data []byte) error { return strictJSON(data, v) }

type RunMode string

const (
	RunModeProfile   RunMode = "profile"
	RunModeRehearsal RunMode = "rehearsal"
)

func (RunMode) variants() []string {
	return []string{string(RunModeProfile), string(RunModeRehearsal)}
}
func (v *RunMode) UnmarshalJSON(data []byte) error { return strictJSON(data, v) }

type RetryScope string

const (
	RetryScopeFailed RetryScope = "failed"
	RetryScopeAll    RetryScope = "all"
)

func (RetryScope) variants() []string {
	return []string{string(RetryScopeFailed), string(RetryScopeAll)}
}
func (v *RetryScope) UnmarshalJSON(data []byte) error { return strictJSON(data, v) }

type RunResults struct {
	Run         RunID             `json:"run" required:"true"`
	Profile     string            `json:"profile" required:"true" checked:"profile"`
	Revision    string            `json:"revision" required:"true" checked:"revision"`
	Account     AccountGeneration `json:"account" required:"true"`
	Mode        RunMode           `json:"mode" required:"true"`
	Outcome     *ChainOutcome     `json:"outcome"`
	RetryFailed bool              `json:"retry_failed" required:"true"`
	Steps       Vec[StepResult]   `json:"steps" required:"true"`
}

func (v *RunResults) UnmarshalJSON(data []byte) error { return strictJSON(data, v) }

type RetryChecked struct {
	Request  RequestID         `json:"request" required:"true"`
	Instance ResidentInstance  `json:"instance" required:"true"`
	Account  AccountGeneration `json:"account" required:"true"`
	Run      RunID             `json:"run" required:"true"`
	Profile  string            `json:"profile" required:"true" checked:"profile"`
	Revision string            `json:"revision" required:"true" checked:"revision"`
	Scope    RetryScope        `json:"scope" required:"true"`
}

func (v *RetryChecked) UnmarshalJSON(data []byte) error { return strictJSON(data, v) }

// valid son las reglas de ExecutionStatus::valid; lo que no las cumple no se
// conserva.
func (s *ExecutionStatus) valid() bool {
	has := func(c Capability) bool { return slices.Contains(s.Capabilities, c) }
	// reached dice si la ejecución ya está anunciada por el último evento.
	reached := func(run RunID) bool {
		return len(s.Events) > 0 && run <= s.Events[len(s.Events)-1].Seq
	}
	if len(s.Events) > EventLimit || len(s.Capabilities) > EventLimit {
		return false
	}
	if o := s.Ownership; o != nil {
		if !has(CapabilityLiveProfileOwnership) || len(o.Profiles) > ProfileLimit {
			return false
		}
		for i, p := range o.Profiles {
			if slices.ContainsFunc(o.Profiles[:i], func(q ProfileOwnership) bool { return q.Profile == p.Profile }) {
				return false
			}
		}
	}
	active, question := s.Active, s.Question
	if r := s.Results; r != nil {
		if !has(CapabilityStepResultsRetry) || !r.valid() || !reached(r.Run) {
			return false
		}
		if active != nil && (r.Outcome != nil || active.Run != r.Run || active.Revision != r.Revision || active.Account != r.Account) {
			return false
		}
	}
	if active != nil && question != nil &&
		(active.Run != question.Run || active.Revision != question.Revision || active.Account != question.Account) {
		return false
	}
	if active != nil && (!has(CapabilityCheckedControl) || !reached(active.Run)) {
		return false
	}
	if question != nil && (!has(CapabilityCheckedAnswer) || !reached(question.Run)) {
		return false
	}
	if len(s.Events) == 0 {
		return s.FirstRetainedSeq == 1
	}
	if s.FirstRetainedSeq != s.Events[0].Seq {
		return false
	}
	for i, e := range s.Events {
		if i > 0 && (e.Seq == 0 || s.Events[i-1].Seq != e.Seq-1) {
			return false
		}
		k := e.Kind
		switch k.Kind {
		case EventKindRemovalReceived, EventKindRemovalFinished:
			if !has(CapabilityLiveProfileOwnership) {
				return false
			}
		case EventKindStarted, EventKindFinished:
			if k.Run > e.Seq {
				return false
			}
		case EventKindOrderReceived:
			if k.OrderReceivedReceipt.Run > e.Seq {
				return false
			}
		case EventKindReceived:
			if k.ReceivedReceipt.Run > e.Seq {
				return false
			}
		}
	}
	return true
}

func (r *RunResults) valid() bool {
	if len(r.Steps) == 0 || len(r.Steps) > StepLimit {
		return false
	}
	for i, step := range r.Steps {
		if int(step.Index) != i {
			return false
		}
		if r.Outcome == nil {
			continue
		}
		if step.State == StepStatePending || step.State == StepStateWaiting || step.State == StepStateLaunching {
			return false
		}
		if r.Outcome.Kind == ChainOutcomeCompleted && step.State != StepStateReady && step.State != StepStateNotSelected {
			return false
		}
	}
	return true
}
