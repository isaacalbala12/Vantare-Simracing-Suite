package launcher

import (
	"errors"
	"slices"
	"sync"
	"time"

	"vantare/core/internal/ipc"
)

// DecisionTimeout es lo que dura contestable una pregunta.
const DecisionTimeout = 2 * time.Minute

var (
	ErrStaleQuestion       = errors.New("pregunta caducada")
	ErrInvalidAction       = errors.New("acción no ofrecida")
	ErrTrustRequiresEditor = errors.New("la confianza requiere el editor")
)

// clock es el tiempo transcurrido desde que se abrió la pregunta.
type clock func() time.Duration

type question struct {
	id       uint64
	actions  []ipc.LauncherAction
	clock    clock
	closing  bool
	selected ipc.LauncherAction
}

// pending es la única pregunta abierta: elección y caducidad bajo un bloqueo.
type pending struct {
	mu   sync.Mutex
	q    *question
	wake chan struct{}
}

func newPending() *pending { return &pending{wake: make(chan struct{}, 1)} }

func (p *pending) open(q *question) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.q = q
}

func (p *pending) close(q *question) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.q == q {
		p.q = nil
	}
}

func (p *pending) signal() {
	select {
	case p.wake <- struct{}{}:
	default:
	}
}

// commit es la respuesta comprobada.
func (p *pending) commit(id uint64, action ipc.LauncherAction, cancel *Cancellation) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	q := p.q
	if q == nil || q.id != id || q.selected != "" || q.clock() >= DecisionTimeout ||
		cancel.isShutdown() || cancel.Cancelled() && !q.closing {
		return ErrStaleQuestion
	}
	if !slices.Contains(q.actions, action) {
		return ErrInvalidAction
	}
	q.selected = action
	p.signal()
	return nil
}

// reply es la respuesta del buzón antiguo: se descarta si no encaja.
func (p *pending) reply(id uint64, action ipc.LauncherAction) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if q := p.q; q != nil && q.id == id && q.selected == "" && slices.Contains(q.actions, action) {
		q.selected = action
		p.signal()
	}
}

var errDecisionExpired = errors.New("decisión caducada; no se ha cerrado ninguna app")

// await espera la elección; una ya comprometida gana a parada y caducidad.
func (p *pending) await(q *question, cancel *Cancellation) (ipc.LauncherAction, error) {
	defer p.close(q)
	cancelled := cancel.done
	if q.closing {
		cancelled = nil
	}
	for {
		p.mu.Lock()
		action := q.selected
		switch {
		case action != "":
		case cancel.isShutdown() && q.closing:
			action = ipc.LauncherActionLeave
		case cancel.isShutdown() || !q.closing && cancel.Cancelled():
			action = ipc.LauncherActionCancel
		}
		elapsed := q.clock()
		if action != "" || elapsed >= DecisionTimeout {
			p.q = nil
			p.mu.Unlock()
			if action == "" {
				return "", errDecisionExpired
			}
			return action, nil
		}
		p.mu.Unlock()
		timer := time.NewTimer(DecisionTimeout - elapsed)
		select {
		case <-p.wake:
		case <-cancelled:
		case <-cancel.shutdown:
		case <-timer.C:
		}
		timer.Stop()
	}
}
