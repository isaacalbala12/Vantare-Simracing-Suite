package domain

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"

	"vantare/core/internal/jsonx"
)

// Decodificación como serde: claves exactas (encoding/json ignora mayúsculas),
// null solo donde el campo es opcional y los ausentes conservan su valor por
// defecto.

type defaulted interface{ setDefaults() }
type denyUnknown interface{ denyUnknownFields() }
type required interface{ requiredFields() []string }

var errNull = errors.New("null en un campo obligatorio")

func strictUnmarshal(data []byte, dst any) error {
	if err := jsonx.Validate(data); err != nil {
		return err
	}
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
	case reflect.Map:
		var items map[string]json.RawMessage
		if err := json.Unmarshal(data, &items); err != nil {
			return err
		}
		out := reflect.MakeMapWithSize(v.Type(), len(items))
		for key, item := range items {
			value := reflect.New(v.Type().Elem()).Elem()
			if err := strictValue(item, value); err != nil {
				return fmt.Errorf("%s: %w", key, err)
			}
			out.SetMapIndex(reflect.ValueOf(key).Convert(v.Type().Key()), value)
		}
		v.Set(out)
		return nil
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
	fields, repeated, err := objectFields(data)
	if err != nil {
		return err
	}
	ptr := v.Addr().Interface()
	if d, ok := ptr.(defaulted); ok {
		d.setDefaults()
	}
	if r, ok := ptr.(required); ok {
		for _, name := range r.requiredFields() {
			if fields[name] == nil {
				return fmt.Errorf("falta el campo %s", name)
			}
		}
	}
	t := v.Type()
	for i := range t.NumField() {
		name, _, _ := strings.Cut(t.Field(i).Tag.Get("json"), ",")
		raw, ok := fields[name]
		if !ok {
			continue
		}
		if repeated[name] {
			return fmt.Errorf("campo repetido: %s", name)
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

// objectFields separa un objeto JSON ya validado. serde rechaza repetir un campo
// conocido; en mapas y campos ignorados gana la última copia.
func objectFields(data []byte) (fields map[string]json.RawMessage, repeated map[string]bool, err error) {
	d := json.NewDecoder(bytes.NewReader(data))
	if open, err := d.Token(); err != nil || open != json.Delim('{') {
		return nil, nil, errors.New("se esperaba un objeto")
	}
	fields, repeated = map[string]json.RawMessage{}, map[string]bool{}
	for d.More() {
		key, err := d.Token()
		if err != nil {
			return nil, nil, err
		}
		name := key.(string)
		if _, seen := fields[name]; seen {
			repeated[name] = true
		}
		var raw json.RawMessage
		if err := d.Decode(&raw); err != nil {
			return nil, nil, err
		}
		fields[name] = raw
	}
	return fields, repeated, nil
}
