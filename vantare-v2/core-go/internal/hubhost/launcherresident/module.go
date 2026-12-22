package launcherresident

import (
	"encoding/json"
	"fmt"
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

func (*Module) Methods() []string {
	return []string{"launcher.resident.get", "launcher.resident.answer", "launcher.resident.cancel",
		"launcher.resident.rehearse", "launcher.resident.retry", "launcher.resident.reviewOpen",
		"launcher.profile.removeChecked"}
}
func (*Module) Topics() []string { return []string{topic} }
func (*Module) Kinds() []string  { return []string{"reviewContentRequest", "reviewDecision"} }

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
	return h.Emit(topic, valueOf[View]{m.state.observe(account(h), h.Now())})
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
		return h.Emit(topic, valueOf[View]{*view})
	}
	return nil
}

// order decodifica el destino y encola.
func order[T any](params json.RawMessage, send func(*T) (launcher.Queued, error)) (any, error) {
	var request struct {
		Target T `json:"target"`
	}
	if err := module.Decode(params, &request, "method"); err != nil {
		return nil, err
	}
	queued, err := send(&request.Target)
	if err != nil {
		return nil, err
	}
	return valueOf[launcher.Queued]{queued}, nil
}

func (m *Module) Request(h module.Host, _ uint32, method string, params json.RawMessage) (any, error) {
	s, live := &m.state, h.Status().Live
	switch method {
	case "launcher.resident.get":
		if err := module.Decode(params, &struct{}{}, "method"); err != nil {
			return nil, err
		}
		view := emptyView()
		if !live {
			view = s.view(account(h), h.Now())
		}
		return valueOf[View]{view}, nil
	case "launcher.resident.answer":
		return order(params, func(t *AnswerTarget) (launcher.Queued, error) { return s.answer(account(h), t) })
	case "launcher.resident.cancel":
		return order(params, func(t *CancelTarget) (launcher.Queued, error) { return s.cancel(account(h), t) })
	case "launcher.resident.rehearse":
		return order(params, func(t *ProfileTarget) (launcher.Queued, error) { return s.rehearse(account(h), t) })
	case "launcher.resident.retry":
		return order(params, func(t *RetryTarget) (launcher.Queued, error) { return s.retry(account(h), t) })
	case "launcher.profile.removeChecked":
		return order(params, func(t *ProfileTarget) (launcher.Queued, error) { return s.remove(account(h), t) })
	case "launcher.resident.reviewOpen":
		var request struct {
			Target ReviewTarget `json:"target"`
		}
		if err := module.Decode(params, &request, "method"); err != nil {
			return nil, err
		}
		if live {
			return nil, module.ErrDenied
		}
		reply, err := s.openReview(account(h), request.Target)
		if err != nil {
			return nil, err
		}
		return valueOf[ticketReply]{reply}, nil
	}
	return nil, fmt.Errorf("launcher: unknown method %q", method)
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
