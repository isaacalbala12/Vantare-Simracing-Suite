package studio

import (
	_ "embed"
	"encoding/json"
	"sync"
)

// Copia de native/hub-host/data/widget-defaults.json; una prueba los compara.
//
//go:embed widget-defaults.json
var defaultsJSON []byte

// Default son los ajustes y el tamaño de fábrica de un widget.
type Default struct {
	Settings json.RawMessage `json:"settings"`
	Size     struct {
		Width  float32 `json:"width"`
		Height float32 `json:"height"`
	} `json:"size"`
}

var defaults = sync.OnceValue(func() map[WidgetKind]Default {
	var raw struct {
		Version uint8              `json:"version"`
		Widgets map[string]Default `json:"widgets"`
	}
	// El documento va dentro del binario: una prueba comprueba que se lee.
	if json.Unmarshal(defaultsJSON, &raw) != nil || raw.Version != 1 {
		return nil
	}
	out := make(map[WidgetKind]Default, len(raw.Widgets))
	for k, v := range raw.Widgets {
		if v.Size.Width > 0 && v.Size.Height > 0 {
			out[WidgetKind(k)] = v
		}
	}
	return out
})

// Defaults devuelve lo de fábrica de un widget.
func Defaults(k WidgetKind) (Default, bool) {
	d, ok := defaults()[k]
	return d, ok
}
