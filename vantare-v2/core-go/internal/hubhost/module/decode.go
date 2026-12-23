package module

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"slices"

	"vantare/core/internal/hubhost/strict"
)

// Decode lee data en v como serde ([strict.Unmarshal]): tampoco admite claves
// repetidas. ignore son las etiquetas que el anfitrión ya ha leído ("method",
// "kind"); cada una puede venir una sola vez.
func Decode(data []byte, v any, ignore ...string) error {
	if len(ignore) > 0 {
		var err error
		if data, err = without(data, ignore); err != nil {
			return err
		}
	}
	return strict.Unmarshal(data, v)
}

var errTags = errors.New("hub: not an object with its tag once")

// without quita las etiquetas sin rehacer el objeto: lo demás, repetidos
// incluidos, llega entero a quien valida.
func without(data []byte, ignore []string) ([]byte, error) {
	d := json.NewDecoder(bytes.NewReader(data))
	if token, err := d.Token(); err != nil || token != json.Delim('{') {
		return nil, errTags
	}
	out := []byte{'{'}
	var seen []string
	for d.More() {
		token, err := d.Token()
		if err != nil {
			return nil, err
		}
		key, _ := token.(string) // una clave de objeto siempre es cadena
		var value json.RawMessage
		if err := d.Decode(&value); err != nil {
			return nil, err
		}
		if slices.Contains(ignore, key) {
			if slices.Contains(seen, key) {
				return nil, errTags
			}
			seen = append(seen, key)
			continue
		}
		name, err := json.Marshal(key)
		if err != nil {
			return nil, err
		}
		if len(out) > 1 {
			out = append(out, ',')
		}
		out = append(append(append(out, name...), ':'), value...)
	}
	if _, err := d.Token(); err != nil {
		return nil, err
	}
	if _, err := d.Token(); err != io.EOF {
		return nil, errTags
	}
	return append(out, '}'), nil
}
