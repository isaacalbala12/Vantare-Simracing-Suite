package module

import (
	"encoding/json"
	"errors"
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
	out := []byte{'{'}
	var seen []string
	err := strict.Members(data, func(key string, value json.RawMessage) error {
		if slices.Contains(ignore, key) {
			if slices.Contains(seen, key) {
				return errTags
			}
			seen = append(seen, key)
			return nil
		}
		name, err := json.Marshal(key)
		if len(out) > 1 {
			out = append(out, ',')
		}
		out = append(append(append(out, name...), ':'), value...)
		return err
	})
	return append(out, '}'), err
}
