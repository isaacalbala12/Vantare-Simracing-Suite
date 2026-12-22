package ipc

import (
	"bytes"
	"encoding/json"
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

func (v *LauncherAction) UnmarshalJSON(data []byte) error {
	return decodeEnum(data, v, "", LauncherActionTrust, LauncherActionReuse, LauncherActionRestart, LauncherActionCancel, LauncherActionStop, LauncherActionContinue, LauncherActionLeave, LauncherActionCloseStarted)
}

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
func (v *LauncherRequest) UnmarshalJSON(data []byte) error { return unmarshalExternal(data, v) }

type Registration struct {
	Profile    string  `json:"profile" required:"true"`
	Hotkey     string  `json:"hotkey" required:"true"`
	Registered bool    `json:"registered" required:"true"`
	Error      *string `json:"error"`
}

type LauncherStatus struct {
	Version        uint32           `json:"version" required:"true"`
	UpdatedMs      uint64           `json:"updated_ms" required:"true"`
	Profiles       []Registration   `json:"profiles" required:"true"`
	StartupProfile *string          `json:"startup_profile"`
	Error          *string          `json:"error"`
	Progress       string           `json:"progress" required:"true"`
	Running        bool             `json:"running" required:"true"`
	Decision       *Decision        `json:"decision"`
	Extension      *ExecutionStatus `json:"extension,omitzero"`
}

func (v *LauncherStatus) UnmarshalJSON(data []byte) error {
	type wire LauncherStatus
	members, err := objectMembers(data)
	if err != nil {
		return err
	}
	// La extensión se lee aparte: la suya es la única que puede fallar sola.
	raw := members["extension"]
	delete(members, "extension")
	rest, err := jsonx.Marshal(members)
	if err != nil {
		return err
	}
	var decoded wire
	if err := decodeObject(rest, &decoded, false); err != nil {
		return err
	}
	if len(raw) > 0 {
		if decoded.Extension, err = decodeExtension(raw); err != nil {
			return err
		}
	}
	*v = LauncherStatus(decoded)
	return nil
}

// decodeExtension descarta una extensión mala o futura sin perder el estado.
// Solo falla lo que tampoco es JSON para serde. Las claves repetidas valen:
// Rust la lee primero como Value y se queda con la última.
func decodeExtension(raw []byte) (*ExecutionStatus, error) {
	if err := validateEventJSON(raw); err != nil {
		return nil, err
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var tree any
	if err := decoder.Decode(&tree); err != nil {
		return nil, err
	}
	normal, err := jsonx.Marshal(tree)
	if err != nil {
		return nil, err
	}
	var status ExecutionStatus
	if string(normal) == "null" || json.Unmarshal(normal, &status) != nil || !status.valid() {
		return nil, nil
	}
	return &status, nil
}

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

// Las listas vacías se escriben [] como un Vec, nunca null.
func (v LauncherStatus) MarshalJSON() ([]byte, error) {
	type wire LauncherStatus
	v.Profiles = orEmpty(v.Profiles)
	return jsonx.Marshal(wire(v))
}
func (v Decision) MarshalJSON() ([]byte, error) {
	type wire Decision
	v.Actions = orEmpty(v.Actions)
	return jsonx.Marshal(wire(v))
}
func (v ExecutionStatus) MarshalJSON() ([]byte, error) {
	type wire ExecutionStatus
	v.Capabilities, v.Events = orEmpty(v.Capabilities), orEmpty(v.Events)
	return jsonx.Marshal(wire(v))
}
func (v RunResults) MarshalJSON() ([]byte, error) {
	type wire RunResults
	v.Steps = orEmpty(v.Steps)
	return jsonx.Marshal(wire(v))
}
func orEmpty[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

func (v *Registration) UnmarshalJSON(data []byte) error {
	type wire Registration
	return decodeObject(data, (*wire)(v), false)
}

func (v *Decision) UnmarshalJSON(data []byte) error {
	type wire Decision
	return decodeObject(data, (*wire)(v), false)
}

type Decision struct {
	ID      uint64           `json:"id" required:"true"`
	Message string           `json:"message" required:"true"`
	Actions []LauncherAction `json:"actions" required:"true"`
}

type RequestID string

type LaunchChecked struct {
	Request  RequestID         `json:"request" required:"true"`
	Instance ResidentInstance  `json:"instance" required:"true"`
	Profile  string            `json:"profile" required:"true" checked:"profile"`
	Revision string            `json:"revision" required:"true" checked:"revision"`
	Account  AccountGeneration `json:"account" required:"true"`
}

func (v *LaunchChecked) UnmarshalJSON(data []byte) error {
	type wire LaunchChecked
	return decodeObject(data, (*wire)(v), true)
}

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

func (v *LaunchRejection) UnmarshalJSON(data []byte) error {
	return decodeEnum(data, v, "", LaunchRejectionBusy, LaunchRejectionWrongInstance, LaunchRejectionRevisionMismatch, LaunchRejectionDocumentUnavailable, LaunchRejectionAccountChanged, LaunchRejectionAuthorityUnavailable, LaunchRejectionDenied, LaunchRejectionStartFailed)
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

func (v LaunchReceipt) MarshalJSON() ([]byte, error) {
	return marshalTagged(v, v.Kind, launchReceiptFields)
}
func (v *LaunchReceipt) UnmarshalJSON(data []byte) error {
	return unmarshalTagged(data, v, launchReceiptFields)
}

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

func (v *Capability) UnmarshalJSON(data []byte) error {
	return decodeEnum(data, v, CapabilityUnknown, CapabilityTypedTerminal, CapabilityRevisionCheckedLaunch, CapabilityCheckedAnswer, CapabilityCheckedControl, CapabilityStepResultsRetry, CapabilityLiveProfileOwnership, CapabilityUnknown)
}

type ChainFailure string

const (
	ChainFailureStepFailed      ChainFailure = "step-failed"
	ChainFailureDecisionExpired ChainFailure = "decision-expired"
	ChainFailureCleanupFailed   ChainFailure = "cleanup-failed"
	ChainFailureWorkerPanicked  ChainFailure = "worker-panicked"
	ChainFailureInternal        ChainFailure = "internal"
)

func (v *ChainFailure) UnmarshalJSON(data []byte) error {
	return decodeEnum(data, v, "", ChainFailureStepFailed, ChainFailureDecisionExpired, ChainFailureCleanupFailed, ChainFailureWorkerPanicked, ChainFailureInternal)
}

type CancelReason string

const (
	CancelReasonUser          CancelReason = "user"
	CancelReasonShutdown      CancelReason = "shutdown"
	CancelReasonTrustDeclined CancelReason = "trust-declined"
)

func (v *CancelReason) UnmarshalJSON(data []byte) error {
	return decodeEnum(data, v, "", CancelReasonUser, CancelReasonShutdown, CancelReasonTrustDeclined)
}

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

func (v ChainOutcome) MarshalJSON() ([]byte, error) {
	return marshalTagged(v, v.Kind, chainOutcomeFields)
}
func (v *ChainOutcome) UnmarshalJSON(data []byte) error {
	return unmarshalTagged(data, v, chainOutcomeFields)
}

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

func (v EventKind) MarshalJSON() ([]byte, error) { return marshalTagged(v, v.Kind, eventKindFields) }
func (v *EventKind) UnmarshalJSON(data []byte) error {
	return unmarshalTagged(data, v, eventKindFields)
}

type ExecutionEvent struct {
	Seq  RunID     `json:"seq" required:"true"`
	Kind EventKind `json:"kind" required:"true"`
}

func (v *ExecutionEvent) UnmarshalJSON(data []byte) error {
	type wire ExecutionEvent
	return decodeObject(data, (*wire)(v), true)
}

type ExecutionStatus struct {
	Instance         ResidentInstance `json:"instance" required:"true"`
	Capabilities     []Capability     `json:"capabilities" required:"true"`
	FirstRetainedSeq RunID            `json:"first_retained_seq" required:"true"`
	Events           []ExecutionEvent `json:"events" required:"true"`
	Question         *QuestionScope   `json:"question,omitzero"`
	Active           *RunScope        `json:"active,omitzero"`
	Results          *RunResults      `json:"results,omitzero"`
	Ownership        *Ownership       `json:"ownership,omitzero"`
}

func (v *ExecutionStatus) UnmarshalJSON(data []byte) error {
	type wire ExecutionStatus
	return decodeObject(data, (*wire)(v), true)
}

type QuestionScope struct {
	Decision string            `json:"decision" required:"true" checked:"decision"`
	Run      RunID             `json:"run" required:"true"`
	Revision string            `json:"revision" required:"true" checked:"revision"`
	Account  AccountGeneration `json:"account" required:"true"`
}

func (v *QuestionScope) UnmarshalJSON(data []byte) error {
	type wire QuestionScope
	return decodeObject(data, (*wire)(v), true)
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

func (v *AnswerChecked) UnmarshalJSON(data []byte) error {
	type wire AnswerChecked
	return decodeObject(data, (*wire)(v), true)
}

type ReviewProof struct {
	PagesDigest string `json:"pages_digest" required:"true" checked:"revision"`
	IssuedMs    uint64 `json:"issued_ms" required:"true"`
}

func (v *ReviewProof) UnmarshalJSON(data []byte) error {
	type wire ReviewProof
	return decodeObject(data, (*wire)(v), true)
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

func (v *AnswerRejection) UnmarshalJSON(data []byte) error {
	return decodeEnum(data, v, "", AnswerRejectionWrongInstance, AnswerRejectionAccountChanged, AnswerRejectionAuthorityUnavailable, AnswerRejectionDenied, AnswerRejectionRevisionMismatch, AnswerRejectionUnscopedRun, AnswerRejectionWrongRun, AnswerRejectionStaleQuestion, AnswerRejectionInvalidAction, AnswerRejectionTrustRequiresEditor, AnswerRejectionUnavailable)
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

func (v OrderReceipt) MarshalJSON() ([]byte, error) {
	return marshalTagged(v, v.Kind, orderReceiptFields)
}
func (v *OrderReceipt) UnmarshalJSON(data []byte) error {
	return unmarshalTagged(data, v, orderReceiptFields)
}

type RunScope struct {
	Run      RunID             `json:"run" required:"true"`
	Revision string            `json:"revision" required:"true" checked:"revision"`
	Account  AccountGeneration `json:"account" required:"true"`
}

func (v *RunScope) UnmarshalJSON(data []byte) error {
	type wire RunScope
	return decodeObject(data, (*wire)(v), true)
}

type CancelChecked struct {
	Request  RequestID         `json:"request" required:"true"`
	Instance ResidentInstance  `json:"instance" required:"true"`
	Account  AccountGeneration `json:"account" required:"true"`
	Run      RunID             `json:"run" required:"true"`
	Revision string            `json:"revision" required:"true" checked:"revision"`
}

func (v *CancelChecked) UnmarshalJSON(data []byte) error {
	type wire CancelChecked
	return decodeObject(data, (*wire)(v), true)
}

type RehearseChecked struct {
	Request  RequestID         `json:"request" required:"true"`
	Instance ResidentInstance  `json:"instance" required:"true"`
	Account  AccountGeneration `json:"account" required:"true"`
	Profile  string            `json:"profile" required:"true" checked:"profile"`
	Revision string            `json:"revision" required:"true" checked:"revision"`
}

func (v *RehearseChecked) UnmarshalJSON(data []byte) error {
	type wire RehearseChecked
	return decodeObject(data, (*wire)(v), true)
}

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

func (v *OrderRejection) UnmarshalJSON(data []byte) error {
	return decodeEnum(data, v, "", OrderRejectionWrongInstance, OrderRejectionAccountChanged, OrderRejectionAuthorityUnavailable, OrderRejectionDenied, OrderRejectionRevisionMismatch, OrderRejectionUnscopedRun, OrderRejectionWrongRun, OrderRejectionStaleQuestion, OrderRejectionInvalidAction, OrderRejectionTrustRequiresEditor, OrderRejectionUnavailable, OrderRejectionBusy, OrderRejectionDocumentUnavailable, OrderRejectionNoSteps, OrderRejectionStartFailed, OrderRejectionUnknownRun, OrderRejectionNoFailedSteps)
}

type ProfileOwnership struct {
	Profile   string `json:"profile" required:"true" checked:"profile"`
	OwnedLive bool   `json:"owned_live" required:"true"`
}

func (v *ProfileOwnership) UnmarshalJSON(data []byte) error {
	type wire ProfileOwnership
	return decodeObject(data, (*wire)(v), true)
}

type Ownership struct {
	Kind     string             `wire:"kind"`
	Revision string             `wire:"revision" required:"true" checked:"revision"`
	Profiles []ProfileOwnership `wire:"profiles" required:"true"`
}

const (
	OwnershipUnknown = "unknown"
	OwnershipKnown   = "known"
)

var ownershipFields = map[string][]string{
	OwnershipUnknown: nil,
	OwnershipKnown:   {"Revision", "Profiles"},
}

func (v Ownership) MarshalJSON() ([]byte, error) { return marshalTagged(v, v.Kind, ownershipFields) }
func (v *Ownership) UnmarshalJSON(data []byte) error {
	return unmarshalTagged(data, v, ownershipFields)
}

type RemoveProfileChecked struct {
	Request  RequestID         `json:"request" required:"true"`
	Instance ResidentInstance  `json:"instance" required:"true"`
	Account  AccountGeneration `json:"account" required:"true"`
	Profile  string            `json:"profile" required:"true" checked:"profile"`
	Revision string            `json:"revision" required:"true" checked:"revision"`
}

func (v *RemoveProfileChecked) UnmarshalJSON(data []byte) error {
	type wire RemoveProfileChecked
	return decodeObject(data, (*wire)(v), true)
}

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

func (v *RemovalRejection) UnmarshalJSON(data []byte) error {
	return decodeEnum(data, v, "", RemovalRejectionWrongInstance, RemovalRejectionAccountChanged, RemovalRejectionAuthorityUnavailable, RemovalRejectionDenied, RemovalRejectionBusy, RemovalRejectionRevisionMismatch, RemovalRejectionDocumentUnavailable, RemovalRejectionOwnershipUnknown, RemovalRejectionOwnedLive, RemovalRejectionWriteConflict, RemovalRejectionIo)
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

func (v RemovalReceipt) MarshalJSON() ([]byte, error) {
	return marshalTagged(v, v.Kind, removalReceiptFields)
}
func (v *RemovalReceipt) UnmarshalJSON(data []byte) error {
	return unmarshalTagged(data, v, removalReceiptFields)
}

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

func (v RemovalOutcome) MarshalJSON() ([]byte, error) {
	return marshalTagged(v, v.Kind, removalOutcomeFields)
}
func (v *RemovalOutcome) UnmarshalJSON(data []byte) error {
	return unmarshalTagged(data, v, removalOutcomeFields)
}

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

func (v *StepState) UnmarshalJSON(data []byte) error {
	return decodeEnum(data, v, "", StepStateNotSelected, StepStatePending, StepStateWaiting, StepStateLaunching, StepStateReady, StepStateFailed, StepStateCancelled, StepStateNotRun)
}

type StepResult struct {
	Index uint16    `json:"index" required:"true"`
	State StepState `json:"state" required:"true"`
}

func (v *StepResult) UnmarshalJSON(data []byte) error {
	type wire StepResult
	return decodeObject(data, (*wire)(v), true)
}

type RunMode string

const (
	RunModeProfile   RunMode = "profile"
	RunModeRehearsal RunMode = "rehearsal"
)

func (v *RunMode) UnmarshalJSON(data []byte) error {
	return decodeEnum(data, v, "", RunModeProfile, RunModeRehearsal)
}

type RetryScope string

const (
	RetryScopeFailed RetryScope = "failed"
	RetryScopeAll    RetryScope = "all"
)

func (v *RetryScope) UnmarshalJSON(data []byte) error {
	return decodeEnum(data, v, "", RetryScopeFailed, RetryScopeAll)
}

type RunResults struct {
	Run         RunID             `json:"run" required:"true"`
	Profile     string            `json:"profile" required:"true" checked:"profile"`
	Revision    string            `json:"revision" required:"true" checked:"revision"`
	Account     AccountGeneration `json:"account" required:"true"`
	Mode        RunMode           `json:"mode" required:"true"`
	Outcome     *ChainOutcome     `json:"outcome"`
	RetryFailed bool              `json:"retry_failed" required:"true"`
	Steps       []StepResult      `json:"steps" required:"true"`
}

func (v *RunResults) UnmarshalJSON(data []byte) error {
	type wire RunResults
	return decodeObject(data, (*wire)(v), true)
}

type RetryChecked struct {
	Request  RequestID         `json:"request" required:"true"`
	Instance ResidentInstance  `json:"instance" required:"true"`
	Account  AccountGeneration `json:"account" required:"true"`
	Run      RunID             `json:"run" required:"true"`
	Profile  string            `json:"profile" required:"true" checked:"profile"`
	Revision string            `json:"revision" required:"true" checked:"revision"`
	Scope    RetryScope        `json:"scope" required:"true"`
}

func (v *RetryChecked) UnmarshalJSON(data []byte) error {
	type wire RetryChecked
	return decodeObject(data, (*wire)(v), true)
}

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
