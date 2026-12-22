package settings

// Adaptador mínimo de la disposición de overlays: solo se interpreta y edita lo
// propio; los demás valores conservan sus bytes.

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"math"
	"os"
	"slices"
	"strconv"
	"strings"

	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/jsonx"
)

const (
	layoutLimit        = 1 << 20
	instanceLimit      = 256
	maxWidgetOverrides = 256
)

var (
	overrideHz = []uint16{0, 1, 4, 5, 10, 15, 20, 30, 40, 60}
	levels     = []PerformanceLevel{"maximum", "high", "balanced", "economy", "minimum"}
	errLayout  = errors.New("hub: protected layout")
)

// Fields es un objeto de la disposición: sin claves repetidas y acotado.
type Fields map[string]json.RawMessage

// ParseFields exige un objeto de hasta 64 claves de hasta 128 bytes.
func ParseFields(data []byte) (Fields, error) {
	d := json.NewDecoder(bytes.NewReader(data))
	if token, err := d.Token(); err != nil || token != json.Delim('{') {
		return nil, errLayout
	}
	fields := Fields{}
	for d.More() {
		token, err := d.Token()
		if err != nil {
			return nil, errLayout
		}
		key, ok := token.(string)
		var value json.RawMessage
		if _, used := fields[key]; !ok || used || len(key) > 128 || len(fields) >= 64 || d.Decode(&value) != nil {
			return nil, errLayout
		}
		fields[key] = value
	}
	if _, err := d.Token(); err != nil || len(bytes.TrimSpace(data[d.InputOffset():])) != 0 {
		return nil, errLayout
	}
	return fields, nil
}

