package studio

import (
	"encoding/json"
	"slices"

	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/ipc"
)

// WidgetKind es el identificador de un widget del producto.
type WidgetKind string

const (
	Standings          WidgetKind = "standings"
	Radar              WidgetKind = "radar"
	Pedals             WidgetKind = "pedals"
	Delta              WidgetKind = "delta"
	CarDamageVisual    WidgetKind = "car-damage-visual"
	InputTelemetry     WidgetKind = "input-telemetry"
	MulticlassRelative WidgetKind = "multiclass-relative"
	BroadcastTower     WidgetKind = "broadcast-tower"
	DeltaTrace         WidgetKind = "delta-trace"
	TrackMap           WidgetKind = "track-map"
	TrackWeather       WidgetKind = "track-weather"
	CarDamageNumbers   WidgetKind = "car-damage-numbers"
	HeadToHead         WidgetKind = "head-to-head"
	FuelStrategy       WidgetKind = "fuel-strategy"
	PedalsTelemetry    WidgetKind = "pedals-telemetry"
	Relative           WidgetKind = "relative"
	RacingFlags        WidgetKind = "racing-flags"
	FastestLap         WidgetKind = "fastest-lap"
	SessionAlerts      WidgetKind = "session-alerts"
)

// AllKinds es el orden de Workshop; CatalogKinds, el de la galería de Studio.
var (
	AllKinds     = []WidgetKind{Standings, Radar, Pedals, Delta, CarDamageVisual, InputTelemetry, MulticlassRelative, BroadcastTower, DeltaTrace, TrackMap, TrackWeather, CarDamageNumbers, HeadToHead, FuelStrategy, PedalsTelemetry, Relative, RacingFlags, FastestLap, SessionAlerts}
	CatalogKinds = []WidgetKind{Standings, Relative, MulticlassRelative, BroadcastTower, HeadToHead, FastestLap, SessionAlerts, RacingFlags, Delta, DeltaTrace, Pedals, PedalsTelemetry, InputTelemetry, Radar, CarDamageVisual, FuelStrategy, TrackMap, TrackWeather}
)

func (k *WidgetKind) UnmarshalJSON(data []byte) error {
	var s string
	if err := json.Unmarshal(data, &s); err != nil {
		return err
	}
	if !slices.Contains(AllKinds, WidgetKind(s)) {
		return errPatch
	}
	*k = WidgetKind(s)
	return nil
}

var metadata = map[WidgetKind]struct{ name, category, about string }{
	Standings:          {"Standings", "Carrera", "Clasificación completa con huecos por clase"},
	Radar:              {"Radar", "Pilotaje", "Coches a tu alrededor, vistos desde arriba"},
	Pedals:             {"Pedales", "Pilotaje", "Acelerador, freno y embrague al instante"},
	Delta:              {"Delta", "Pilotaje", "Ganas o pierdes contra tu mejor vuelta"},
	CarDamageVisual:    {"Daños del coche", "Coche", "Tu coche con los daños por tramos, segundos de reparación y desplegable"},
	InputTelemetry:     {"Telemetría de entrada", "Pilotaje", "Volante y pedales superpuestos"},
	MulticlassRelative: {"Relative multiclase", "Carrera", "Relative con el color de cada clase"},
	BroadcastTower:     {"Torre de posiciones", "Carrera", "Torre compacta estilo retransmisión"},
	DeltaTrace:         {"Historial de delta", "Pilotaje", "Dónde ganas y pierdes a lo largo de la vuelta"},
	TrackMap:           {"Mapa del circuito", "Pista", "Trazado con todos los coches en vivo"},
	TrackWeather:       {"Tiempo en pista", "Pista", "Temperatura, lluvia y agarre"},
	CarDamageNumbers:   {"Daños detallados", "Coche", "Daño por zona, en porcentaje"},
	HeadToHead:         {"Cara a cara", "Carrera", "Tú contra un rival, vuelta a vuelta"},
	FuelStrategy:       {"Fuel y stint", "Coche", "Combustible, consumo y vuelta de parada"},
	PedalsTelemetry:    {"Telemetría de pedales", "Pilotaje", "Trazas de acelerador y freno en el tiempo"},
	Relative:           {"Relative", "Carrera", "Quién va justo delante y detrás en pista"},
	RacingFlags:        {"Banderas", "Carrera", "Bandera activa, sector y motivo"},
	FastestLap:         {"Vuelta rápida", "Carrera", "Mejor vuelta de la sesión y la tuya"},
	SessionAlerts:      {"Avisos de sesión", "Carrera", "Cuenta atrás y cambios de sesión LMU; carreras marcadas del calendario"},
}

// Info es una entrada de la galería.
type Info struct {
	Kind      WidgetKind `json:"kind"`
	Name      string     `json:"name"`
	Category  string     `json:"category"`
	About     string     `json:"about"`
	Allowed   bool       `json:"allowed"`
	Suggested bool       `json:"suggested"`
}

// Info describe el widget con lo que permite el plan; nil = sin verificar.
func (k WidgetKind) Info(access *ipc.CatalogAccess) Info {
	m := metadata[k]
	suggested := false
	switch k {
	case Standings, Relative, FuelStrategy, RacingFlags, Delta, Pedals, TrackMap, HeadToHead:
		suggested = true
	}
	return Info{k, m.name, m.category, m.about, access != nil && access.AllowsWidget(string(k)), suggested}
}

// Access es el plan de widgets vigente, o nil sin autoridad verificada.
func Access(h module.Host) *ipc.CatalogAccess {
	if s := h.Status().Access; !s.Verified || s.Blocked {
		return nil
	}
	switch p := h.Policy().(type) {
	case ipc.Policy:
		return &p.Catalog
	case *ipc.Policy:
		if p != nil {
			return &p.Catalog
		}
	}
	return nil
}

// Límites compartidos con la vista previa.
const IDLimit = 256
