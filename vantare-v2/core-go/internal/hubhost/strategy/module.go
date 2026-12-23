package strategy

import (
	"encoding/json"
	"errors"
	"sync/atomic"
	"time"

	"vantare/core/internal/hubhost/module"
)

const pickedKind = "pickedStrategyFile"

// Module atiende strategy.*.
type Module struct {
	state  *state
	drafts *drafts
	// job es la operación sobre un archivo elegido que se está esperando.
	job      *fileJob
	running  atomic.Int32
	deadline time.Duration
	grace    time.Duration
}

// New crea el módulo sobre la carpeta de datos del Hub.
func New(files module.Files, dataDir string) *Module {
	s := newState(files, dataDir)
	writer := &drafts{root: dataDir}
	s.draft.writer = writer
	return &Module{state: s, drafts: writer, deadline: fileDeadline, grace: fileGrace}
}

// Methods implementa [module.Module].
func (*Module) Methods() []string {
	return []string{"strategy.open", "strategy.view", "strategy.select", "strategy.create", "strategy.confirm",
		"strategy.save", "strategy.discard", "strategy.compute", "strategy.cancel", "strategy.moveBoundary",
		"strategy.moveStop", "strategy.setStopService", "strategy.clearStopServices", "strategy.recalculate",
		"strategy.resetEdit", "strategy.pickFile", "strategy.accept", "strategy.unaccept", "strategy.showAccepted",
		"strategy.export", "strategy.exportFile"}
}

// Topics implementa [module.Module].
func (*Module) Topics() []string { return nil }

// Kinds implementa [module.Messenger].
func (*Module) Kinds() []string { return []string{pickedKind} }

// closing pregunta al anfitrión si hay un cierre pendiente; el usuario puede
// cancelarlo, así que no se recuerda.
func closing(h module.Host) bool {
	c, ok := h.(interface{ Closing() bool })
	return ok && c.Closing()
}

// serve sigue la cuenta y recoge el cálculo terminado; dice si se puede servir.
// Exige el derecho firmado access.strategy: la pantalla solo decide qué enseña.
func (m *Module) serve(h module.Host) bool {
	status := h.Status()
	a := status.Access
	ok := m.state.observe(status.AccountGeneration, status.Person, a.Verified && !a.Blocked && a.Strategy)
	// Con una operación aparte, el cálculo espera: su documento se perdería al
	// adoptar la copia.
	if m.job == nil {
		m.state.poll()
	}
	// Con un cierre pendiente no se atiende, pero tampoco se suelta nada.
	return ok && !closing(h)
}

// call es una petición ya leída.
type call func(s *state) (any, error)

func answer(value view, err error) (any, error) {
	if err != nil {
		return nil, err
	}
	return viewReply{value}, nil
}

// read lee los parámetros antes de mirar nada: una petición mal formada cierra
// la sesión.
func read[P any](params json.RawMessage, run func(*state, *P) (any, error)) (call, error) {
	p := new(P)
	if err := module.Decode(params, p, "method"); err != nil {
		return nil, err
	}
	return func(s *state) (any, error) { return run(s, p) }, nil
}

