// Package transport: el estado del núcleo y el cierre de la ventana.
package transport

import (
	"encoding/json"

	"vantare/core/internal/hubhost/module"
)

// Value es la respuesta de core.get y el evento core.
type Value struct {
	Value module.CoreStatus `json:"value"`
}

// SimStatus es el evento simStatus.
type SimStatus struct {
	Live bool `json:"live"`
}

// Module atiende core.get y window.close.
type Module struct{}

func (Module) Methods() []string { return []string{"core.get", "window.close"} }
func (Module) Topics() []string  { return []string{"core", "simStatus"} }

func (Module) Request(h module.Host, _ uint32, method string, params json.RawMessage) (any, error) {
	if err := module.Decode(params, &struct{}{}, "method"); err != nil {
		return nil, err
	}
	if method == "window.close" {
		// Sin respuesta: llega closeRequested.
		if err := h.RequestClose(module.CloseWindow); err != nil {
			return nil, err
		}
		return nil, module.ErrLater
	}
	return Value{h.Status()}, nil
}

func (Module) Subscribe(h module.Host, topic string) error {
	if topic == "core" {
		return h.Emit(topic, Value{h.Status()})
	}
	return h.Emit(topic, SimStatus{h.Status().Live})
}
