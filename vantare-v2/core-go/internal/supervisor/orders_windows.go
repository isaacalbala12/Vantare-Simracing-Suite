package supervisor

// Checked orders: only an explicit request queries the account authority, and
// only the resident applies effects. Each one leaves a receipt in the ring.

import (
	"encoding/binary"
	"errors"
	"slices"
	"strings"

	"vantare/core/internal/ipc"
	"vantare/core/internal/ipc/files"
	"vantare/core/internal/launcher"
	"vantare/core/internal/services"
)

const authorizationMs = 10_000

// account reads the authority once and requires the account of the request.
func (r *resident) account(generation ipc.AccountGeneration) (*ipc.AccountObservation, ipc.OrderRejection) {
	current, err := r.observe()
	switch {
	case err != nil:
		return nil, ipc.OrderRejectionAuthorityUnavailable
	case current == nil || current.Generation != generation:
		return nil, ipc.OrderRejectionAccountChanged
	}
	return current, ""
}

func (r *resident) authorize(generation ipc.AccountGeneration, permit func(ipc.Policy, uint64) bool) ipc.OrderRejection {
	current, rejection := r.account(generation)
	if rejection != "" {
		return rejection
	}
	if now, err := r.now(); err != nil || !permit(current.Policy, now) {
		return ipc.OrderRejectionDenied
	}
	return ""
}

func startRejection(err error) ipc.OrderRejection {
	var start *launcher.StartError
	if errors.As(err, &start) && start.Kind == launcher.StartBusy {
		return ipc.OrderRejectionBusy
	}
	return ipc.OrderRejectionStartFailed
}

// recordEvent appends an event, withdrawing the extension if the ring is exhausted.
func (r *resident) recordEvent(kind ipc.EventKind) bool {
	if r.status.Extension == nil || recordEvent(r.status.Extension, kind) == 0 {
		r.status.Extension = nil
		return false
	}
	return true
}

func (r *resident) recordOrder(request ipc.RequestID, run ipc.RunID, rejection ipc.OrderRejection) {
	receipt := ipc.OrderReceipt{Kind: ipc.OrderReceiptAccepted, Run: run}
	if rejection != "" {
		receipt = ipc.OrderReceipt{Kind: ipc.OrderReceiptRejected, Reason: rejection}
	}
	r.recordEvent(ipc.EventKind{Kind: ipc.EventKindOrderReceived, Request: request, OrderReceivedReceipt: receipt})
}

// controlReady filters orders for another instance and repeated requests.
func (r *resident) controlReady(instance ipc.ResidentInstance, request ipc.RequestID) bool {
	extension := r.status.Extension
	if extension == nil {
		logf("Launcher: orden de control descartada sin extension de ejecucion")
		return false
	}
	if extension.Instance != instance {
		r.recordOrder(request, 0, ipc.OrderRejectionWrongInstance)
		return false
	}
	return !containsRequest(extension, request)
}

func (r *resident) launchChecked(req ipc.LaunchChecked) {
	extension := r.status.Extension
	if extension == nil {
		logf("Launcher: launch-v2 descartado sin extension de ejecucion")
		return
	}
	reject := func(reason ipc.LaunchRejection) {
		receipt := ipc.LaunchReceipt{Kind: ipc.LaunchReceiptRejected, Reason: reason}
		r.recordEvent(ipc.EventKind{Kind: ipc.EventKindReceived, Request: req.Request, ReceivedReceipt: receipt})
	}
	if extension.Instance != req.Instance {
		reject(ipc.LaunchRejectionWrongInstance)
		return
	}
	if containsRequest(extension, req.Request) {
		return
	}
	chain, reason := r.prepareLaunch(req)
	if reason != "" {
		reject(reason)
		return
	}
	run := acceptLaunch(extension, req.Request)
	r.adopt(chain, run, &activeScope{req.Revision, req.Account}, req.Profile, ipc.RunModeProfile, nil)
}

