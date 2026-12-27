package strategy

// Un archivo que elige el usuario puede estar en una red o solo en la nube, y
// tocarlo puede tardar minutos. Lo que lo toca corre aparte, sobre una copia del
// estado que solo se adopta si llega a tiempo: la sesión nunca espera por él.

import (
	"time"

	"vantare/core/internal/guard"
	"vantare/core/internal/hubhost/module"
)

// fileGrace es lo que la sesión espera antes de seguir: un disco normal
// contesta dentro y no cambia nada. Las pruebas lo suben, porque el suyo va
// cargado.
var fileGrace = 100 * time.Millisecond

const (
	fileDeadline = 10 * time.Second
	// fileJobs acota las operaciones colgadas que aún no han vuelto.
	fileJobs = 4
)

// fileJob es la operación en curso.
type fileJob struct {
	// method vacío: nadie espera respuesta.
	id         uint32
	method     string
	person     string
	generation *string
	deadline   time.Time
	done       chan fileDone
	// late responde si no llega; nil: el archivo no se puede usar.
	late func() (any, error)
}

type fileDone struct {
	state   state
	payload any
	err     error
	ran     bool // false: la operación cayó y su copia no vale
}

// aside corre work aparte. Devuelve su resultado si es inmediato y
// module.ErrLater si hay que esperarlo en Tick.
func (m *Module) aside(id uint32, method string, work func(*state) (any, error), late func() (any, error)) (any, error) {
	if m.running.Load() >= fileJobs {
		return giveUp(late)
	}
	j := &fileJob{id: id, method: method, person: m.state.person, generation: m.state.generation,
		deadline: time.Now().Add(m.deadline), done: make(chan fileDone, 1), late: late}
	fork := *m.state
	m.running.Add(1)
	guard.Go("archivo de estrategia", func() {
		var r fileDone
		defer func() {
			m.running.Add(-1)
			r.state = fork
			j.done <- r
		}()
		r.payload, r.err = work(&fork)
		r.ran = true
	})
	select {
	case r := <-j.done:
		return m.land(j, r)
	case <-time.After(m.grace):
		m.job = j
		return nil, module.ErrLater
	}
}

func giveUp(late func() (any, error)) (any, error) {
	if late != nil {
		return late()
	}
	return nil, errFileUnavailable
}

// stale: ya no está quien lo pidió.
func (j *fileJob) stale(s *state) bool {
	return s.person != j.person || j.person == "" && !sameText(s.generation, j.generation)
}

// land adopta la copia, salvo lo que la sesión ha seguido llevando.
func (m *Module) land(j *fileJob, r fileDone) (any, error) {
	s := m.state
	switch {
	case j.stale(s):
		return nil, module.ErrDenied
	case !r.ran:
		return nil, errFileUnavailable
	}
	next := r.state
	next.generation, next.person, next.ticket = s.generation, s.person, s.ticket
	next.draft.last = draftKey{}
	*s = next
	s.sent.seen(s.path, s.observed)
	return r.payload, r.err
}

// settle contesta la operación en curso si ha llegado o ha agotado su plazo. Lo
// que llegue después se queda en su canal y se descarta.
func (m *Module) settle(h module.Host) error {
	j := m.job
	if j == nil {
		return nil
	}
	var payload any
	var err error
	select {
	case r := <-j.done:
		payload, err = m.land(j, r)
	default:
		switch {
		case j.stale(m.state):
			err = module.ErrDenied
		case time.Now().Before(j.deadline):
			return nil
		default:
			payload, err = giveUp(j.late)
		}
	}
	m.job = nil
	if j.method == "" {
		return nil
	}
	return h.Reply(j.id, j.method, payload, err)
}

// dispatch corre run aquí o aparte según toque un archivo elegido.
func (m *Module) dispatch(id uint32, method string, run func(*state) (any, error)) (any, error) {
	if m.job != nil {
		// Solo se puede mirar lo que ya está en memoria.
		if method != "strategy.view" {
			return nil, module.ErrBusy
		}
		return run(m.state)
	}
	s := m.state
	chosen := s.path != s.primary()
	var late func() (any, error)
	switch method {
	case "strategy.open":
		if s.dirty() {
			break
		}
		if loaded := s.peekDraft(); loaded != nil && loaded.kept != nil && loaded.kept.path != "" {
			chosen = true
			// El borrador está entero aquí: si su archivo no contesta, se abre
			// sin él y guardar dirá el conflicto.
			late = func() (any, error) {
				s.adoptDraft(loaded.kept, false)
				return module.Reply(s.view(), nil)
			}
		}
	case "strategy.select", "strategy.save", "strategy.discard":
	default:
		chosen = false
	}
	if !chosen {
		return run(s)
	}
	payload, err := m.aside(id, method, run, late)
	s.draft.loaded = nil
	return payload, err
}

// recover restaura el borrador que antes no se dejaba leer.
func (m *Module) recover(now time.Time) {
	if m.job != nil {
		return
	}
	kept := m.state.recoverable(now)
	switch {
	case kept == nil:
	case kept.path == "":
		m.state.adoptDraft(kept, true)
	default:
		_, _ = m.aside(0, "", func(s *state) (any, error) {
			s.adoptDraft(kept, true)
			return nil, nil
		}, func() (any, error) {
			m.state.adoptDraft(kept, false)
			return nil, nil
		})
	}
}
