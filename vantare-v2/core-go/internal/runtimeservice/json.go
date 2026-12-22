package runtimeservice

import (
	"bytes"
	"encoding/json"
	"strconv"
)

// jsonObject lee un objeto con los enteros sin signo como uint64 (as_u64);
// nil si no es un objeto JSON.
func jsonObject(b []byte) map[string]any {
	if !json.Valid(b) {
		return nil
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	var m map[string]any
	if d.Decode(&m) != nil {
		return nil
	}
	for k, v := range m {
		if n, ok := v.(json.Number); ok {
			if u, err := strconv.ParseUint(string(n), 10, 64); err == nil {
				m[k] = u
			}
		}
	}
	return m
}
