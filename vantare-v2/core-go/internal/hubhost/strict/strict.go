// Package strict lee JSON como lo exige serde en Rust: sin campos desconocidos
// ni repetidos, con todos los campos obligatorios presentes, sin null donde Rust
// no tiene Option y distinguiendo mayúsculas en las claves.
//
// Un puntero es un Option (puede faltar o ser null). `strict:"required"` obliga a
// que un puntero aparezca; `strict:"default"` permite que un campo falte, como
// serde(default). Los tipos con UnmarshalJSON propio validan lo suyo.
package strict

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"slices"
	"strings"

	"vantare/core/internal/jsonx"
)

var (
	unmarshaler = reflect.TypeFor[json.Unmarshaler]()
	rawMessage  = reflect.TypeFor[json.RawMessage]()
)

// Unmarshal decodifica data en v con las reglas de serde.
func Unmarshal(data []byte, v any) error {
	t := reflect.TypeOf(v)
	if t == nil || t.Kind() != reflect.Pointer {
		return errors.New("strict: destino sin puntero")
	}
	// Texto roto, anidamiento y números fuera de rango: encoding/json los cambia o
	// los deja pasar.
	if err := jsonx.Validate(data); err != nil {
		return err
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	if err := check(d, t.Elem()); err != nil {
		return err
	}
	if _, err := d.Token(); err != io.EOF {
		return errors.New("strict: sobra contenido")
	}
	return json.Unmarshal(data, v)
}

func check(d *json.Decoder, t reflect.Type) error {
	var raw json.RawMessage
	if t == rawMessage || t.Kind() == reflect.Interface {
		return d.Decode(&raw)
	}
	nullable := t.Kind() == reflect.Pointer
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t == rawMessage {
		return d.Decode(&raw)
	}
	if reflect.PointerTo(t).Implements(unmarshaler) {
		if err := d.Decode(&raw); err != nil {
			return err
		}
		if string(raw) == "null" {
			if nullable {
				return nil
			}
			return errors.New("strict: null no admitido")
		}
		return reflect.New(t).Interface().(json.Unmarshaler).UnmarshalJSON(raw)
	}
	tok, err := d.Token()
	if err != nil {
		return err
	}
	if tok == nil {
		if nullable {
			return nil
		}
		return errors.New("strict: null no admitido")
	}
	switch t.Kind() {
	case reflect.Struct:
		if tok != json.Delim('{') {
			return fmt.Errorf("strict: %s no es un objeto", t.Name())
		}
		fields := fieldsOf(t)
		seen := make([]bool, len(fields))
		for d.More() {
			key, err := d.Token()
			if err != nil {
				return err
			}
			i := index(fields, key.(string))
			if i < 0 {
				return fmt.Errorf("strict: campo desconocido %q", key)
			}
			if seen[i] {
				return fmt.Errorf("strict: campo repetido %q", key)
			}
			seen[i] = true
			if err := check(d, fields[i].t); err != nil {
				return err
			}
		}
		for i, f := range fields {
			if f.required && !seen[i] {
				return fmt.Errorf("strict: falta %q", f.name)
			}
		}
	case reflect.Map:
		if tok != json.Delim('{') {
			return errors.New("strict: se esperaba un objeto")
		}
		for d.More() {
			if _, err := d.Token(); err != nil {
				return err
			}
			if err := check(d, t.Elem()); err != nil {
				return err
			}
		}
	case reflect.Slice, reflect.Array:
		if tok != json.Delim('[') {
			return errors.New("strict: se esperaba una lista")
		}
		n := 0
		for ; d.More(); n++ {
			if err := check(d, t.Elem()); err != nil {
				return err
			}
		}
		if t.Kind() == reflect.Array && n != t.Len() {
			return errors.New("strict: longitud de lista")
		}
	default:
		if _, ok := tok.(json.Delim); ok {
			return errors.New("strict: tipo inesperado")
		}
		return nil // el tipo y el rango los comprueba encoding/json
	}
	_, err = d.Token()
	return err
}

type field struct {
	name     string
	t        reflect.Type
	required bool
}

func fieldsOf(t reflect.Type) []field {
	out := make([]field, 0, t.NumField())
	for i := range t.NumField() {
		f := t.Field(i)
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		if name == "-" {
			continue
		}
		if f.Anonymous && name == "" && f.Type.Kind() == reflect.Struct {
			out = append(out, fieldsOf(f.Type)...)
			continue
		}
		if !f.IsExported() {
			continue
		}
		if name == "" {
			name = f.Name
		}
		tag := f.Tag.Get("strict")
		required := tag == "required" || tag != "default" && f.Type.Kind() != reflect.Pointer
		out = append(out, field{name, f.Type, required})
	}
	return out
}

func index(fields []field, name string) int {
	for i := range fields {
		if fields[i].name == name {
			return i
		}
	}
	return -1
}

// Members recorre en orden los miembros de un objeto, repetidos incluidos, y no
// admite nada detrás.
func Members(data []byte, each func(key string, value json.RawMessage) error) error {
	d := json.NewDecoder(bytes.NewReader(data))
	if token, err := d.Token(); err != nil || token != json.Delim('{') {
		return errors.New("strict: no es un objeto")
	}
	for d.More() {
		token, err := d.Token()
		if err != nil {
			return err
		}
		var value json.RawMessage
		if err := d.Decode(&value); err != nil {
			return err
		}
		key, _ := token.(string) // una clave de objeto siempre es cadena
		if err := each(key, value); err != nil {
			return err
		}
	}
	if _, err := d.Token(); err != nil {
		return err
	}
	if _, err := d.Token(); err != io.EOF {
		return errors.New("strict: sobra contenido")
	}
	return nil
}

// LowerHex: exactamente n hexadecimales en minúscula.
func LowerHex(s string, n int) bool {
	return len(s) == n && strings.Trim(s, "0123456789abcdef") == ""
}

// Enum lee una etiqueta de un conjunto cerrado.
func Enum[T ~string](dst *T, data []byte, allowed ...T) error {
	var s string
	if err := json.Unmarshal(data, &s); err != nil {
		return err
	}
	if !slices.Contains(allowed, T(s)) {
		return fmt.Errorf("strict: valor desconocido %q", s)
	}
	*dst = T(s)
	return nil
}
