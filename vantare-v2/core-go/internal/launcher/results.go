package launcher

import (
	"slices"

	"vantare/core/internal/ipc"
)

// StepLimit es el máximo de pasos con resultado.
const StepLimit = 128

// StepSnapshot es la foto de los pasos; solo completa permite ofrecer reintento.
type StepSnapshot struct {
	Steps    []ipc.StepResult
	Complete bool
	// lastTerminal es el último final por índice, aunque la pasada visible no llegase a él.
	lastTerminal []ipc.StepState
}

func newSnapshot(count int, selected []int) *StepSnapshot {
	if count == 0 || count > StepLimit {
		return nil
	}
	s := &StepSnapshot{Steps: make([]ipc.StepResult, count), lastTerminal: make([]ipc.StepState, count)}
	for i := range s.Steps {
		s.Steps[i].Index = uint16(i)
	}
	s.reset(selected)
	return s
}

func (s *StepSnapshot) reset(selected []int) {
	for i := range s.Steps {
		s.Steps[i].State = ipc.StepStateNotSelected
		if slices.Contains(selected, i) {
			s.Steps[i].State = ipc.StepStatePending
		}
	}
	s.Complete = false
}

// FailedIndices son los pasos cuyo último final fue un fallo.
func (s *StepSnapshot) FailedIndices() []int {
	var failed []int
	for i, state := range s.lastTerminal {
		if state == ipc.StepStateFailed {
			failed = append(failed, i)
		}
	}
	return failed
}

func (s *StepSnapshot) mark(index int, state ipc.StepState) {
	if index < 0 || index >= len(s.Steps) {
		return
	}
	step := &s.Steps[index]
	if step.State == ipc.StepStateNotSelected ||
		state == ipc.StepStateWaiting && (step.State == ipc.StepStateReady || step.State == ipc.StepStateFailed) {
		return
	}
	step.State = state
	if state == ipc.StepStateReady || state == ipc.StepStateFailed || state == ipc.StepStateCancelled {
		s.lastTerminal[index] = state
	}
}

func (s *StepSnapshot) finish(cancelled bool) {
	for i := range s.Steps {
		switch state := s.Steps[i].State; state {
		case ipc.StepStatePending, ipc.StepStateWaiting, ipc.StepStateLaunching:
			s.Steps[i].State = ipc.StepStateNotRun
			if cancelled && state != ipc.StepStatePending {
				s.Steps[i].State = ipc.StepStateCancelled
			}
		}
	}
	s.Complete = true
}
