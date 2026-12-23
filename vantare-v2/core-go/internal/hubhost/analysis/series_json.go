package analysis

import (
	"encoding/json"
	"fmt"
	"reflect"
)

// The helper's series objects use serde's default field policy. It ignores
// unknown keys, matches known keys exactly, and requires non-Option fields.
func decodeSeriesRows(data json.RawMessage, dst any) error {
	return decodeSeries(data, reflect.ValueOf(dst).Elem())
}

func decodeSeries(data json.RawMessage, dst reflect.Value) error {
	if string(data) == "null" && dst.Kind() != reflect.Pointer {
		return invalid("Campo de series nulo")
	}
	switch dst.Kind() {
	case reflect.Struct:
		var object map[string]json.RawMessage
		if err := json.Unmarshal(data, &object); err != nil {
			return err
		}
		for i := range dst.NumField() {
			key := dst.Type().Field(i).Tag.Get("json")
			field := dst.Field(i)
			raw, ok := object[key]
			if !ok && field.Kind() == reflect.Pointer {
				continue
			}
			if !ok {
				return fmt.Errorf("falta %q en series", key)
			}
			if err := decodeSeries(raw, field); err != nil {
				return err
			}
		}
	case reflect.Slice:
		var rows []json.RawMessage
		if err := json.Unmarshal(data, &rows); err != nil {
			return err
		}
		dst.Set(reflect.MakeSlice(dst.Type(), len(rows), len(rows)))
		for i, raw := range rows {
			if err := decodeSeries(raw, dst.Index(i)); err != nil {
				return err
			}
		}
	default:
		return json.Unmarshal(data, dst.Addr().Interface())
	}
	return nil
}
