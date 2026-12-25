package studio

import (
	"os"

	"vantare/core/internal/hubhost/module"
)

// El diálogo «Publicar en OBS» pregunta si la ventana está abierta. Como la del
// monitor, va por el canal propio del proceso principal, fuera del contrato.
const obsKind = "studioObsRequest"

type obsAnswer struct {
	// Running: la ventana que captura OBS existe.
	Running bool `json:"running"`
	// Engine: el supervisor no ha apagado el motor de overlays.
	Engine bool `json:"engine"`
}

func (m *Module) obsStatus(h module.Host) error {
	engine := os.Getenv("VANTARE_SIN_MOTOR") == ""
	return h.Send("studioObs", obsAnswer{Running: engine && m.OBSWindow != nil && m.OBSWindow(), Engine: engine})
}