func (r *resident) prepareLaunch(req ipc.LaunchChecked) (*launcher.Chain, ipc.LaunchRejection) {
	if r.chain != nil {
		return nil, ipc.LaunchRejectionBusy
	}
	if !canStart(r.status.Extension) {
		return nil, ipc.LaunchRejectionStartFailed
	}
	document, profile, rejection := launcher.ReadChecked(r.path, req.Profile, req.Revision)
	if rejection != "" {
		return nil, rejection
	}
	switch r.authorize(req.Account, ipc.Policy.PermitsLaunch) {
	case ipc.OrderRejectionAuthorityUnavailable:
		return nil, ipc.LaunchRejectionAuthorityUnavailable
	case ipc.OrderRejectionAccountChanged:
		return nil, ipc.LaunchRejectionAccountChanged
	case ipc.OrderRejectionDenied:
		return nil, ipc.LaunchRejectionDenied
	}
	chain, err := r.start(document, profile, nil)
	if err != nil {
		if startRejection(err) == ipc.OrderRejectionBusy {
			return nil, ipc.LaunchRejectionBusy
		}
		return nil, ipc.LaunchRejectionStartFailed
	}
	return chain, ""
}

// answerTarget matches an answer against the run and the live question.
func (r *resident) answerTarget(req ipc.AnswerChecked) ipc.OrderRejection {
	extension := r.status.Extension
	question := r.status.Decision
	switch {
	case extension.Instance != req.Instance:
		return ipc.OrderRejectionWrongInstance
	case !canStart(extension):
		return ipc.OrderRejectionUnavailable
	case r.active != req.Run || r.chain == nil || r.chain.Finished():
		return ipc.OrderRejectionWrongRun
	case r.scope == nil:
		return ipc.OrderRejectionUnscopedRun
	case r.scope.account != req.Account:
		return ipc.OrderRejectionAccountChanged
	case r.scope.revision != req.Revision:
		return ipc.OrderRejectionRevisionMismatch
	case question == nil || extension.Question == nil || extension.Question.Decision != req.Decision || r.question == 0:
		return ipc.OrderRejectionStaleQuestion
	case !slices.Contains(question.Actions, req.Action):
		return ipc.OrderRejectionInvalidAction
	}
	if req.Action != ipc.LauncherActionTrust {
		if req.Review != nil {
			return ipc.OrderRejectionInvalidAction
		}
		return ""
	}
	if req.Review == nil {
		return ipc.OrderRejectionTrustRequiresEditor
	}
	if r.pages == nil {
		return ipc.OrderRejectionUnavailable
	}
	pages, err := r.pages(question.Message)
	if err != nil {
		return ipc.OrderRejectionUnavailable
	}
	if !canTrust(pages) || services.ContentHash(framePages(pages)) != req.Review.PagesDigest {
		return ipc.OrderRejectionStaleQuestion
	}
	return ""
}

func (r *resident) answerChecked(req ipc.AnswerChecked) {
	extension := r.status.Extension
	if extension == nil {
		logf("Launcher: answer-v3 descartado sin extension de ejecucion")
		return
	}
	if extension.Instance == req.Instance && containsRequest(extension, req.Request) {
		return
	}
	rejection := r.applyAnswer(req)
	if rejection == "" {
		r.clearQuestion()
	}
	r.recordOrder(req.Request, req.Run, rejection)
}

func (r *resident) applyAnswer(req ipc.AnswerChecked) ipc.OrderRejection {
	if rejection := r.answerTarget(req); rejection != "" {
		return rejection
	}
	current, rejection := r.account(req.Account)
	if rejection != "" {
		return rejection
	}
	now, err := r.now()
	if err != nil {
		return ipc.OrderRejectionDenied
	}
	if proof := req.Review; proof != nil && (now < proof.IssuedMs || now-proof.IssuedMs > authorizationMs) {
		return ipc.OrderRejectionStaleQuestion
	}
	reviewed := req.Action == ipc.LauncherActionTrust
	permitted := ipc.PermitsAnswer(current.Policy, req.Action, now)
	if reviewed {
		permitted = ipc.PermitsReviewedTrust(current.Policy, now)
	}
	if !permitted {
		return ipc.OrderRejectionDenied
	}
	if reviewed {
		err = r.chain.AnswerReviewed(r.question)
	} else {
		err = r.chain.AnswerChecked(r.question, req.Action)
	}
	switch {
	case err == nil:
		return ""
	case errors.Is(err, launcher.ErrStaleQuestion):
		return ipc.OrderRejectionStaleQuestion
	case errors.Is(err, launcher.ErrInvalidAction):
		return ipc.OrderRejectionInvalidAction
	case errors.Is(err, launcher.ErrTrustRequiresEditor):
		return ipc.OrderRejectionTrustRequiresEditor
	}
	return ipc.OrderRejectionUnavailable
}

