package domain

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
)

// Decodificación como serde: claves exactas (encoding/json ignora mayúsculas),
// null solo donde el campo es opcional y los ausentes conservan su valor por
// defecto.

type defaulted interface{ setDefaults() }
type denyUnknown interface{ denyUnknownFields() }

var errNull = errors.New("null en un campo obligatorio")

func strictUnmarshal(data []byte, dst any) error {
	return strictValue(data, reflect.ValueOf(dst).Elem())
}

func strictValue(data []byte, v reflect.Value) error {
	null := string(bytes.TrimSpace(data)) == "null"
	if v.Kind() == reflect.Pointer {
		if null {
			v.SetZero()
			return nil
		}
		v.Set(reflect.New(v.Type().Elem()))
		return strictValue(data, v.Elem())
	}
	if null {
		return errNull
	}
	switch v.Kind() {
	case reflect.Struct:
		return strictStruct(data, v)
	case reflect.Slice:
		var items []json.RawMessage
		if err := json.Unmarshal(data, &items); err != nil {
			return err
		}
		out := reflect.MakeSlice(v.Type(), len(items), len(items))
		for i, item := range items {
			if err := strictValue(item, out.Index(i)); err != nil {
				return err
			}
		}
		v.Set(out)
		return nil
	}
	return json.Unmarshal(data, v.Addr().Interface())
}

func strictStruct(data []byte, v reflect.Value) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	ptr := v.Addr().Interface()
	if d, ok := ptr.(defaulted); ok {
		d.setDefaults()
	}
	t := v.Type()
	for i := range t.NumField() {
		name, _, _ := strings.Cut(t.Field(i).Tag.Get("json"), ",")
		raw, ok := fields[name]
		if !ok {
			continue
		}
		delete(fields, name)
		if err := strictValue(raw, v.Field(i)); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
	}
	if _, ok := ptr.(denyUnknown); ok {
		for name := range fields {
			return fmt.Errorf("campo desconocido: %s", name)
		}
	}
	return nil
}