// Encode escribe las claves ordenadas y los valores tal cual.
func (f Fields) Encode() []byte {
	keys := make([]string, 0, len(f))
	for key := range f {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	out := []byte{'{'}
	for i, key := range keys {
		if i > 0 {
			out = append(out, ',')
		}
		name, _ := jsonx.Marshal(key) // una cadena siempre se escribe
		out = append(append(append(out, name...), ':'), f[key]...)
	}
	return append(out, '}')
}

// value lee f[key] en v; false si falta, es null o no es del tipo.
func (f Fields) value(key string, v any) bool {
	raw, ok := f[key]
	return ok && string(raw) != "null" && json.Unmarshal(raw, v) == nil
}

// Document es la disposición leída y los bytes que el guardado debe encontrar.
type Document struct {
	// Observed es nil si no hay disposición.
	Observed []byte
	Fields   Fields
}

// OpenDocument lee y valida la disposición; su ausencia no es un error.
func OpenDocument(files module.Files, path string) (Document, error) {
	data, err := files.ReadOptional(path, layoutLimit)
	if err != nil {
		return Document{}, errLayout
	}
	if data == nil {
		return Document{Fields: Fields{}}, nil
	}
	fields, err := ParseFields(data)
	if err != nil {
		return Document{}, err
	}
	d := Document{data, fields}
	var version uint32
	var motion *bool
	if !fields.value("version", &version) || version != 1 && version != 2 ||
		!bytes.HasPrefix(bytes.TrimSpace(fields["instances"]), []byte("[")) {
		return Document{}, errLayout
	}
	if raw, ok := fields["reducedMotion"]; ok && json.Unmarshal(raw, &motion) != nil {
		return Document{}, errLayout
	}
	if version == 1 && motion != nil {
		return Document{}, errLayout
	}
	if _, err := d.Performance(); err != nil {
		return Document{}, err
	}
	if _, err := d.hideOffTrack(); err != nil {
		return Document{}, err
	}
	return d, nil
}

func (d Document) motion() *bool {
	var enabled bool
	if !d.Fields.value("reducedMotion", &enabled) {
		return nil
	}
	return &enabled
}

// Performance es el objeto "performance": solo level y widgets.
func (d Document) Performance() (Fields, error) {
	raw, ok := d.Fields["performance"]
	if !ok {
		return Fields{}, nil
	}
	fields, err := ParseFields(raw)
	if err != nil {
		return nil, err
	}
	for key, value := range fields {
		var level PerformanceLevel
		var widgets map[string]uint16
		switch key {
		case "level":
			if !fields.value(key, &level) || !slices.Contains(levels, level) {
				return nil, errLayout
			}
		case "widgets":
			if !fields.value(key, &widgets) || !validOverrides(widgets) || strings.Contains(string(value), ":null") {
				return nil, errLayout
			}
		default:
			return nil, errLayout
		}
	}
	return fields, nil
}

func validOverrides(widgets map[string]uint16) bool {
	if len(widgets) > maxWidgetOverrides {
		return false
	}
	for id, hz := range widgets {
		if id == "" || len(id) > 128 || !slices.Contains(overrideHz, hz) {
			return false
		}
	}
	return true
}

func (d Document) hideOffTrack() (bool, error) {
	raw, ok := d.Fields["hideOffTrack"]
	if !ok {
		return false, nil
	}
	enabled, err := strconv.ParseBool(string(raw))
	if err != nil || string(raw) != strconv.FormatBool(enabled) {
		return false, errLayout
	}
	return enabled, nil
}

func (d Document) track() TrackView {
	view := TrackView{Exists: d.Observed != nil, Level: "balanced"}
	if performance, err := d.Performance(); err == nil {
		performance.value("level", &view.Level)
		var widgets map[string]uint16
		performance.value("widgets", &widgets)
		view.CustomWidgets, view.Customized = len(widgets), len(widgets) > 0
	}
	view.HideOffTrack, _ = d.hideOffTrack()
	return view
}

type outcome int

const (
	fallback outcome = iota // la disposición no lo gobierna: va a los ajustes
	saved
	conflict
	protected
	busy
	ioError
)

type intent struct {
	key   string // reducedMotion, hideOffTrack o level
	value []byte
}

type layout struct {
	files    module.Files
	path     string
	document Document
	broken   bool
	pending  *intent
}

func openLayout(files module.Files, path string) layout {
	l := layout{files: files, path: path}
	l.refresh(true)
	return l
}

func (l *layout) refresh(discard bool) {
	if discard || l.pending == nil {
		var err error
		l.document, err = OpenDocument(l.files, l.path)
		l.broken, l.pending = err != nil, nil
	}
}

func (l *layout) motion() *bool {
	if l.broken {
		return nil
	}
	return l.document.motion()
}

func (l *layout) track() TrackView {
	if !l.broken {
		return l.document.track()
	}
	_, err := os.Lstat(l.path)
	return TrackView{Exists: !errors.Is(err, fs.ErrNotExist), Level: "balanced", Protected: true}
}

func (l *layout) save(change intent) outcome {
	motion := change.key == "reducedMotion"
	if l.broken || l.document.Observed == nil && !motion {
		return protected
	}
	if motion && l.document.motion() == nil {
		if l.pending != nil {
			return protected
		}
		return fallback
	}
	next := Fields{}
	for key, value := range l.document.Fields {
		next[key] = value
	}
	if change.key == "level" {
		performance, err := l.document.Performance()
		if err != nil {
			return protected
		}
		performance["level"] = change.value
		next["performance"] = performance.Encode()
	} else {
		next[change.key] = change.value
	}
	data := next.Encode()
	err := l.files.Save(l.path, data, l.document.Observed, module.SaveOptions{Limit: layoutLimit})
	switch {
	case err == nil:
		l.document, l.pending = Document{data, next}, nil
		return saved
	case errors.Is(err, module.ErrFileConflict):
		l.refresh(true)
		l.pending = &change
		return conflict
	case errors.Is(err, module.ErrFileBusy):
		l.pending = &change
		return busy
	case errors.Is(err, module.ErrFileInvalid), errors.Is(err, module.ErrFileUnsupported):
		return protected
	}
	return ioError
}

// finite comprueba una coordenada o medida leída de la disposición.
func finite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }
