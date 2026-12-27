// Package window: minimizar y maximizar. Los ejecuta Electron antes de reenviar
// nada; si llegan aquí, no se admiten.
package window

import (
	"encoding/json"

	"vantare/core/internal/hubhost/module"
)

// Accepted es la respuesta de las dos órdenes.
type Accepted struct {
	Accepted bool `json:"accepted"`
}

// State es el evento windowState.
type State struct {
	Maximized bool `json:"maximized"`
}

// Module atiende window.*.
type Module struct{}

func (Module) Methods() []string { return []string{"window.minimize", "window.toggleMaximize"} }
func (Module) Topics() []string  { return []string{"windowState"} }

func (Module) Request(_ module.Host, _ uint32, _ string, params json.RawMessage) (any, error) {
	if err := module.Decode(params, &struct{}{}, "method"); err != nil {
		return nil, err
	}
	return nil, module.ErrUnsupported
}
