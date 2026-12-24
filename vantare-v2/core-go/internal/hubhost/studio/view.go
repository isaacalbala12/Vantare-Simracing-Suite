// Package studio es el estudio de overlays: la galería de widgets y la edición
// de la disposición guardada, con deshacer y rehacer (ADR 0109).
package studio

import (
	"vantare/core/internal/domain"
	"vantare/core/internal/hubhost/settings"
	"vantare/core/internal/ipc"
	"vantare/core/internal/jsonx"
)

// Límites del contrato con la interfaz.
const (
	InstanceLimit = 256
	HistoryLimit  = 50
	OpacityMin    = 20
	OpacityMax    = 100
	SizeLimit     = 32768

	minWidth, minHeight = 64.0, 32.0
	maxWidth, maxHeight = 3840.0, 2160.0
	nudgeLimit          = 100_000.0
)

// State dice si la disposición se puede editar.
type State string

const (
	Missing            State = "missing"
	Protected          State = "protected"
	MonitorUnavailable State = "monitorUnavailable"
	Ready              State = "ready"
)

// Coordinate es una medida finita que cabe en f32.
type Coordinate = jsonx.F64

// OverlaySize es el tamaño de un overlay o de un monitor.
type OverlaySize struct {
	Width  Coordinate `json:"width"`
	Height Coordinate `json:"height"`
}

// ShowIn son las sesiones en las que se ve.
type ShowIn struct {
	Practice   bool `json:"practice"`
	Qualifying bool `json:"qualifying"`
	Race       bool `json:"race"`
}

// CanvasView es el lienzo: el del monitor o el que eligió el usuario.
type CanvasView struct {
	Width  Coordinate `json:"width"`
	Height Coordinate `json:"height"`
	Source string     `json:"source"` // monitor o custom
}

// FrequencyView es la cadencia guardada y la que se aplica.
type FrequencyView struct {
	OverrideHz *uint16                   `json:"overrideHz"`
	AppliedHz  uint16                    `json:"appliedHz"`
	Source     string                    `json:"source"` // level, override o snapshot
	Level      settings.PerformanceLevel `json:"level"`
}

// Instance es un overlay de la disposición, en coordenadas del lienzo.
type Instance struct {
	ID              string                 `json:"id"`
	Kind            WidgetKind             `json:"kind"`
	Settings        *domain.WidgetSettings `json:"settings"`
	Frequency       FrequencyView          `json:"frequency"`
	Visible         bool                   `json:"visible"`
	Locked          bool                   `json:"locked"`
	Opacity         uint8                  `json:"opacity"`
	ShowIn          ShowIn                 `json:"showIn"`
	OffTrack        string                 `json:"offTrack"` // inherit, alwaysVisible o hide
	Size            OverlaySize            `json:"size"`
	X               Coordinate             `json:"x"`
	Y               Coordinate             `json:"y"`
	SizeMode        string                 `json:"sizeMode"` // auto o explicit
	AspectLocked    bool                   `json:"aspectLocked"`
	CanvasPlacement string                 `json:"canvasPlacement"` // inside u outside
}

// View es lo que ve la interfaz.
type View struct {
	State     State        `json:"state"`
	Revision  string       `json:"revision"`
	Instances []Instance   `json:"instances"`
	Catalog   []Info       `json:"catalog"`
	Showing   bool         `json:"showing"`
	Plan      string       `json:"plan"`
	CanUndo   bool         `json:"canUndo"`
	CanRedo   bool         `json:"canRedo"`
	Canvas    *CanvasView  `json:"canvas"`
	Monitor   *OverlaySize `json:"monitor"`
}

func unavailable(state State, access *ipc.CatalogAccess) View {
	v := View{
		State: state, Revision: "0000000000000000000000000000000000000000000000000000000000000000",
		Instances: []Instance{}, Catalog: make([]Info, len(CatalogKinds)), Plan: "unverified",
	}
	for i, kind := range CatalogKinds {
		v.Catalog[i] = kind.Info(access)
	}
	if access != nil {
		v.Plan = string(*access)
		if *access == ipc.CatalogAccessLaunchV1 {
			v.Plan = "launch"
		}
	}
	return v
}
