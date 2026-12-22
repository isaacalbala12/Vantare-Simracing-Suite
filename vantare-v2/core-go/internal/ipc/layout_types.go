package ipc

import "vantare/core/internal/jsonx"

type LayoutPreferences struct {
	Units    string `json:"units" required:"true"`
	Language string `json:"language" required:"true"`
}

type LayoutPerformance struct {
	WidgetHz uint16 `json:"widgetHz"`
}

type LayoutGeometry struct {
	Size *LayoutSize `json:"size,omitempty"`
}

type LayoutSize struct {
	Width  jsonx.F32 `json:"width" required:"true"`
	Height jsonx.F32 `json:"height" required:"true"`
}
