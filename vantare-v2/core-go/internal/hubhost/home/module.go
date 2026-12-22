package home

import (
	"encoding/json"

	"vantare/core/internal/hubhost/module"
)

type viewMessage struct {
	Value View `json:"value"`
}

// Module atiende home.get y el tema "home".
type Module struct {
	Reader  Reader
	Photos  Photos
	watcher watcher
}

func (*Module) Methods() []string { return []string{"home.get"} }
func (*Module) Topics() []string  { return []string{"home"} }

func (m *Module) sim(h module.Host, active bool) Sim {
	return m.watcher.status(m.Photos, active, h.Status().Live, h.Now())
}

func (m *Module) Request(h module.Host, _ uint32, _ string, params json.RawMessage) (any, error) {
	if err := module.Decode(params, &struct{}{}, "method"); err != nil {
		return nil, err
	}
	return viewMessage{m.Reader.View(m.sim(h, h.Subscribed("home")))}, nil
}

func (m *Module) Subscribe(h module.Host, _ string) error {
	return h.Emit("home", viewMessage{m.Reader.View(m.sim(h, true))})
}

func (m *Module) Tick(h module.Host) error {
	active := h.Subscribed("home") && !h.Status().Live
	if v := m.Reader.Changed(active, h.Now(), m.sim(h, active)); v != nil {
		return h.Emit("home", viewMessage{*v})
	}
	return nil
}