func (r *resident) cancelChecked(req ipc.CancelChecked) {
	if !r.controlReady(req.Instance, req.Request) {
		return
	}
	r.recordOrder(req.Request, req.Run, r.applyCancel(req))
}

func (r *resident) applyCancel(req ipc.CancelChecked) ipc.OrderRejection {
	switch {
	case !canStart(r.status.Extension):
		return ipc.OrderRejectionUnavailable
	case r.active != req.Run || r.chain == nil || r.chain.Finished():
		return ipc.OrderRejectionWrongRun
	case r.scope == nil:
		return ipc.OrderRejectionUnscopedRun
	case r.scope.account != req.Account:
		return ipc.OrderRejectionAccountChanged
	case r.scope.revision != req.Revision:
		return ipc.OrderRejectionRevisionMismatch
	}
	rejection := r.authorize(req.Account, func(policy ipc.Policy, now uint64) bool {
		return ipc.PermitsAnswer(policy, ipc.LauncherActionCancel, now)
	})
	if rejection != "" {
		return rejection
	}
	if err := r.chain.CancelChecked(); errors.Is(err, launcher.ErrFinished) {
		return ipc.OrderRejectionWrongRun
	} else if err != nil {
		return ipc.OrderRejectionUnavailable
	}
	return ""
}

// startOrder starts the chain of a rehearsal or retry once authorized.
func (r *resident) startOrder(request ipc.RequestID, chain *launcher.Chain, rejection ipc.OrderRejection,
	scope activeScope, profile string, mode ipc.RunMode, original []int) {
	if rejection != "" {
		r.recordOrder(request, 0, rejection)
		return
	}
	run := acceptOrder(r.status.Extension, request)
	r.adopt(chain, run, &scope, profile, mode, original)
}

func (r *resident) authorizedStart(account ipc.AccountGeneration, document launcher.Document, profile launcher.Profile, selected []int) (*launcher.Chain, ipc.OrderRejection) {
	if rejection := r.authorize(account, ipc.Policy.PermitsLaunch); rejection != "" {
		return nil, rejection
	}
	chain, err := r.start(document, profile, selected)
	if err != nil {
		return nil, startRejection(err)
	}
	return chain, ""
}

func (r *resident) rehearseChecked(req ipc.RehearseChecked) {
	if !r.controlReady(req.Instance, req.Request) {
		return
	}
	chain, rejection := r.prepareRehearsal(req)
	r.startOrder(req.Request, chain, rejection, activeScope{req.Revision, req.Account}, req.Profile, ipc.RunModeRehearsal, nil)
}

func (r *resident) prepareRehearsal(req ipc.RehearseChecked) (*launcher.Chain, ipc.OrderRejection) {
	if r.chain != nil {
		return nil, ipc.OrderRejectionBusy
	}
	if !canStart(r.status.Extension) {
		return nil, ipc.OrderRejectionStartFailed
	}
	document, profile, rejection := launcher.ReadProfileChecked(r.path, req.Profile, req.Revision)
	if rejection != "" {
		// Every launch rejection is also an order rejection, with the same name.
		return nil, ipc.OrderRejection(rejection)
	}
	var selected []int
	for i, step := range profile.Steps {
		if step.AppID != "lmu" {
			selected = append(selected, i)
		}
	}
	if len(selected) == 0 {
		return nil, ipc.OrderRejectionNoSteps
	}
	return r.authorizedStart(req.Account, document, profile, selected)
}

func (r *resident) retryChecked(req ipc.RetryChecked) {
	if !r.controlReady(req.Instance, req.Request) {
		return
	}
	var mode ipc.RunMode
	var original []int
	if r.record != nil {
		mode, original = r.record.summary.Mode, r.record.original
	}
	chain, rejection := r.prepareRetry(req)
	r.startOrder(req.Request, chain, rejection, activeScope{req.Revision, req.Account}, req.Profile, mode, original)
}

