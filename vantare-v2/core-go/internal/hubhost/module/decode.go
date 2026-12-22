package module

import (
	"encoding/json"

	"vantare/core/internal/hubhost/strict"
)

// Decode lee data en v como serde ([strict.Unmarshal]). ignore son las
// etiquetas que el anfitrión ya ha leído ("method", "kind").
func Decode(data []byte, v any, ignore ...string) error {
	if len(ignore) > 0 {
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(data, &fields); err != nil {
			return err
		}
		for _, tag := range ignore {
			delete(fields, tag)
		}
		var err error
		if data, err = json.Marshal(fields); err != nil {
			return err
		}
	}
	return strict.Unmarshal(data, v)
}
