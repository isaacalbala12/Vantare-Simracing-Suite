package studio

// La disposición es del usuario: cada objeto se lee sin claves repetidas y lo
// que no se edita conserva sus bytes.

import (
	"bytes"
	"encoding/json"
	"slices"

	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/hubhost/settings"
	"vantare/core/internal/hubhost/strict"
	"vantare/core/internal/jsonx"
)

type fields = settings.Fields

// read exige que key exista y sea del tipo (null solo para punteros).
func read[T any](f fields, key string) (v T, err error) {
	raw, ok := f[key]
	if !ok || strict.Unmarshal(raw, &v) != nil {
		return v, module.ErrProtected
	}
	return v, nil
}

// optional da fallback si falta key.
func optional[T any](f fields, key string, fallback T) (T, error) {
	if _, ok := f[key]; !ok {
		return fallback, nil
	}
	return read[T](f, key)
}

func parseObject(raw []byte) (fields, error) {
	out, err := settings.ParseFields(raw)
	if err != nil {
		return nil, module.ErrProtected
	}
	return out, nil
}

// object lee un objeto obligatorio.
func object(f fields, key string) (fields, error) {
	raw, ok := f[key]
	if !ok {
		return nil, module.ErrProtected
	}
	return parseObject(raw)
}

// child es un objeto que puede faltar: entonces, vacío.
func child(f fields, key string) (fields, error) {
	if _, ok := f[key]; !ok {
		return fields{}, nil
	}
	return object(f, key)
}

// nullable es un Option de objeto: nil si falta o es null.
func nullable(f fields, key string) (fields, error) {
	if raw, ok := f[key]; !ok || string(raw) == "null" {
		return nil, nil
	}
	return object(f, key)
}

// objects lee una lista de objetos.
func objects(raw []byte) ([]fields, error) {
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil || items == nil {
		return nil, module.ErrProtected
	}
	out := make([]fields, len(items))
	for i, item := range items {
		var err error
		if out[i], err = parseObject(item); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func encodeList(items []fields) json.RawMessage {
	out := []byte{'['}
	for i, item := range items {
		if i > 0 {
			out = append(out, ',')
		}
		out = append(out, item.Encode()...)
	}
	return append(out, ']')
}

func put(f fields, key string, v any) error {
	raw, err := jsonx.Marshal(v)
	if err != nil {
		return module.ErrIO
	}
	f[key] = raw
	return nil
}

// ordered es performance o su mapa de frecuencias: admite 256 claves (fields,
// 64) y conserva el orden.
type ordered []member

type member struct {
	key string
	raw json.RawMessage
}

func parseOrdered(raw []byte) (ordered, error) {
	d := json.NewDecoder(bytes.NewReader(raw))
	if token, err := d.Token(); err != nil || token != json.Delim('{') {
		return nil, module.ErrProtected
	}
	out := ordered{}
	seen := map[string]bool{}
	for d.More() {
		token, err := d.Token()
		key, ok := token.(string)
		var value json.RawMessage
		if err != nil || !ok || seen[key] || len(out) >= maxOverrides || d.Decode(&value) != nil {
			return nil, module.ErrProtected
		}
		seen[key] = true
		out = append(out, member{key, value})
	}
	if _, err := d.Token(); err != nil {
		return nil, module.ErrProtected
	}
	return out, nil
}

func (o ordered) index(key string) int {
	return slices.IndexFunc(o, func(m member) bool { return m.key == key })
}

func (o ordered) encode() (json.RawMessage, error) {
	out := []byte{'{'}
	for i, m := range o {
		if i > 0 {
			out = append(out, ',')
		}
		name, err := jsonx.Marshal(m.key)
		if err != nil {
			return nil, module.ErrIO
		}
		out = append(append(append(out, name...), ':'), m.raw...)
	}
	return append(out, '}'), nil
}
