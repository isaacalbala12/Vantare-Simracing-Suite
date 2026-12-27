package testing

import (
	"encoding/json"

	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/ipc"
)

var errRejected = module.ErrRejected

// notes: una respuesta antigua sin comentario reutiliza el observado para la
// misma sesión de cuenta.
type notes struct {
	pending, observed string
	view              View
}

func (n *notes) observe(owner string, view View) {
	n.observed, n.view = "", View{}
	if owner != "" && n.pending == owner {
		n.observed, n.view = owner, view
	}
}

func (n *notes) previous(owner string, id string) *string {
	if owner == "" || owner != n.observed {
		return nil
	}
	for _, q := range n.view.Questionnaires {
		if q.ID == id {
			return q.Note
		}
	}
	return nil
}

// Module atiende testing.*, report.* (servidor) y draft.*.
type Module struct {
	notes  notes
	legacy legacy
	log    LogView
}

// LogView valida el registro de una vista previa y lo escribe para la pantalla.
type LogView func(*ipc.TriagePreview) (string, error)

// New crea el módulo sobre la carpeta de datos del Hub.
func New(data string, log LogView) *Module { return &Module{legacy: newLegacy(data), log: log} }

func (*Module) Methods() []string {
	return []string{"testing.answer", "testing.contribute", "testing.credit", "testing.noticeRead", "testing.refresh",
		"report.capture", "report.removeScreenshot", "report.prepare", "report.retryPrepare", "report.send",
		"draft.load", "draft.save", "draft.discard"}
}
func (*Module) Topics() []string { return nil }

// Request implementa [module.Module].
func (m *Module) Request(h module.Host, id uint32, method string, data json.RawMessage) (any, error) {
	p, err := decode(method, data)
	if err != nil {
		return nil, err
	}
	status := h.Status()
	var previous *string
	if method == "testing.answer" {
		previous = m.notes.previous(status.Owner(), p.ID)
	}
	command, err := intent(method, p, status.Access, previous)
	if err != nil {
		return nil, err
	}
	// Una sola operación a la vez: otra pantalla no reinicia la importación.
	if err := h.Ask(id, method, m.remote(method, command)); err != nil {
		return nil, err
	}
	m.notes.pending = status.Owner()
	m.legacy.begin(method)
	return nil, module.ErrLater
}

func (m *Module) remote(method string, command ipc.ServicesCommand) *module.Remote {
	return &module.Remote{Kind: "testing", Command: command, Done: func(h module.Host, value any, err error) (any, error) {
		if err != nil {
			return nil, err
		}
		reply, ok := value.(ipc.ServicesReply)
		if !ok {
			return nil, module.ErrRejected
		}
		next, err := m.legacy.complete(method, &reply)
		if err != nil {
			return nil, err
		}
		if next != nil {
			command, err := draftSave(h.Status().Access, *next, nil)
			if err != nil {
				return nil, err
			}
			return m.remote(method, command), nil
		}
		payload, err := m.complete(method, reply)
		if err != nil {
			return nil, err
		}
		switch p := payload.(type) {
		case module.Value[View]:
			m.notes.observe(h.Status().Owner(), p.Value)
		case module.Value[DraftView]:
			if method == "draft.load" || method == "draft.save" || method == "draft.discard" {
				p.Value.Legacy = m.legacy.state
				payload = p
			}
		}
		return payload, nil
	}}
}
