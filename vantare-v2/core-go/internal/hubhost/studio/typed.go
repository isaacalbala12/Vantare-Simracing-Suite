package studio

// Los ajustes de un overlay: la lectura que ve la interfaz y la escritura
// normalizada, que no toca lo que no se ha pedido.

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"maps"
	"reflect"
	"slices"
	"strings"
	"sync"

	"vantare/core/internal/domain"
	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/hubhost/strict"
	"vantare/core/internal/ipc"
	"vantare/core/internal/jsonx"
)

func decodeSettings(data []byte) (domain.WidgetSettings, error) {
	var out domain.WidgetSettings
	if out.UnmarshalJSON(data) != nil {
		return out, module.ErrProtected
	}
	return out, nil
}

// typedSettings lee los ajustes guardados sobre los de fábrica y los normaliza.
func typedSettings(kind WidgetKind, stored fields) (domain.WidgetSettings, error) {
	var none domain.WidgetSettings
	defaults, ok := Defaults(kind)
	if !ok {
		return none, module.ErrProtected
	}
	merged, err := parseObject(defaults.Settings)
	if err != nil {
		return none, err
	}
	maps.Copy(merged, stored)
	read, err := decodeSettings(stored.Encode())
	if err != nil {
		return none, err
	}
	raw, err := jsonx.Marshal(read)
	if err != nil {
		return none, module.ErrIO
	}
	native, err := parseObject(raw)
	if err != nil {
		return none, err
	}
	// Un opcional que falta o es null significa herencia, no el ajuste de un
	// widget nuevo.
	maps.DeleteFunc(merged, func(key string, _ json.RawMessage) bool {
		_, saved := stored[key]
		_, known := native[key]
		return !saved && !known
	})
	for key, value := range native {
		if _, saved := stored[key]; !saved &&
			(string(value) == "null" || key == "contentVersion" || kind == Pedals && key == "designSystem") {
			merged[key] = value
		}
	}
	out, err := decodeSettings(merged.Encode())
	if err != nil {
		return none, err
	}
	if out.Kind().Name() != string(kind) {
		return none, module.ErrProtected
	}
	return out.Normalized(), nil
}

// canonical reescribe un valor con sus objetos ordenados.
func canonical(raw []byte) (json.RawMessage, error) {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var v any
	if d.Decode(&v) != nil {
		return nil, module.ErrIO
	}
	out, err := jsonx.Marshal(v)
	if err != nil {
		return nil, module.ErrIO
	}
	return out, nil
}

// knownObject mezcla valores conocidos sobre old: lo que no se reconoce conserva
// sus bytes, también dentro de format y style.
func knownObject(old json.RawMessage, value json.RawMessage) (json.RawMessage, error) {
	if len(value) == 0 || value[0] != '{' {
		return canonical(value)
	}
	out := fields{}
	if old != nil {
		var err error
		if out, err = parseObject(old); err != nil {
			return nil, err
		}
	}
	var next map[string]json.RawMessage
	if json.Unmarshal(value, &next) != nil {
		return nil, module.ErrIO
	}
	for key, v := range next {
		merged, err := knownObject(out[key], v)
		if err != nil {
			return nil, err
		}
		out[key] = merged
	}
	return out.Encode(), nil
}

var columnKeys = []string{"columns", "practiceColumns", "qualifyingColumns"}

// storedColumns: las sesiones sin columnas propias heredan las principales; una
// lista vacía sigue vacía.
func storedColumns(stored fields, key string) ([]fields, error) {
	raw, ok := stored[key]
	if ok && string(raw) != "null" {
		return objects(raw)
	}
	if key != "columns" {
		return storedColumns(stored, "columns")
	}
	return nil, nil
}

func metricOf(column fields) string {
	metric, err := read[string](column, "metricId")
	if err != nil {
		return ""
	}
	return metric
}

func hasMetric(metric string) func(fields) bool {
	return func(column fields) bool {
		found, err := read[string](column, "metricId")
		return err == nil && found == metric
	}
}

