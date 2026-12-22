package domain

import (
	"encoding/json"
	"fmt"
	"slices"

	"vantare/core/internal/jsonx"
)

type Units uint8

const (
	UnitsMetric Units = iota
	UnitsImperial
)

type Language uint8

const (
	LanguageEs Language = iota
	LanguageEn
)

// FormatPreferences son las unidades e idioma del usuario.
type FormatPreferences struct {
	Units    Units
	Language Language
}

// PerformanceLevel es la cadencia global de los overlays.
type PerformanceLevel string

const (
	PerformanceLevelMaximum  PerformanceLevel = "maximum"
	PerformanceLevelHigh     PerformanceLevel = "high"
	PerformanceLevelBalanced PerformanceLevel = "balanced" // por defecto
	PerformanceLevelEconomy  PerformanceLevel = "economy"
	PerformanceLevelMinimum  PerformanceLevel = "minimum"
)

var PerformanceLevels = []PerformanceLevel{
	PerformanceLevelMaximum, PerformanceLevelHigh, PerformanceLevelBalanced,
	PerformanceLevelEconomy, PerformanceLevelMinimum,
}

func (l *PerformanceLevel) UnmarshalJSON(data []byte) error {
	var s PerformanceLevel
	if err := json.Unmarshal(data, (*string)(&s)); err != nil {
		return err
	}
	if !slices.Contains(PerformanceLevels, s) {
		return fmt.Errorf("nivel de rendimiento desconocido: %q", s)
	}
	*l = s
	return nil
}

var performanceLabels = map[PerformanceLevel]string{
	PerformanceLevelMaximum: "Máximo", PerformanceLevelHigh: "Alto",
	PerformanceLevelBalanced: "Equilibrado", PerformanceLevelEconomy: "Ahorro",
	PerformanceLevelMinimum: "Mínimo",
}

func (l PerformanceLevel) Label() string { return performanceLabels[l] }

// PerformancePreferences: Widgets va por ID del documento activo; 0 = cada
// foto, ausencia = nivel global.
type PerformancePreferences struct {
	Level   PerformanceLevel  `json:"level"`
	Widgets map[string]uint16 `json:"widgets"`
}

func DefaultPerformancePreferences() PerformancePreferences {
	return PerformancePreferences{Level: PerformanceLevelBalanced, Widgets: map[string]uint16{}}
}

func (p *PerformancePreferences) setDefaults()       { *p = DefaultPerformancePreferences() }
func (p *PerformancePreferences) denyUnknownFields() {}
func (p *PerformancePreferences) UnmarshalJSON(data []byte) error {
	return strictUnmarshal(data, p)
}

// MarshalJSON trata el valor cero como el valor por defecto.
func (p PerformancePreferences) MarshalJSON() ([]byte, error) {
	if p.Level == "" {
		p.Level = PerformanceLevelBalanced
	}
	if p.Widgets == nil {
		p.Widgets = map[string]uint16{}
	}
	type plain PerformancePreferences
	return jsonx.Marshal(plain(p))
}

func (p PerformancePreferences) IsDefault() bool {
	return (p.Level == "" || p.Level == PerformanceLevelBalanced) && len(p.Widgets) == 0
}

func (p PerformancePreferences) Valid() bool {
	if len(p.Widgets) > 256 {
		return false
	}
	for id, hz := range p.Widgets {
		if id == "" || len(id) > 128 || !slices.Contains([]uint16{0, 1, 4, 5, 10, 15, 20, 30, 40, 60}, hz) {
			return false
		}
	}
	return true
}

// ShowIn: sesiones en las que se dibuja una instancia. Todas por defecto.
type ShowIn struct {
	Practice   bool `json:"practice"`
	Qualifying bool `json:"qualifying"`
	Race       bool `json:"race"`
}

func DefaultShowIn() ShowIn                       { return ShowIn{true, true, true} }
func (s ShowIn) IsAll() bool                      { return s == DefaultShowIn() }
func (s *ShowIn) setDefaults()                    { *s = DefaultShowIn() }
func (s *ShowIn) denyUnknownFields()              {}
func (s *ShowIn) UnmarshalJSON(data []byte) error { return strictUnmarshal(data, s) }

// Límites del frame de un widget.
const (
	MinWidth  float32 = 64
	MinHeight float32 = 32
	MaxWidth  float32 = 3840
	MaxHeight float32 = 2160
)

type Size struct {
	Width  jsonx.F32 `json:"width"`
	Height jsonx.F32 `json:"height"`
}

func (s *Size) denyUnknownFields() {}

// Ambos campos son obligatorios.
func (s *Size) UnmarshalJSON(data []byte) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	if fields["width"] == nil || fields["height"] == nil {
		return fmt.Errorf("tamaño incompleto")
	}
	return strictUnmarshal(data, s)
}

func (s Size) Valid() bool {
	finitePositive := func(v jsonx.F32) bool { return v > 0 && v-v == 0 }
	return finitePositive(s.Width) && finitePositive(s.Height)
}

func (s Size) Bounded() Size {
	return Size{
		min(max(s.Width, jsonx.F32(MinWidth)), jsonx.F32(MaxWidth)),
		min(max(s.Height, jsonx.F32(MinHeight)), jsonx.F32(MaxHeight)),
	}
}

// Geometry del frame común a Studio y pista.
type Geometry struct {
	Size         *Size `json:"size,omitempty"`
	AspectLocked bool  `json:"aspectLocked"`
}

func DefaultGeometry() Geometry                     { return Geometry{AspectLocked: true} }
func (g Geometry) IsDefault() bool                  { return g.Size == nil && g.AspectLocked }
func (g *Geometry) setDefaults()                    { *g = DefaultGeometry() }
func (g *Geometry) denyUnknownFields()              {}
func (g *Geometry) UnmarshalJSON(data []byte) error { return strictUnmarshal(data, g) }

// MotionPolicy: true reduce el movimiento.
type MotionPolicy bool

// SelectMotionPolicy: el valor explícito del layout gana a la apariencia.
func SelectMotionPolicy(layout *bool, legacy MotionPolicy) MotionPolicy {
	if layout != nil {
		return MotionPolicy(*layout)
	}
	return legacy
}

// CalendarInput es una salida concreta del calendario para los avisos.
type CalendarInput struct {
	ID         string
	Label      string
	StartsAtMs uint64
}
