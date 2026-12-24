// Package notifications: los avisos los enseña Electron; aquí no se admiten.
package notifications

import (
	"encoding/json"

	"vantare/core/internal/hubhost/module"
)

// Accepted es la respuesta de notifications.test.
type Accepted struct {
	Accepted bool `json:"accepted"`
}

// Module atiende notifications.test.
type Module struct{}

func (Module) Methods() []string { return []string{"notifications.test"} }
func (Module) Topics() []string  { return nil }

func (Module) Request(_ module.Host, _ uint32, _ string, params json.RawMessage) (any, error) {
	if err := module.Decode(params, &struct{}{}, "method"); err != nil {
		return nil, err
	}
	return nil, module.ErrUnsupported
}