func (r *resident) prepareRetry(req ipc.RetryChecked) (*launcher.Chain, ipc.OrderRejection) {
	if r.chain != nil {
		return nil, ipc.OrderRejectionBusy
	}
	if !canStart(r.status.Extension) {
		return nil, ipc.OrderRejectionStartFailed
	}
	record := r.record
	if record == nil || record.summary.Run != req.Run || record.summary.Profile != req.Profile ||
		record.summary.Outcome == nil || !retainedTerminal(r.status.Extension, req.Run, *record.summary.Outcome) {
		return nil, ipc.OrderRejectionUnknownRun
	}
	if record.summary.Account != req.Account {
		return nil, ipc.OrderRejectionAccountChanged
	}
	if record.summary.Revision != req.Revision {
		return nil, ipc.OrderRejectionRevisionMismatch
	}
	document, profile, rejection := launcher.ReadProfileChecked(r.path, req.Profile, req.Revision)
	if rejection != "" {
		return nil, ipc.OrderRejection(rejection)
	}
	selected := record.original
	if req.Scope == ipc.RetryScopeFailed {
		selected = record.failed
	}
	if len(selected) == 0 {
		if req.Scope == ipc.RetryScopeFailed {
			return nil, ipc.OrderRejectionNoFailedSteps
		}
		return nil, ipc.OrderRejectionNoSteps
	}
	return r.authorizedStart(req.Account, document, profile, slices.Clone(selected))
}

// removeProfile holds the chain lease from the ownership check to the durable
// compare-and-swap, so nothing can start the profile in between.
func (r *resident) removeProfile(req ipc.RemoveProfileChecked) {
	extension := r.status.Extension
	if extension == nil {
		return
	}
	reject := func(reason ipc.RemovalRejection) {
		receipt := ipc.RemovalReceipt{Kind: ipc.RemovalReceiptRejected, Reason: reason}
		r.recordEvent(ipc.EventKind{Kind: ipc.EventKindRemovalReceived, Request: req.Request, Receipt: receipt})
	}
	switch {
	case extension.Instance != req.Instance:
		reject(ipc.RemovalRejectionWrongInstance)
		return
	case containsRequest(extension, req.Request):
		return
	case !canStart(extension):
		r.status.Extension = nil
		return
	}
	removal, reason := r.prepareRemoval(req)
	if reason != "" {
		reject(reason)
		return
	}
	defer func() {
		if err := removal.lease.Close(); err != nil {
			logf("liberar cadena Launcher: %v", err)
		}
	}()
	receipt := ipc.RemovalReceipt{Kind: ipc.RemovalReceiptAccepted}
	if !r.recordEvent(ipc.EventKind{Kind: ipc.EventKindRemovalReceived, Request: req.Request, Receipt: receipt}) {
		return
	}
	outcome := ipc.RemovalOutcome{Kind: ipc.RemovalOutcomeRemoved, Revision: services.ContentHash(removal.next)}
	if err := r.persist(r.path, removal.next, removal.observed); err != nil {
		outcome = ipc.RemovalOutcome{Kind: ipc.RemovalOutcomeFailed, Reason: ipc.RemovalRejectionIo}
		switch files.KindOf(err) {
		case files.Conflict:
			outcome.Reason = ipc.RemovalRejectionWriteConflict
		case files.Busy:
			outcome.Reason = ipc.RemovalRejectionBusy
		}
	}
	r.recordEvent(ipc.EventKind{Kind: ipc.EventKindRemovalFinished, Request: req.Request, Outcome: outcome})
	if outcome.Kind == ipc.RemovalOutcomeRemoved {
		r.data, r.document = removal.next, removal.document
		r.reconcile()
	}
}

type removal struct {
	lease          *launcher.Lease
	observed, next []byte
	document       launcher.Document
}

