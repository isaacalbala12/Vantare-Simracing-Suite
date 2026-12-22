package supervisor

import (
	"math"
	"slices"

	"vantare/core/internal/ipc"
)

// The execution ring of the resident status: bounded, never consumed by readers
// and with sequences that are never reused.
const (
	eventLimit  = 32
	statusLimit = 128 * 1024
)

func newExecutionStatus(instance ipc.ResidentInstance) *ipc.ExecutionStatus {
	return &ipc.ExecutionStatus{
		Instance: instance,
		Capabilities: []ipc.Capability{ipc.CapabilityTypedTerminal, ipc.CapabilityRevisionCheckedLaunch, ipc.CapabilityCheckedAnswer,
			ipc.CapabilityCheckedControl, ipc.CapabilityStepResultsRetry, ipc.CapabilityLiveProfileOwnership},
		FirstRetainedSeq: 1,
		Events:           []ipc.ExecutionEvent{},
	}
}

// nextSeq is zero when the sequence is exhausted.
func nextSeq(s *ipc.ExecutionStatus) ipc.RunID {
	if len(s.Events) == 0 {
		return 1
	}
	last := s.Events[len(s.Events)-1].Seq
	if last == math.MaxUint64 {
		return 0
	}
	return last + 1
}

// canStart reports room for a start and its terminal event.
func canStart(s *ipc.ExecutionStatus) bool {
	next := nextSeq(s)
	return next != 0 && next != math.MaxUint64
}

func recordEvent(s *ipc.ExecutionStatus, kind ipc.EventKind) ipc.RunID {
	seq := nextSeq(s)
	if seq == 0 {
		return 0
	}
	if len(s.Events) == eventLimit {
		s.Events = slices.Delete(s.Events, 0, 1)
	}
	s.Events = append(s.Events, ipc.ExecutionEvent{Seq: seq, Kind: kind})
	s.FirstRetainedSeq = s.Events[0].Seq
	return seq
}

func beginRun(s *ipc.ExecutionStatus) ipc.RunID {
	if !canStart(s) {
		return 0
	}
	return recordEvent(s, ipc.EventKind{Kind: ipc.EventKindStarted, Run: nextSeq(s)})
}

func acceptLaunch(s *ipc.ExecutionStatus, request ipc.RequestID) ipc.RunID {
	if !canStart(s) {
		return 0
	}
	receipt := ipc.LaunchReceipt{Kind: ipc.LaunchReceiptAccepted, Run: nextSeq(s)}
	return recordEvent(s, ipc.EventKind{Kind: ipc.EventKindReceived, Request: request, ReceivedReceipt: receipt})
}

func acceptOrder(s *ipc.ExecutionStatus, request ipc.RequestID) ipc.RunID {
	if !canStart(s) {
		return 0
	}
	receipt := ipc.OrderReceipt{Kind: ipc.OrderReceiptAccepted, Run: nextSeq(s)}
	return recordEvent(s, ipc.EventKind{Kind: ipc.EventKindOrderReceived, Request: request, OrderReceivedReceipt: receipt})
}

func containsRequest(s *ipc.ExecutionStatus, request ipc.RequestID) bool {
	return slices.ContainsFunc(s.Events, func(e ipc.ExecutionEvent) bool {
		// Only received/removal events carry a request.
		return e.Kind.Kind != ipc.EventKindStarted && e.Kind.Kind != ipc.EventKindFinished && e.Kind.Request == request
	})
}

// retainedTerminal reports that run ended with outcome and nothing started later.
func retainedTerminal(s *ipc.ExecutionStatus, run ipc.RunID, outcome ipc.ChainOutcome) bool {
	found := false
	for _, e := range s.Events {
		var started ipc.RunID
		switch k := e.Kind; {
		case k.Kind == ipc.EventKindFinished:
			found = found || k.Run == run && k.FinishedOutcome == outcome
		case k.Kind == ipc.EventKindStarted:
			started = k.Run
		case k.Kind == ipc.EventKindReceived && k.ReceivedReceipt.Kind == ipc.LaunchReceiptAccepted:
			started = k.ReceivedReceipt.Run
		case k.Kind == ipc.EventKindOrderReceived && k.OrderReceivedReceipt.Kind == ipc.OrderReceiptAccepted:
			started = k.OrderReceivedReceipt.Run
		}
		if started > run {
			return false
		}
	}
	return found
}