func parse(h module.Host, id uint32, method string, params json.RawMessage) (call, error) {
	type none = struct{}
	switch method {
	case "strategy.open":
		return read(params, func(s *state, _ *none) (any, error) { return answer(s.open()) })
	case "strategy.view":
		return read(params, func(s *state, _ *none) (any, error) { return answer(s.viewOpened()) })
	case "strategy.select":
		return read(params, func(s *state, p *selectParams) (any, error) {
			return answer(s.selectStrategy(p.EventID, p.StrategyID, p.Revision))
		})
	case "strategy.create":
		return read(params, func(s *state, p *createParams) (any, error) { return answer(s.create(p, h.Now())) })
	case "strategy.confirm":
		return read(params, func(s *state, p *confirmParams) (any, error) { return answer(s.confirm(p)) })
	case "strategy.save":
		return read(params, func(s *state, p *revisionParams) (any, error) { return answer(s.save(p.Revision)) })
	case "strategy.discard":
		return read(params, func(s *state, p *revisionParams) (any, error) { return answer(s.discard(p.Revision)) })
	case "strategy.compute":
		return read(params, func(s *state, p *computeParams) (any, error) { return answer(s.compute(p)) })
	case "strategy.cancel":
		return read(params, func(s *state, p *cancelParams) (any, error) { return answer(s.cancelCalculation(p.ComputeID)) })
	case "strategy.moveBoundary":
		return read(params, func(s *state, p *boundaryParams) (any, error) {
			return answer(s.edit(p.Revision, p.ComputeID, func(e *editing) error { return e.moveBoundary(p.Index, p.Lap) }))
		})
	case "strategy.moveStop":
		return read(params, func(s *state, p *moveParams) (any, error) {
			return answer(s.edit(p.Revision, p.ComputeID, func(e *editing) error { return e.moveStop(p.Index, p.Delta) }))
		})
	case "strategy.setStopService":
		return read(params, func(s *state, p *stopParams) (any, error) {
			return answer(s.edit(p.Revision, p.ComputeID, func(e *editing) error {
				return e.setStopService(p.Index, p.FuelLiters, p.VEPercent, p.ChangeTyres)
			}))
		})
	case "strategy.clearStopServices":
		return read(params, func(s *state, p *planParams) (any, error) {
			return answer(s.edit(p.Revision, p.ComputeID, func(e *editing) error { e.clearStopServices(); return nil }))
		})
	case "strategy.recalculate":
		return read(params, func(s *state, p *planParams) (any, error) { return answer(s.recalculate(p.Revision, p.ComputeID)) })
	case "strategy.resetEdit":
		return read(params, func(s *state, p *planParams) (any, error) { return answer(s.resetEdit(p.Revision, p.ComputeID)) })
	case "strategy.pickFile":
		return read(params, func(s *state, p *pickParams) (any, error) {
			return answer(s.pickFile(id, p.Mode, p.Revision, h.Now()))
		})
	case "strategy.accept":
		return read(params, func(s *state, p *planParams) (any, error) {
			return answer(s.accept(p.Revision, p.ComputeID, h.Now()))
		})
	case "strategy.unaccept":
		return read(params, func(s *state, p *revisionParams) (any, error) { return answer(s.unaccept(p.Revision)) })
	case "strategy.showAccepted":
		return read(params, func(s *state, p *revisionParams) (any, error) { return answer(s.showAccepted(p.Revision)) })
	case "strategy.export":
		return read(params, func(s *state, p *exportParams) (any, error) {
			text, err := s.exportAsText(p.Revision, &p.Target)
			if err != nil {
				return nil, err
			}
			return textReply{text}, nil
		})
	case "strategy.exportFile":
		return read(params, func(s *state, p *exportParams) (any, error) {
			value, err := s.exportToFile(id, p.Revision, p.Target, h.Now())
			if err != nil {
				return nil, err
			}
			return fileReply{value}, nil
		})
	}
	return nil, module.ErrRejected
}

// Request implementa [module.Module].
func (m *Module) Request(h module.Host, id uint32, method string, params json.RawMessage) (any, error) {
	run, err := parse(h, id, method, params)
	if err != nil {
		return nil, err
	}
	if !m.serve(h) {
		return nil, module.ErrDenied
	}
	defer m.state.keep()
	return m.dispatch(id, method, run)
}

// Message atiende la respuesta del proceso principal a un diálogo.
func (m *Module) Message(h module.Host, _ string, message json.RawMessage) error {
	var selection pickedFile
	if err := module.Decode(message, &selection, "kind"); err != nil {
		return err
	}
	defer m.state.keep()
	method := "strategy.pickFile"
	var payload any
	var err error
	switch s := m.state; {
	case !m.serve(h):
		// Quien no se puede servir tampoco puede tener un ticket.
		s.ticket, err = nil, module.ErrDenied
	case s.ticket == nil || s.ticket.id != selection.ID:
		payload, err = answer(s.pickedFile(&selection, h.Now()))
	case m.job != nil:
		if s.ticket.export != nil {
			method = "strategy.exportFile"
		}
		s.ticket, err = nil, module.ErrBusy
	default:
		now := h.Now()
		work := func(s *state) (any, error) { return answer(s.pickedFile(&selection, now)) }
		if s.ticket.export != nil {
			method = "strategy.exportFile"
			work = func(s *state) (any, error) {
				value, err := s.pickedExport(&selection, now)
				if err != nil {
					return nil, err
				}
				return fileReply{value}, nil
			}
		}
		if selection.Path == nil {
			payload, err = work(s)
		} else {
			// El ticket se gasta aquí: llegue o no la copia, no vale dos veces.
			started := func(held *ticket) func(*state) (any, error) {
				return func(s *state) (any, error) {
					s.ticket = held
					return work(s)
				}
			}(s.ticket)
			s.ticket = nil
			payload, err = m.aside(selection.ID, method, started, nil)
		}
		if errors.Is(err, module.ErrLater) {
			return nil
		}
	}
	return h.Reply(selection.ID, method, payload, err)
}

// Tick implementa [module.Ticker].
func (m *Module) Tick(h module.Host) error {
	m.serve(h)
	err := m.settle(h)
	m.recover(h.Now())
	m.state.keep()
	return err
}

// Close deja el borrador en disco, lo suelta y espera a que acabe el cálculo
// cancelado.
func (m *Module) Close() error {
	m.state.keep()
	m.state.retire()
	m.state.calc.close()
	m.drafts.close()
	return nil
}

var (
	_ module.Module    = (*Module)(nil)
	_ module.Messenger = (*Module)(nil)
	_ module.Ticker    = (*Module)(nil)
)
