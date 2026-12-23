package corelink

// Un efecto activo y esperas acotadas; sin reintento y sin registrar comandos.

import (
	"slices"
	"time"

	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/ipc"
)

const (
	responseTimeout = 30 * time.Second
	waitBudget      = 12 * time.Second
	priorities      = 5
)

type origin int

const (
	fromContinuation origin = 2
	fromUser         origin = 3
	fromBackground   origin = 4
)

type waiting struct {
	id       uint32
	command  any // ipc.ServicesCommand o Local
	accepted time.Time
}

type failure struct {
	id  uint32
	err *module.Error
}

type queue struct {
	active   uint32
	busy     bool
	barrier  bool
	waiting  [priorities]*waiting
	failures []failure
}

func canStart(accepted, now time.Time) bool { return now.Sub(accepted) < waitBudget }

func name(command any) string {
	c, _ := command.(ipc.ServicesCommand)
	return c.Command
}

func isBarrier(command any) bool {
	return name(command) == ipc.ServicesCommandLogout || name(command) == ipc.ServicesCommandAccountCancel
}

func (q *queue) len() int {
	n := 0
	if q.busy {
		n = 1
	}
	for _, w := range q.waiting {
		if w != nil {
			n++
		}
	}
	return n
}

func (q *queue) contains(id uint32) bool {
	return q.busy && q.active == id ||
		slices.ContainsFunc(q.waiting[:], func(w *waiting) bool { return w != nil && w.id == id }) ||
		slices.ContainsFunc(q.failures, func(f failure) bool { return f.id == id })
}

// submit reserva el hueco de su prioridad: Logout, AccountCancel, encadenado,
// manual y sondeo.
func (q *queue) submit(id uint32, command any, from origin, accepted time.Time) error {
	slot := int(from)
	switch name(command) {
	case ipc.ServicesCommandLogout:
		slot = 0
	case ipc.ServicesCommandAccountCancel:
		slot = 1
	}
	if q.len() >= priorities+1 || q.contains(id) || q.waiting[slot] != nil {
		return module.ErrBusy
	}
	if isBarrier(command) {
		q.invalidate()
	}
	q.waiting[slot] = &waiting{id, command, accepted}
	return nil
}

// invalidate rechaza lo que esperaba; un Logout en cola sigue valiendo aunque
// cambie la cuenta o el permiso.
func (q *queue) invalidate() {
	for i := 1; i < priorities; i++ {
		if w := q.waiting[i]; w != nil {
			q.failures = append(q.failures, failure{w.id, module.ErrDenied})
			q.waiting[i] = nil
		}
	}
}

func (q *queue) next(now time.Time) *waiting {
	if q.busy {
		return nil
	}
	for i := range q.waiting {
		w := q.waiting[i]
		if w == nil {
			continue
		}
		q.waiting[i] = nil
		if !canStart(w.accepted, now) {
			q.failures = append(q.failures, failure{w.id, module.ErrBusy})
			if isBarrier(w.command) {
				q.invalidate()
			}
			continue
		}
		q.active, q.busy, q.barrier = w.id, true, isBarrier(w.command)
		return w
	}
	return nil
}

func (q *queue) finish(id uint32) bool {
	if !q.busy || q.active != id {
		return false
	}
	q.busy = false
	// También se rechaza lo aceptado mientras la cuenta cambiaba, incluso si el
	// transporte falló después de un Logout quizá ejecutado.
	if q.barrier {
		q.invalidate()
	}
	return true
}

func (q *queue) failActive(id uint32, err *module.Error) {
	if q.finish(id) {
		q.failures = append(q.failures, failure{id, err})
	}
}

func (q *queue) cancel(id uint32) {
	for i, w := range q.waiting {
		if w != nil && w.id == id {
			q.waiting[i] = nil
			q.failures = append(q.failures, failure{id, module.ErrCoreUnavailable})
			return
		}
	}
}

func (q *queue) failAll() {
	if q.busy {
		q.busy = false
		q.failures = append(q.failures, failure{q.active, module.ErrCoreUnavailable})
	}
	for i, w := range q.waiting {
		if w != nil {
			q.waiting[i] = nil
			q.failures = append(q.failures, failure{w.id, module.ErrCoreUnavailable})
		}
	}
}

func (q *queue) failure() (failure, bool) {
	if len(q.failures) == 0 {
		return failure{}, false
	}
	f := q.failures[0]
	q.failures = append(q.failures[:0], q.failures[1:]...)
	return f, true
}