// columnEdits aplica la lista pedida sobre las columnas guardadas; baseline son
// las que se ven ahora.
func columnEdits(stored, baseline fields, key string, edits json.RawMessage) (json.RawMessage, error) {
	if string(edits) == "null" {
		return edits, nil
	}
	var entries []map[string]json.RawMessage
	if json.Unmarshal(edits, &entries) != nil {
		return nil, module.ErrDenied
	}
	old, err := storedColumns(stored, key)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for _, column := range old {
		id, err := read[string](column, "metricId")
		if err != nil || seen[id] {
			return nil, module.ErrProtected
		}
		seen[id] = true
	}
	var shown []fields
	if raw, ok := baseline[key]; ok && string(raw) != "null" {
		if shown, err = objects(raw); err != nil {
			return nil, err
		}
	}
	result := make([]fields, 0, len(entries))
	for _, entry := range entries {
		var metric string
		if json.Unmarshal(entry["metric"], &metric) != nil {
			return nil, module.ErrDenied
		}
		var column fields
		existing := slices.IndexFunc(old, hasMetric(metric))
		if existing >= 0 {
			column = maps.Clone(old[existing])
		} else {
			if i := slices.IndexFunc(shown, hasMetric(metric)); i >= 0 {
				column = shown[i]
			} else {
				created := domain.DefaultColumnSetting()
				created.ID, created.MetricID = metric, metric
				raw, err := jsonx.Marshal(created)
				if err != nil {
					return nil, module.ErrIO
				}
				if column, err = parseObject(raw); err != nil {
					return nil, err
				}
			}
			if slices.ContainsFunc(old, func(c fields) bool {
				id, err := read[string](c, "id")
				return err == nil && id == metric
			}) {
				return nil, module.ErrDenied
			}
		}
		for name, value := range entry {
			if name == "metric" {
				continue
			}
			// La orden tiene una sola forma de volver atrás, null; el modo
			// guardado vacío es el normal.
			if name == "format" {
				var format map[string]json.RawMessage
				if json.Unmarshal(value, &format) != nil {
					return nil, module.ErrDenied
				}
				if string(format["mode"]) == "null" {
					format["mode"] = json.RawMessage(`""`)
					if value, err = jsonx.Marshal(format); err != nil {
						return nil, module.ErrIO
					}
				}
			}
			if column[name], err = knownObject(column[name], value); err != nil {
				return nil, err
			}
		}
		result = append(result, column)
	}
	return encodeList(result), nil
}

// normalizedColumns escribe las columnas normalizadas sobre las originales.
func normalizedColumns(stored fields, key string, value json.RawMessage) (json.RawMessage, error) {
	if string(value) == "null" {
		return value, nil
	}
	items, err := objects(value)
	if err != nil {
		return nil, err
	}
	old, err := storedColumns(stored, key)
	if err != nil {
		return nil, err
	}
	used := make([]bool, len(old))
	out := []byte{'['}
	for n, item := range items {
		metric, err := read[string](item, "metricId")
		if err != nil {
			return nil, err
		}
		var original json.RawMessage
		for i, column := range old {
			if !used[i] && metricOf(column) == metric {
				used[i], original = true, column.Encode()
				break
			}
		}
		merged, err := knownObject(original, item.Encode())
		if err != nil {
			return nil, err
		}
		if n > 0 {
			out = append(out, ',')
		}
		out = append(out, merged...)
	}
	return append(out, ']'), nil
}

//go:embed table-presets.json
var presetsJSON []byte

var presets = sync.OnceValue(func() map[string]map[string][]domain.ColumnSetting {
	var document struct {
		Version uint32                                       `json:"version"`
		Recipes map[string]map[string][]domain.ColumnSetting `json:"recipes"`
	}
	// El documento va dentro del binario: una prueba comprueba que se lee.
	if strict.Unmarshal(presetsJSON, &document) != nil || document.Version != 1 {
		return nil
	}
	return document.Recipes
})

func recipe(kind WidgetKind, size string) (json.RawMessage, error) {
	columns, ok := presets()[string(kind)][size]
	if !ok {
		return nil, module.ErrProtected
	}
	out, err := jsonx.Marshal(columns)
	if err != nil {
		return nil, module.ErrIO
	}
	return out, nil
}

// applyPreset: los formatos de tabla son del diseño Vantare. Standings cambia la
// carrera y separa las sesiones que la heredaban.
func applyPreset(kind WidgetKind, old, candidate fields, size string) error {
	if design, err := read[string](old, "designSystem"); err != nil || design != string(domain.LookVantare) {
		return module.ErrDenied
	}
	if kind == Standings {
		inherited := old["columns"]
		if len(inherited) == 0 || inherited[0] != '[' {
			var err error
			if inherited, err = recipe(kind, domain.TableSizeStandard); err != nil {
				return err
			}
		}
		for _, key := range columnKeys[1:] {
			if raw, ok := old[key]; !ok || string(raw) == "null" {
				candidate[key] = inherited
			}
		}
	}
	columns, err := recipe(kind, size)
	candidate["columns"] = columns
	return err
}

