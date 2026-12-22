package domain

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"vantare/core/internal/jsonx"
)

// WidgetKind es un widget del producto.
type WidgetKind uint8

const (
	WidgetKindStandings WidgetKind = iota
	WidgetKindRadar
	WidgetKindPedals
	WidgetKindDelta
	WidgetKindCarDamageVisual
	WidgetKindInputTelemetry
	WidgetKindMulticlassRelative
	WidgetKindBroadcastTower
	WidgetKindDeltaTrace
	WidgetKindTrackMap
	WidgetKindTrackWeather
	WidgetKindCarDamageNumbers
	WidgetKindHeadToHead
	WidgetKindFuelStrategy
	WidgetKindPedalsTelemetry
	WidgetKindRelative
	WidgetKindRacingFlags
	WidgetKindFastestLap
	WidgetKindSessionAlerts
)

var widgetKinds = [...]struct{ name, label string }{
	{"standings", "Standings"},
	{"radar", "Radar"},
	{"pedals", "Pedales"},
	{"delta", "Delta"},
	{"car-damage-visual", "Daños del coche"},
	{"input-telemetry", "Telemetría de entrada"},
	{"multiclass-relative", "Relative multiclase"},
	{"broadcast-tower", "Torre de posiciones"},
	{"delta-trace", "Historial de delta"},
	{"track-map", "Mapa del circuito"},
	{"track-weather", "Tiempo en pista"},
	{"car-damage-numbers", "Daños detallados"},
	{"head-to-head", "Cara a cara"},
	{"fuel-strategy", "Fuel y stint"},
	{"pedals-telemetry", "Telemetría de pedales"},
	{"relative", "Relative"},
	{"racing-flags", "Banderas"},
	{"fastest-lap", "Vuelta rápida"},
	{"session-alerts", "Avisos de sesión"},
}

// AllWidgetKinds son todos, en el orden de declaración.
func AllWidgetKinds() []WidgetKind {
	out := make([]WidgetKind, len(widgetKinds))
	for i := range out {
		out[i] = WidgetKind(i)
	}
	return out
}

// WidgetCatalog son los que ofrece el producto, en su orden.
var WidgetCatalog = []WidgetKind{
	WidgetKindStandings, WidgetKindRelative, WidgetKindDelta, WidgetKindPedals,
	WidgetKindMulticlassRelative, WidgetKindRadar, WidgetKindInputTelemetry, WidgetKindDeltaTrace,
	WidgetKindPedalsTelemetry, WidgetKindTrackMap, WidgetKindTrackWeather, WidgetKindRacingFlags,
	WidgetKindFastestLap, WidgetKindHeadToHead, WidgetKindBroadcastTower, WidgetKindCarDamageVisual,
	WidgetKindFuelStrategy, WidgetKindSessionAlerts,
}

// Name es el identificador persistido; Label, el nombre de producto.
func (k WidgetKind) Name() string  { return widgetKinds[k].name }
func (k WidgetKind) Label() string { return widgetKinds[k].label }

func ParseWidgetKind(name string) (WidgetKind, bool) {
	i := slices.IndexFunc(AllWidgetKinds(), func(k WidgetKind) bool { return k.Name() == name })
	return WidgetKind(max(i, 0)), i >= 0
}

// SettingsValue son los ajustes de un widget concreto, siempre por valor
// (StandingsSettings, RadarSettings…).
type SettingsValue interface {
	Kind() WidgetKind
	normalized() SettingsValue
}

// WidgetSettings es el enum etiquetado de ajustes: {"kind":"standings",…}.
type WidgetSettings struct{ Value SettingsValue }

func (w WidgetSettings) Kind() WidgetKind           { return w.Value.Kind() }
func (w WidgetSettings) Normalized() WidgetSettings { return WidgetSettings{w.Value.normalized()} }

func (w WidgetSettings) MarshalJSON() ([]byte, error) {
	if w.Value == nil {
		return nil, errors.New("ajustes de widget sin valor")
	}
	body, err := jsonx.Marshal(w.Value)
	if err != nil {
		return nil, err
	}
	out := []byte(`{"kind":"` + w.Value.Kind().Name() + `"`)
	if !bytes.Equal(body, []byte("{}")) {
		out = append(out, ',')
	}
	return append(out, body[1:]...), nil
}

