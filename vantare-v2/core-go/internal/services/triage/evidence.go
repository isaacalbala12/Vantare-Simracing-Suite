package triage

// Valores cerrados compartidos con el worker; ninguna huella de texto aportado.

import (
	_ "embed"
	"encoding/json"
	"slices"
	"strings"

	"vantare/core/internal/jsonx"
	"vantare/core/internal/services"
)

// Copia de tools/triage/structured-catalog.json (una prueba vigila que no se separen).
//
//go:embed structured-catalog.json
var catalogJSON []byte

var catalog = func() (c struct {
	Errors        []string `json:"errors"`
	ReleaseLabels []string `json:"release_labels"`
}) {
	_ = json.Unmarshal(catalogJSON, &c)
	return c
}()

const other = "otro"

func digits(text string) bool { return text != "" && strings.Trim(text, "0123456789") == "" }

func number(text string) bool {
	return len(text) <= 6 && digits(text) && (len(text) == 1 || text[0] != '0')
}

func all(parts []string, ok func(string) bool) bool {
	return !slices.ContainsFunc(parts, func(p string) bool { return !ok(p) })
}

// Version deja pasar solo versiones estructuradas con etiquetas conocidas.
func Version(value any) string {
	text, ok := value.(string)
	if !ok || len(text) > 64 {
		return other
	}
	release, build, hasBuild := strings.Cut(text, "+")
	core, pre, hasPre := strings.Cut(release, "-")
	parts := strings.Split(core, ".")
	valid := len(parts) == 3 && all(parts, number) && (!hasBuild || all(strings.Split(build, "."), number))
	if hasPre {
		labels := strings.Split(pre, ".")
		valid = valid && slices.Contains(catalog.ReleaseLabels, labels[0]) && all(labels[1:], number)
	}
	if !valid {
		return other
	}
	return text
}

// errorFields es el tipo de fallo y su huella; nunca texto.
func errorFields(kind string) (string, string) {
	if !slices.Contains(catalog.Errors, kind) {
		kind = other
	}
	content, _ := jsonx.Marshal(map[string]string{"type": kind})
	return kind, services.ContentHash(append([]byte("vantare.triage.error.v1:"), content...))
}

func unsigned(value any, limit float64) bool {
	n, ok := value.(json.Number)
	if !ok || strings.ContainsAny(string(n), ".eE-") {
		return false
	}
	v, err := n.Float64()
	return err == nil && v <= limit
}

func numeric(value any) bool {
	n, ok := value.(json.Number)
	if !ok {
		f, isFloat := value.(float64)
		return isFloat && f >= 0 && f <= 1e9
	}
	v, err := n.Float64()
	return err == nil && v >= 0 && v <= 1e9
}

func object(value any) (map[string]any, bool) {
	m, ok := value.(map[string]any)
	return m, ok
}

func items(value any, limit int) []any {
	list, _ := value.([]any)
	return list[:min(len(list), limit)]
}

// System es la lista blanca de lo observado en el PC: recorta el paquete y el
// puente rechaza lo que ella cambiaría.
func System(value any) map[string]any {
	out := map[string]any{}
	root, _ := object(value)
	if os, ok := object(root["os"]); ok {
		fields := map[string]any{}
		if name, ok := os["name"]; ok {
			fields["name"] = other
			if name == "Windows" || name == "Linux" || name == "macOS" {
				fields["name"] = name
			}
		}
		if v, ok := os["version"]; ok {
			fields["version"] = Version(v)
		}
		if v, ok := os["build"]; ok {
			fields["build"] = other
			if s, ok := v.(string); ok && len(s) <= 6 && digits(s) {
				fields["build"] = s
			}
		}
		out["os"] = fields
	}
	if cpu, ok := object(root["cpu"]); ok {
		fields := map[string]any{}
		if unsigned(cpu["cores"], 1e9) {
			fields["cores"] = cpu["cores"]
		}
		out["cpu"] = fields
	}
	if _, ok := root["gpu"].([]any); ok {
		gpus := []any{}
		for _, g := range items(root["gpu"], 8) {
			if fields, ok := object(g); ok {
				if v, ok := fields["driver_version"]; ok {
					gpus = append(gpus, map[string]any{"driver_version": Version(v)})
				}
			}
		}
		out["gpu"] = gpus
	}
	if _, ok := root["displays"].([]any); ok {
		displays := []any{}
		for _, d := range items(root["displays"], 16) {
			fields, ok := object(d)
			if !ok {
				continue
			}
			clean := map[string]any{}
			for key, v := range fields {
				_, flag := v.(bool)
				if (key == "width" || key == "height" || key == "hz" || key == "dpi_scale") && numeric(v) || key == "primary" && flag {
					clean[key] = v
				}
			}
			displays = append(displays, clean)
		}
		out["displays"] = displays
	}
	if numeric(root["ram_gb"]) {
		out["ram_gb"] = root["ram_gb"]
	}
	if v, ok := root["obs_active"].(bool); ok {
		out["obs_active"] = v
	}
	if list, ok := root["overlays_active"].([]any); ok {
		known := []any{}
		for _, v := range list {
			switch v {
			case "OBS", "Streamlabs", "SimHub", "CrewChief", "Vantare":
				if len(known) < 5 {
					known = append(known, v)
				}
			}
		}
		out["overlays_active"] = known
	}
	return out
}
