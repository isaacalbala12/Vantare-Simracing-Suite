package launcherresident

import (
	"encoding/json"
	"time"

	"vantare/core/internal/hubhost/launcher"
	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/ipc"
)

const topic = "launcherResident"

// Module atiende launcher.resident.*, launcher.profile.removeChecked, su tema y
// los mensajes de revisión del proceso principal.
type Module struct{ state state }

// New observa al residente del documento path.
func New(path string) *Module {
	return &Module{state{path: path, wall: func() uint64 { return uint64(time.Now().UnixMilli()) }}}
}

func (*Module) Methods() []string { return orders.Methods() }
func (*Module) Topics() []string  { return []string{topic} }
func (*Module) Kinds() []string   { return []string{"reviewContentRequest", "reviewDecision"} }

func account(h module.Host) *ipc.AccountObservation {
	if value, ok := h.AccountObservation().(ipc.AccountObservation); ok {
		return &value
	}
	return nil
}

// En pista no se observa ni se revisa nada.
func (m *Module) Subscribe(h module.Host, _ string) error {
	if h.Status().Live {
		m.state.reset()
		return nil
	}
	return h.Emit(topic, module.ValueOf(m.state.observe(account(h), h.Now())))
}

func (m *Module) Tick(h module.Host) error {
	live := h.Status().Live
	if live {
		m.state.review = review{}
	}
	if live || !h.Subscribed(topic) {
		m.state.reset()
		return nil
	}
	if view := m.state.changed(account(h), h.Now()); view != nil {
		return h.Emit(topic, module.ValueOf(*view))
	}
	return nil
}

type targeted[T any] struct {
	Target T `json:"target"`
}

// order encola una orden sobre su destino.
func order[T any](send func(*state, *ipc.AccountObservation, *T) (launcher.Queued, error)) module.Order[*Module] {
	return module.On(func(m *Module, c module.Call, p *targeted[T]) (any, error) {
		return module.Reply(send(&m.state, account(c), &p.Target))
	})
}

var orders = module.Orders[*Module]{
	"launcher.resident.get": module.Plain(func(m *Module, c module.Call) (any, error) {
		if c.Status().Live {
			return module.Reply(emptyView(), nil)
		}
		return module.Reply(m.state.view(account(c), c.Now()), nil)
	}),
	"launcher.resident.answer":       order((*state).answer),
	"launcher.resident.cancel":       order((*state).cancel),
	"launcher.resident.rehearse":     order((*state).rehearse),
	"launcher.resident.retry":        order((*state).retry),
	"launcher.profile.removeChecked": order((*state).remove),
	"launcher.resident.reviewOpen": module.On(func(m *Module, c module.Call, p *targeted[ReviewTarget]) (any, error) {
		if c.Status().Live {
			return nil, module.ErrDenied
		}
		return module.Reply(m.state.openReview(account(c), p.Target))
	}),
}

func (m *Module) Request(h module.Host, id uint32, method string, params json.RawMessage) (any, error) {
	return orders.Request(m, h, id, method, params)
}

func (m *Module) Message(h module.Host, kind string, message json.RawMessage) error {
	var failure reviewFailure
	switch kind {
	case "reviewContentRequest":
		var request ticketReply
		if err := module.Decode(message, &request, "kind"); err != nil {
			return err
		}
		failure = failureUnavailable
		if !h.Status().Live {
			var content reviewContent
			if content, failure = m.state.content(account(h), request.Ticket, h.Now()); failure == "" {
				return h.Send("reviewContent", content)
			}
		}
	default:
		var decision reviewDecision
		if err := module.Decode(message, &decision, "kind"); err != nil {
			return err
		}
		failure = failureUnavailable
		if !h.Status().Live {
			failure = m.state.decide(account(h), &decision, h.Now())
		}
		if failure == "" {
			return nil
		}
	}
	return h.Send("reviewFailure", reason[reviewFailure]{failure})
}