func (r *resident) prepareRemoval(req ipc.RemoveProfileChecked) (removal, ipc.RemovalRejection) {
	none := removal{}
	if r.chain != nil {
		return none, ipc.RemovalRejectionBusy
	}
	switch r.authorize(req.Account, ipc.Policy.PermitsLaunch) {
	case "":
	case ipc.OrderRejectionAccountChanged:
		return none, ipc.RemovalRejectionAccountChanged
	case ipc.OrderRejectionAuthorityUnavailable:
		return none, ipc.RemovalRejectionAuthorityUnavailable
	default:
		return none, ipc.RemovalRejectionDenied
	}
	observed, err := files.Read(r.path, files.MaxDocument)
	if err != nil {
		return none, ipc.RemovalRejectionDocumentUnavailable
	}
	if services.ContentHash(observed) != req.Revision {
		return none, ipc.RemovalRejectionRevisionMismatch
	}
	document, err := launcher.DocumentFromBytes(observed)
	if err != nil {
		return none, ipc.RemovalRejectionDocumentUnavailable
	}
	profiles := profileIDs(document)
	if err := document.RemoveProfile(req.Profile); err != nil {
		return none, ipc.RemovalRejectionDocumentUnavailable
	}
	next, err := document.Bytes()
	if err != nil {
		return none, ipc.RemovalRejectionIo
	}
	lease, err := launcher.AcquireLease(r.path)
	if err != nil {
		if startRejection(err) == ipc.OrderRejectionBusy {
			return none, ipc.RemovalRejectionBusy
		}
		return none, ipc.RemovalRejectionIo
	}
	// Only chains record processes, and the lease keeps them all out.
	live, err := r.worker.processes.LiveProfiles(profiles)
	reason := ipc.RemovalRejection("")
	if err != nil {
		reason = ipc.RemovalRejectionOwnershipUnknown
	} else if live[slices.Index(profiles, req.Profile)] {
		reason = ipc.RemovalRejectionOwnedLive
	}
	if reason != "" {
		if err := lease.Close(); err != nil {
			logf("liberar cadena Launcher: %v", err)
		}
		return none, reason
	}
	return removal{lease, observed, next, document}, ""
}

func profileIDs(document launcher.Document) []string {
	ids := make([]string, len(document.Profiles))
	for i, profile := range document.Profiles {
		ids[i] = profile.ID
	}
	return ids
}

// ownership observes which profiles keep processes of ours alive. It never
// grants anything by itself.
func (r *resident) ownership() *ipc.Ownership {
	unknown := &ipc.Ownership{Kind: ipc.OwnershipUnknown}
	if r.status.Error != nil || len(r.data) == 0 {
		return unknown
	}
	names := profileIDs(r.document)
	live, err := r.worker.processes.LiveProfiles(names)
	if err != nil {
		return unknown
	}
	known := &ipc.Ownership{Kind: ipc.OwnershipKnown, Revision: services.ContentHash(r.data), Profiles: make([]ipc.ProfileOwnership, len(names))}
	for i, name := range names {
		known.Profiles[i] = ipc.ProfileOwnership{Profile: name, OwnedLive: live[i]}
	}
	return known
}

// runRecord keeps one scoped run, never a history or executable data.
type runRecord struct {
	summary          ipc.RunResults
	original, failed []int
}

func (r *resident) beginResults(profile string, mode ipc.RunMode, original []int) {
	r.record = nil
	if r.active == 0 || r.scope == nil {
		return
	}
	snapshot := r.chain.StepResults()
	if original == nil {
		for _, step := range snapshot.Steps {
			if step.State != ipc.StepStateNotSelected {
				original = append(original, int(step.Index))
			}
		}
	}
	r.record = &runRecord{original: original, summary: ipc.RunResults{Run: r.active, Profile: profile,
		Revision: r.scope.revision, Account: r.scope.account, Mode: mode, Steps: snapshot.Steps}}
}

func (r *resident) refreshResults() {
	if r.chain != nil && r.record != nil {
		r.record.summary.Steps = r.chain.StepResults().Steps
	}
}

func (r *resident) finishResults(run ipc.RunID, outcome ipc.ChainOutcome, chain *launcher.Chain) {
	snapshot := chain.StepResults()
	broken := outcome.Kind == ipc.ChainOutcomeFailed &&
		(outcome.Reason == ipc.ChainFailureInternal || outcome.Reason == ipc.ChainFailureWorkerPanicked)
	if !snapshot.Complete || broken || r.record == nil || r.record.summary.Run != run {
		r.record = nil
		return
	}
	r.record.failed = snapshot.FailedIndices()
	r.record.summary.Steps = snapshot.Steps
	r.record.summary.Outcome = &outcome
	r.record.summary.RetryFailed = len(r.record.failed) > 0
}

// canTrust: only pages that list programs offer trust.
func canTrust(pages []string) bool { return len(pages) > 0 && strings.HasPrefix(pages[0], "Revisa ") }

// framePages delimits the exact displayed strings before hashing them.
func framePages(pages []string) []byte {
	out := binary.BigEndian.AppendUint64(nil, uint64(len(pages)))
	for _, page := range pages {
		out = binary.BigEndian.AppendUint64(out, uint64(len(page)))
		out = append(out, page...)
	}
	return out
}
