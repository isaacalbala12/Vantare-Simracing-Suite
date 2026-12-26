package studio

import (
	"encoding/json"

	"vantare/core/internal/hubhost/module"
)

// El proceso principal pregunta dónde está el monitor del lienzo para abrir
// encima la ventana de "Colocar en pantalla". No es una petición: la pantalla
// no puede pedirlo ni recibe la respuesta.
const monitorKind = "studioMonitorRequest"

// PlaceMonitor es el monitor en las unidades lógicas de los overlays.
type PlaceMonitor struct {
	X      Coordinate `json:"x"`
	Y      Coordinate `json:"y"`
	Width  Coordinate `json:"width"`
	Height Coordinate `json:"height"`
}

type monitorAnswer struct {
	Monitor *PlaceMonitor `json:"monitor"`
}

// Kinds implementa [module.Messenger].
func (*Module) Kinds() []string { return []string{monitorKind, obsKind} }

// Message contesta con el monitor del lienzo, o null si no hay diseño que abrir.
func (m *Module) Message(h module.Host, kind string, message json.RawMessage) error {
	if err := module.Decode(message, &struct{}{}, "kind"); err != nil {
		return err
	}
	if kind == obsKind {
		return m.obsStatus(h)
	}
	var found *PlaceMonitor
	if o, err := m.open(); err == nil {
		found = &PlaceMonitor{Coordinate(o.monitor.X), Coordinate(o.monitor.Y),
			Coordinate(o.monitor.Width), Coordinate(o.monitor.Height)}
	}
	return h.Send("studioMonitor", monitorAnswer{found})
}
