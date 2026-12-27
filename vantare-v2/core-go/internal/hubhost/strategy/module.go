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
func (*Module) Methods() []string { return orders.Methods() }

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

var orders = module.Orders[*state]{
	"strategy.open": module.Plain(func(s *state, _ module.Call) (any, error) { return module.Reply(s.open()) }),
	"strategy.view": module.Plain(func(s *state, _ module.Call) (any, error) { return module.Reply(s.viewOpened()) }),
	"strategy.select": module.On(func(s *state, _ module.Call, p *selectParams) (any, error) {
		return module.Reply(s.selectStrategy(p.EventID, p.StrategyID, p.Revision))
	}),
	"strategy.create": module.On(func(s *state, c module.Call, p *createParams) (any, error) {
		return module.Reply(s.create(p, c.Now()))
	}),
	"strategy.confirm": module.On(func(s *state, _ module.Call, p *confirmParams) (any, error) {
		return module.Reply(s.confirm(p))
	}),
	"strategy.save": module.On(func(s *state, _ module.Call, p *revisionParams) (any, error) {
		return module.Reply(s.save(p.Revision))
	}),
	"strategy.discard": module.On(func(s *state, _ module.Call, p *revisionParams) (any, error) {
		return module.Reply(s.discard(p.Revision))
	}),
	"strategy.compute": module.On(func(s *state, _ module.Call, p *computeParams) (any, error) {
		return module.Reply(s.compute(p))
	}),
	"strategy.cancel": module.On(func(s *state, _ module.Call, p *cancelParams) (any, error) {
		return module.Reply(s.cancelCalculation(p.ComputeID))
	}),
	"strategy.moveBoundary": module.On(func(s *state, _ module.Call, p *boundaryParams) (any, error) {
		return module.Reply(s.edit(p.Revision, p.ComputeID, func(e *editing) error { return e.moveBoundary(p.Index, p.Lap) }))
	}),
	"strategy.moveStop": module.On(func(s *state, _ module.Call, p *moveParams) (any, error) {
		return module.Reply(s.edit(p.Revision, p.ComputeID, func(e *editing) error { return e.moveStop(p.Index, p.Delta) }))
	}),
	"strategy.setStopService": module.On(func(s *state, _ module.Call, p *stopParams) (any, error) {
		return module.Reply(s.edit(p.Revision, p.ComputeID, func(e *editing) error {
			return e.setStopService(p.Index, p.FuelLiters, p.VEPercent, p.ChangeTyres)
		}))
	}),
	"strategy.clearStopServices": module.On(func(s *state, _ module.Call, p *planParams) (any, error) {
		return module.Reply(s.edit(p.Revision, p.ComputeID, func(e *editing) error { e.clearStopServices(); return nil }))
	}),
	"strategy.recalculate": module.On(func(s *state, _ module.Call, p *planParams) (any, error) {
		return module.Reply(s.recalculate(p.Revision, p.ComputeID))
	}),
	"strategy.resetEdit": module.On(func(s *state, _ module.Call, p *planParams) (any, error) {
		return module.Reply(s.resetEdit(p.Revision, p.ComputeID))
	}),
	"strategy.compare": module.On(func(s *state, _ module.Call, p *planParams) (any, error) {
		return module.Reply(s.compare(p.Revision, p.ComputeID))
	}),
	"strategy.useComparison": module.On(func(s *state, _ module.Call, p *useParams) (any, error) {
		return module.Reply(s.useComparison(p.Revision, p.ComputeID, p.Stops))
	}),
	"strategy.pickFile": module.On(func(s *state, c module.Call, p *pickParams) (any, error) {
		return module.Reply(s.pickFile(c.ID, p.Mode, p.Revision, c.Now()))
	}),
	"strategy.accept": module.On(func(s *state, c module.Call, p *planParams) (any, error) {
		return module.Reply(s.accept(p.Revision, p.ComputeID, c.Now()))
	}),
	"strategy.unaccept": module.On(func(s *state, _ module.Call, p *revisionParams) (any, error) {
		return module.Reply(s.unaccept(p.Revision))
	}),
	"strategy.showAccepted": module.On(func(s *state, _ module.Call, p *revisionParams) (any, error) {
		return module.Reply(s.showAccepted(p.Revision))
	}),
	"strategy.export": module.On(func(s *state, _ module.Call, p *exportParams) (any, error) {
		return module.Reply(s.exportAsText(p.Revision, &p.Target))
	}),
	"strategy.exportFile": module.On(func(s *state, c module.Call, p *exportParams) (any, error) {
		return module.Reply(s.exportToFile(c.ID, p.Revision, p.Target, c.Now()))
	}),
}

// Request implementa [module.Module].
func (m *Module) Request(h module.Host, id uint32, method string, params json.RawMessage) (any, error) {
	run, err := orders.Read(method, params)
	if err != nil {
		return nil, err
	}
	if !m.serve(h) {
		return nil, module.ErrDenied
	}
	defer m.state.keep()
	return m.dispatch(id, method, func(s *state) (any, error) {
		return run(s, module.Call{Host: h, ID: id, Method: method})
	})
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
		payload, err = module.Reply(s.pickedFile(&selection, h.Now()))
	case m.job != nil:
		if s.ticket.export != nil {
			method = "strategy.exportFile"
		}
		s.ticket, err = nil, module.ErrBusy
	default:
		now := h.Now()
		work := func(s *state) (any, error) { return module.Reply(s.pickedFile(&selection, now)) }
		if s.ticket.export != nil {
			method = "strategy.exportFile"
			work = func(s *state) (any, error) {
				return module.Reply(s.pickedExport(&selection, now))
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