// settingsKeys son todos los miembros que el dominio puede escribir.
func settingsKeys(kind WidgetKind) []string {
	native, ok := domain.ParseWidgetKind(string(kind))
	if !ok {
		return nil
	}
	t := reflect.TypeOf(domain.DefaultWidgetSettings(native).Value)
	keys := []string{"kind"}
	for i := range t.NumField() {
		name, _, _ := strings.Cut(t.Field(i).Tag.Get("json"), ",")
		keys = append(keys, name)
	}
	return keys
}

func settingsObject(value any) (fields, error) {
	raw, err := jsonx.Marshal(value)
	if err != nil {
		return nil, module.ErrIO
	}
	return parseObject(raw)
}

func sameJSON(a, b fields) bool {
	var left, right any
	return json.Unmarshal(a.Encode(), &left) == nil && json.Unmarshal(b.Encode(), &right) == nil &&
		reflect.DeepEqual(left, right)
}

// paidSettings dice si el parche toca algo de la parte de pago de un widget con
// parte gratis: historial, proyección o el aspecto Eficiencia.
func paidSettings(patch settingsPatch) bool {
	for name, raw := range patch.fields {
		switch name {
		case "historyRows", "showProjection":
			return true
		case "designSystem":
			if string(raw) != `"`+string(domain.LookVantare)+`"` {
				return true
			}
		}
	}
	return false
}

// writeSettings aplica un parche a una instancia; false si no cambia nada.
func writeSettings(instance fields, patch settingsPatch, access *ipc.CatalogAccess) (bool, error) {
	stored, err := object(instance, "settings")
	if err != nil {
		return false, err
	}
	kind, err := read[WidgetKind](stored, "kind")
	if err != nil {
		return false, err
	}
	if kind != patch.kind || !kind.Info(access).Allowed {
		return false, module.ErrDenied
	}
	if err := patch.validate(); err != nil {
		return false, err
	}
	if !access.AllowsFullWidget(string(kind)) && paidSettings(patch) {
		return false, module.ErrDenied
	}
	current, err := typedSettings(kind, stored)
	if err != nil {
		return false, err
	}
	old, err := settingsObject(current)
	if err != nil {
		return false, err
	}
	candidate := maps.Clone(old)
	if raw, ok := patch.fields["tablePreset"]; ok {
		var size string
		if json.Unmarshal(raw, &size) != nil {
			return false, module.ErrDenied
		}
		if err := applyPreset(kind, old, candidate, size); err != nil {
			return false, err
		}
	}
	for key, value := range patch.fields {
		switch {
		case key == "kind" || key == "tablePreset" || key == "threshold":
		case slices.Contains(columnKeys, key):
			if candidate[key], err = columnEdits(stored, old, key, value); err != nil {
				return false, err
			}
		default:
			candidate[key] = value
		}
	}
	rawThreshold, hasThreshold := patch.fields["threshold"]
	if hasThreshold {
		var change thresholdPatch
		var alerts domain.SessionAlertsSettings
		if json.Unmarshal(rawThreshold, &change) != nil || alerts.UnmarshalJSON(candidate.Encode()) != nil {
			return false, module.ErrProtected
		}
		alerts.SetThreshold(int(change.Index), change.Minutes)
		if err := put(candidate, "thresholds", alerts.Thresholds); err != nil {
			return false, err
		}
	}
	projected, err := decodeSettings(candidate.Encode())
	if err != nil || projected.Kind().Name() != string(kind) {
		return false, module.ErrProtected
	}
	normalized, err := settingsObject(projected.Normalized())
	if err != nil {
		return false, err
	}
	if sameJSON(old, normalized) {
		return false, nil
	}
	// Las cinco familias originales guardan todos sus ajustes normalizados; las
	// demás, solo lo pedido, y lo interno conserva sus bytes.
	additional := !slices.Contains([]WidgetKind{Standings, Relative, Delta, Pedals, FuelStrategy}, kind)
	original := maps.Clone(stored)
	for _, key := range settingsKeys(kind) {
		_, selected := patch.fields[key]
		selected = selected || key == "thresholds" && hasThreshold ||
			key == "contentVersion" && patch.fields["textColor"] != nil
		if additional && !selected {
			continue
		}
		value, ok := normalized[key]
		if !ok {
			delete(stored, key)
			continue
		}
		if slices.Contains(columnKeys, key) {
			if value, err = normalizedColumns(original, key, value); err != nil {
				return false, err
			}
		}
		stored[key] = value
	}
	instance["settings"] = stored.Encode()
	return true, nil
}