func (w *WidgetSettings) UnmarshalJSON(data []byte) error {
	if err := jsonx.Validate(data); err != nil {
		return err
	}
	tag, repeated, err := objectFields(data)
	if err != nil {
		return err
	}
	if repeated["kind"] {
		return errors.New("campo repetido: kind")
	}
	var name string
	if err := json.Unmarshal(tag["kind"], &name); err != nil {
		return fmt.Errorf("kind: %w", err)
	}
	kind, ok := ParseWidgetKind(name)
	if !ok {
		return fmt.Errorf("widget desconocido: %q", name)
	}
	value, err := DecodeSettings(kind, data)
	if err != nil {
		return err
	}
	w.Value = value
	return nil
}

// DecodeSettings lee los ajustes sin etiqueta de un tipo conocido.
func DecodeSettings(kind WidgetKind, data []byte) (SettingsValue, error) {
	switch kind {
	case WidgetKindStandings:
		return decodeAs[StandingsSettings](data)
	case WidgetKindRadar:
		return decodeAs[RadarSettings](data)
	case WidgetKindPedals:
		return decodeAs[PedalsSettings](data)
	case WidgetKindDelta:
		return decodeAs[DeltaSettings](data)
	case WidgetKindCarDamageVisual:
		return decodeAs[CarDamageVisualSettings](data)
	case WidgetKindInputTelemetry:
		return decodeAs[InputTelemetrySettings](data)
	case WidgetKindMulticlassRelative:
		return decodeAs[MulticlassRelativeSettings](data)
	case WidgetKindBroadcastTower:
		return decodeAs[BroadcastTowerSettings](data)
	case WidgetKindDeltaTrace:
		return decodeAs[DeltaTraceSettings](data)
	case WidgetKindTrackMap:
		return decodeAs[TrackMapSettings](data)
	case WidgetKindTrackWeather:
		return decodeAs[TrackWeatherSettings](data)
	case WidgetKindCarDamageNumbers:
		return decodeAs[CarDamageNumbersSettings](data)
	case WidgetKindHeadToHead:
		return decodeAs[HeadToHeadSettings](data)
	case WidgetKindFuelStrategy:
		return decodeAs[FuelStrategySettings](data)
	case WidgetKindPedalsTelemetry:
		return decodeAs[PedalsTelemetrySettings](data)
	case WidgetKindRelative:
		return decodeAs[RelativeSettings](data)
	case WidgetKindRacingFlags:
		return decodeAs[RacingFlagsSettings](data)
	case WidgetKindFastestLap:
		return decodeAs[FastestLapSettings](data)
	case WidgetKindSessionAlerts:
		return decodeAs[SessionAlertsSettings](data)
	}
	return nil, fmt.Errorf("widget desconocido: %d", kind)
}

func decodeAs[T SettingsValue](data []byte) (SettingsValue, error) {
	var v T
	err := strictUnmarshal(data, &v)
	return v, err
}

// DefaultWidgetSettings son los ajustes iniciales de un widget.
func DefaultWidgetSettings(kind WidgetKind) WidgetSettings {
	value, err := DecodeSettings(kind, []byte("{}"))
	if err != nil {
		panic(err) // tipo fuera del catálogo
	}
	// Los campos con su propio valor para «ausente» (contentVersion,
	// designSystem de Pedales) no valen aquí.
	switch v := value.(type) {
	case StandingsSettings:
		value = DefaultStandingsSettings()
	case RelativeSettings:
		value = DefaultRelativeSettings()
	case DeltaSettings:
		value = DefaultDeltaSettings()
	case FuelStrategySettings:
		value = DefaultFuelStrategySettings()
	case RacingFlagsSettings:
		value = DefaultRacingFlagsSettings()
	case PedalsSettings:
		v.DesignSystem = LookVantare
		value = v
	}
	return WidgetSettings{value}
}
