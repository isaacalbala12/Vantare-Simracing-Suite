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

// codec es la lectura de jsonx con las reglas de este paquete: todo campo es
// obligatorio salvo los punteros y los marcados; `any` y json.Number se leen como
// en encoding/json.
var codec = jsonx.Codec{
	Required: func(f reflect.StructField) bool {
		tag := f.Tag.Get("strict")
		return tag == "required" || tag != "default" && f.Type.Kind() != reflect.Pointer
	},
	Shape: func(t reflect.Type) jsonx.Decoder {
		number := t == reflect.TypeFor[json.Number]()
		if t.Kind() != reflect.Interface && !number {
			return nil
		}
		return func(r *jsonx.Reader, v reflect.Value) error {
			if number && r.Peek() == 'n' {
				return errors.New("null no admitido")
			}
			return json.Unmarshal(r.Token(), v.Addr().Interface())
		}
	},
}

// Unmarshal decodifica data en v con las reglas de serde, sobre lo que v ya
// tenga. Si data no vale, v queda como estaba.
func Unmarshal(data []byte, v any) error {
	target := reflect.ValueOf(v)
	if target.Kind() != reflect.Pointer || target.IsNil() {
		return errors.New("strict: destino sin puntero")
	}
	// Texto roto, anidamiento, números fuera de rango y contenido de más.
	if err := jsonx.Validate(data); err != nil {
		return err
	}
	next := reflect.New(target.Type().Elem()).Elem()
	next.Set(target.Elem())
	r := jsonx.NewReader(data)
	r.Strict = true
	if err := codec.Merge(r, next); err != nil {
		return fmt.Errorf("strict: %w", err)
	}
	target.Elem().Set(next)
	return nil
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
