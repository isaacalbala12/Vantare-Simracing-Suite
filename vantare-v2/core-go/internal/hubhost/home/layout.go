package home

import (
	"encoding/json"
	"math"

	"vantare/core/internal/hubhost/studio"
)

const (
	widgetLimit     = 128
	coordinateLimit = 32768
	canvasMin       = 64
	opacityMax      = 100
)

type Widget struct {
	Kind    studio.WidgetKind `json:"kind"`
	X       int32             `json:"x"`
	Y       int32             `json:"y"`
	W       uint32            `json:"w"`
	H       uint32            `json:"h"`
	Opacity uint8             `json:"opacity"` // porcentaje
}

// LayoutView son las cajas visibles del diseño; nunca sus ajustes.
type LayoutView struct {
	State   string   `json:"state"` // missing, protected, ready
	Width   uint32   `json:"width"`
	Height  uint32   `json:"height"`
	Widgets []Widget `json:"widgets"`
}

func emptyLayout(state string) LayoutView { return LayoutView{state, 1920, 1080, []Widget{}} }

type size struct {
	Width  *float64 `json:"width"`
	Height *float64 `json:"height"`
}

func within(low, high float64, values ...float64) bool {
	for _, v := range values {
		if !(v >= low && v <= high) {
			return false
		}
	}
	return true
}

func project(fields map[string]json.RawMessage) (LayoutView, bool) {
	view := emptyLayout("ready")
	if raw, ok := fields["canvasResolution"]; ok {
		var s size
		if json.Unmarshal(raw, &s) != nil || s.Width == nil || s.Height == nil || !within(canvasMin, coordinateLimit, *s.Width, *s.Height) {
			return view, false
		}
		view.Width, view.Height = uint32(math.Round(*s.Width)), uint32(math.Round(*s.Height))
	}
	var instances []json.RawMessage
	if json.Unmarshal(fields["instances"], &instances) != nil || instances == nil || len(instances) > widgetLimit {
		return view, false
	}
	for _, raw := range instances {
		var item struct {
			X        *float64 `json:"x"`
			Y        *float64 `json:"y"`
			Visible  *bool    `json:"visible"`
			Opacity  *float64 `json:"opacity"`
			Geometry struct {
				Size *size `json:"size"`
			} `json:"geometry"`
			Settings struct {
				Kind studio.WidgetKind `json:"kind"`
			} `json:"settings"`
		}
		if json.Unmarshal(raw, &item) != nil || item.X == nil || item.Y == nil || item.Settings.Kind == "" {
			continue
		}
		opacity := 1.0
		if item.Opacity != nil {
			opacity = *item.Opacity
		}
		natural, ok := studio.Defaults(item.Settings.Kind)
		if !ok || !within(-coordinateLimit, coordinateLimit, *item.X, *item.Y) || !within(0, 1, opacity) {
			continue
		}
		w, h := float64(natural.Size.Width), float64(natural.Size.Height)
		if s := item.Geometry.Size; s != nil {
			if s.Width == nil || s.Height == nil {
				continue
			}
			w, h = *s.Width, *s.Height
		}
		if !within(1, coordinateLimit, w, h) || (item.Visible != nil && !*item.Visible) {
			continue
		}
		view.Widgets = append(view.Widgets, Widget{item.Settings.Kind, int32(math.Round(*item.X)), int32(math.Round(*item.Y)),
			uint32(math.Round(w)), uint32(math.Round(h)), uint8(math.Round(opacity * opacityMax))})
	}
	return view, true
}

func (r *Reader) layout() LayoutView {
	if r.Document == nil {
		return emptyLayout("protected")
	}
	fields, exists, err := r.Document(r.Layout)
	switch {
	case err != nil:
		return emptyLayout("protected")
	case !exists:
		return emptyLayout("missing")
	}
	if view, ok := project(fields); ok {
		return view
	}
	return emptyLayout("protected")
}
