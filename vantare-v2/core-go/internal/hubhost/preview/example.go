package preview

import (
	"bytes"
	"encoding/json"

	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/hubhost/studio"
	"vantare/core/internal/hubhost/workshop"
)

// example es de dónde salen los datos de ejemplo de un widget: un archivo del
// paquete y, de sus cuadros, el primero o todos.
type example struct {
	file string
	all  bool // hace falta la secuencia: una traza, o un aviso que nace de un cambio
}

// examples son los widgets cuya escena de fábrica no enseña nada (vistas una a
// una el 24-dic-2026). Los demás usan <widget>-default.scene.json.
var examples = map[studio.WidgetKind]example{
	"car-damage-visual":  {file: "car-damage-visual-design-system.sequence.json"}, // sin datos de daños
	"car-damage-numbers": {file: "car-damage-numbers.snapshot.json"},              // «SIN DATOS»
	"delta-trace":        {file: "delta-trace-design-system.sequence.json", all: true},
	"fastest-lap":        {file: "fastest-lap-design-system.sequence.json", all: true}, // en blanco
	"head-to-head":       {file: "head-to-head-design-system.sequence.json"},           // «SIN RIVAL»
	"input-telemetry":    {file: "input-telemetry-design-system.sequence.json", all: true},
	"radar":              {file: "radar-design-system.sequence.json"}, // «PISTA LIBRE», sin nadie al lado
	// Copia de standings-vantare con un piloto inventado: en la de fábrica no hay diferencias.
	"standings": {file: "standings-example.sequence.json"},
	"track-map": {file: "track-map-design-system.sequence.json"}, // «PISTA SIN MAPA»
}

// frameLimit es el de las secuencias de los programas de captura.
const frameLimit = 256

// exampleFrames lee solo el archivo de ese widget. No comprueba las fotos: lo
// hace el programa que las pinta.
func exampleFrames(root string, kind studio.WidgetKind) ([]json.RawMessage, *module.Error) {
	from, ok := examples[kind]
	if !ok {
		from.file = string(kind) + "-default.scene.json"
	}
	data, ok := workshop.ReadFixture(root, from.file)
	if !ok {
		return nil, failed(NoDemo)
	}
	var frames []json.RawMessage
	var scene struct {
		Frames []struct {
			Snapshot json.RawMessage `json:"snapshot"`
		} `json:"frames"`
	}
	switch {
	case bytes.HasPrefix(bytes.TrimSpace(data), []byte("[")):
		if json.Unmarshal(data, &frames) != nil {
			return nil, failed(NoDemo)
		}
	case json.Unmarshal(data, &scene) != nil:
		return nil, failed(NoDemo)
	case scene.Frames == nil:
		frames = []json.RawMessage{data}
	default:
		for _, f := range scene.Frames {
			frames = append(frames, f.Snapshot)
		}
	}
	if len(frames) == 0 || len(frames) > frameLimit {
		return nil, failed(NoDemo)
	}
	if !from.all {
		frames = frames[:1]
	}
	return frames, nil
}
