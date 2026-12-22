package ipc

import (
	"encoding/json"
	"vantare/core/internal/jsonx"
)

type CanvasResolution struct {
	Width  jsonx.F32 `json:"width" required:"true"`
	Height jsonx.F32 `json:"height" required:"true"`
}

func (v *CanvasResolution) UnmarshalJSON(data []byte) error {
	type wire CanvasResolution
	return decodeObject(data, (*wire)(v), true)
}

type Layout struct {
	Version          uint32                     `json:"version" required:"true"`
	Instances        []Instance                 `json:"instances" required:"true"`
	ReducedMotion    *bool                      `json:"reducedMotion,omitzero"`
	Extensions       map[string]json.RawMessage `json:"extensions,omitempty"`
	CanvasResolution *CanvasResolution          `json:"canvasResolution,omitzero"`
	Preferences      LayoutPreferences          `json:"preferences"`
	Performance      LayoutPerformance          `json:"performance,omitzero"`
	HideOffTrack     bool                       `json:"hideOffTrack,omitempty"`
}

func (v *Layout) UnmarshalJSON(data []byte) error {
	type wire Layout
	return decodeObject(data, (*wire)(v), true)
}

type Instance struct {
	ID       string          `json:"id" required:"true"`
	X        jsonx.F32       `json:"x" required:"true"`
	Y        jsonx.F32       `json:"y" required:"true"`
	Visible  bool            `json:"visible"`
	ShowIn   json.RawMessage `json:"showIn,omitempty"`
	Opacity  jsonx.F32       `json:"opacity"`
	Geometry LayoutGeometry  `json:"geometry,omitzero"`
	Settings json.RawMessage `json:"settings" required:"true"`
	OffTrack OffTrack        `json:"offTrack,omitzero"`
}

func (v *Instance) UnmarshalJSON(data []byte) error {
	type wire Instance
	return decodeObject(data, (*wire)(v), true)
}

type OffTrack string

const (
	OffTrackInherit       OffTrack = "inherit"
	OffTrackAlwaysVisible OffTrack = "always_visible"
	OffTrackHide          OffTrack = "hide"
)

func (v *OffTrack) UnmarshalJSON(data []byte) error {
	return decodeEnum(data, v, "", OffTrackInherit, OffTrackAlwaysVisible, OffTrackHide)
}
