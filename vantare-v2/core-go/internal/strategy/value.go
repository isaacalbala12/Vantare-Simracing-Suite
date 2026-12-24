// Package strategy es el documento Strategy y el cálculo determinista de
// estrategia. Referencia: vantare-v2/native/strategy.
package strategy

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"vantare/core/internal/jsonx"
)

// F64 es un f64 de Rust.
type F64 = jsonx.F64

// List es un Vec de Rust: sin elementos se escribe [] y no null.
type List[T any] []T

func (l List[T]) MarshalJSON() ([]byte, error) {
	if l == nil {
		return []byte("[]"), nil
	}
	return jsonx.Marshal([]T(l))
}

// Los valores JSON libres (serde_json::Value) son map[string]any, []any,
// string, bool, nil, int64, uint64 y F64.

// ParseValue lee un valor JSON con los mismos tipos que serde_json. El programa
// Rust se compila con `float_roundtrip` (lo activa vantare-ipc): los decimales
// se redondean bien.
func ParseValue(data []byte) (any, error) {
	if err := jsonx.Validate(data); err != nil {
		return nil, err
	}
	return free(jsonx.NewReader(data))
}

// free lee un valor libre; en un objeto gana la última copia de una clave.
func free(r *jsonx.Reader) (any, error) {
	switch r.Peek() {
	case '{':
		out := map[string]any{}
		err := eachMember(r, func(key string) (err error) {
			out[key], err = free(r)
			return err
		})
		return out, err
	case '[':
		out := []any{}
		err := eachItem(r, func() error {
			v, err := free(r)
			out = append(out, v)
			return err
		})
		return out, err
	case '"':
		text, err := r.Text()
		return string(text), err
	}
	switch token := string(r.Token()); token {
	case "null":
		return nil, nil
	case "true", "false":
		return token == "true", nil
	default:
		return number(token)
	}
}

// eachMember recorre un objeto y eachItem una lista.
func eachMember(r *jsonx.Reader, read func(key string) error) error {
	if err := r.Open('{'); err != nil {
		return err
	}
	for r.Next('}') {
		key, err := r.Key()
		if err != nil {
			return err
		}
		if err := read(string(key)); err != nil {
			return err
		}
	}
	return nil
}

func eachItem(r *jsonx.Reader, read func() error) error {
	if err := r.Open('['); err != nil {
		return err
	}
	for r.Next(']') {
		if err := read(); err != nil {
			return err
		}
	}
	return nil
}

func number(s string) (any, error) {
	if !strings.ContainsAny(s, ".eE") && s != "-0" {
		if i, err := strconv.ParseInt(s, 10, 64); err == nil {
			return i, nil
		}
		if u, err := strconv.ParseUint(s, 10, 64); err == nil {
			return u, nil
		}
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return nil, errors.New("number out of range")
	}
	return F64(f), nil
}

// tree convierte un valor de Go en su forma JSON libre (json!(x) de Rust).
func tree(v any) any {
	data, err := jsonx.Marshal(v)
	if err != nil {
		return nil
	}
	out, err := ParseValue(data)
	if err != nil {
		return nil
	}
	return out
}

// normalize copia un valor libre dando a cada número su tipo canónico, para que
// un float64 del llamante no se escriba como entero.
func normalize(v any) any {
	switch t := v.(type) {
	case nil, string, bool, int64:
		return t
	case F64:
		if !finite(float64(t)) {
			return json.Number("NaN") // no se puede escribir: el lector lo rechaza
		}
		return t
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, inner := range t {
			out[k] = normalize(inner)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, inner := range t {
			out[i] = normalize(inner)
		}
		return out
	case float64:
		return normalize(F64(t))
	case uint64:
		if t <= math.MaxInt64 {
			return int64(t)
		}
		return t
	case int:
		return int64(t)
	case uint32:
		return int64(t)
	}
	return tree(v)
}

func get(v any, path ...string) any {
	for _, key := range path {
		m, ok := v.(map[string]any)
		if !ok {
			return nil
		}
		v = m[key]
	}
	return v
}

func has(v any, key string) bool {
	m, ok := v.(map[string]any)
	if !ok {
		return false
	}
	_, ok = m[key]
	return ok
}

func arr(v any) []any             { a, _ := v.([]any); return a }
func object(v any) map[string]any { m, _ := v.(map[string]any); return m }
func str(v any) string            { s, _ := v.(string); return s }
func isString(v any) bool         { _, ok := v.(string); return ok }
func isObject(v any) bool         { _, ok := v.(map[string]any); return ok }

func asF64(v any) (float64, bool) {
	switch t := v.(type) {
	case F64:
		return float64(t), true
	case float64:
		return t, true
	case int64:
		return float64(t), true
	case uint64:
		return float64(t), true
	case int:
		return float64(t), true
	case uint32:
		return float64(t), true
	}
	return 0, false
}

func f64Or(v any) float64 { f, _ := asF64(v); return f }

func asI64(v any) (int64, bool) {
	switch t := v.(type) {
	case int64:
		return t, true
	case uint64:
		return int64(t), t <= math.MaxInt64
	case int:
		return int64(t), true
	case uint32:
		return int64(t), true
	}
	return 0, false
}

func asU64(v any) (uint64, bool) {
	if u, ok := v.(uint64); ok {
		return u, true
	}
	i, ok := asI64(v)
	return uint64(i), ok && i >= 0
}

func finite(f float64) bool { return !math.IsNaN(f) && !math.IsInf(f, 0) }

// totalCmp es f64::total_cmp.
func totalCmp(l, r float64) int {
	a, b := int64(math.Float64bits(l)), int64(math.Float64bits(r))
	a ^= int64(uint64(a>>63) >> 1)
	b ^= int64(uint64(b>>63) >> 1)
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// unmarshalStrict rellena una estructura como lo hace serde con
// deny_unknown_fields: los campos son obligatorios salvo puntero, `any` o
// `serde:"default"`, ninguno se repite y `serde:"flatten"` recoge lo
// desconocido, donde gana la última copia.
func unmarshalStrict(data []byte, out any) error {
	if err := jsonx.Validate(data); err != nil {
		return err
	}
	return decode(jsonx.NewReader(data), reflect.ValueOf(out).Elem())
}

// decodeStrict es unmarshalStrict de un valor libre.
func decodeStrict(v any, out any) error {
	data, err := jsonx.Marshal(v)
	if err != nil {
		return err
	}
	return decode(jsonx.NewReader(data), reflect.ValueOf(out).Elem())
}

func decode(r *jsonx.Reader, out reflect.Value) error {
	t := out.Type()
	next := r.Peek()
	switch kind := t.Kind(); {
	case kind == reflect.Pointer && next != 'n':
		out.Set(reflect.New(t.Elem()))
		return decode(r, out.Elem())
	case kind == reflect.Struct && next == '{':
		return decodeStruct(r, out)
	case kind == reflect.Slice && next == '[':
		out.Set(reflect.MakeSlice(t, 0, 0))
		return eachItem(r, func() error {
			out.Grow(1)
			out.SetLen(out.Len() + 1)
			return decode(r, out.Index(out.Len()-1))
		})
	case kind == reflect.Map && next == '{':
		out.Set(reflect.MakeMap(t))
		return eachMember(r, func(key string) error {
			value := reflect.New(t.Elem()).Elem()
			err := decode(r, value)
			out.SetMapIndex(reflect.ValueOf(key), value)
			return err
		})
	}
	v, err := free(r)
	if err != nil {
		return err
	}
	if !set(out, v) {
		return fmt.Errorf("invalid type: %T, expected %s", v, t)
	}
	return nil
}

// set pone un valor libre en out si es de su tipo.
func set(out reflect.Value, v any) bool {
	ok := false
	switch out.Kind() {
	case reflect.Interface, reflect.Pointer:
		out.SetZero()
		if ok = v == nil; !ok && out.Kind() == reflect.Interface {
			out.Set(reflect.ValueOf(v))
			ok = true
		}
	case reflect.String:
		var s string
		s, ok = v.(string)
		out.SetString(s)
	case reflect.Bool:
		var b bool
		b, ok = v.(bool)
		out.SetBool(b)
	case reflect.Float64:
		var f float64
		f, ok = asF64(v)
		out.SetFloat(f)
	case reflect.Int:
		var u uint64
		u, ok = asU64(v)
		ok = ok && u <= math.MaxInt64
		out.SetInt(int64(u))
	case reflect.Uint32, reflect.Uint64:
		var u uint64
		u, ok = asU64(v)
		ok = ok && !out.OverflowUint(u)
		out.SetUint(u)
	}
	return ok
}

// repeated es un campo escrito dos veces; su rechazo no lleva la ruta.
type repeated string

func (e repeated) Error() string { return fmt.Sprintf("duplicate field `%s`", string(e)) }

func decodeStruct(r *jsonx.Reader, out reflect.Value) error {
	list := jsonx.Members(out.Type())
	out.SetZero()
	var seen uint64
	extra := map[string]any{}
	err := eachMember(r, func(key string) (err error) {
		i := slices.IndexFunc(list, func(m jsonx.Member) bool { return m.Name == key })
		if i < 0 {
			if !out.FieldByName("Extra").IsValid() {
				return fmt.Errorf("unknown field `%s`", key)
			}
			extra[key], err = free(r)
			return err
		}
		if seen&(1<<i) != 0 {
			return repeated(key)
		}
		seen |= 1 << i
		if err := decode(r, out.FieldByIndex(list[i].Index)); err != nil {
			if _, ok := err.(repeated); ok {
				return err
			}
			return fmt.Errorf("%s: %w", key, err)
		}
		return nil
	})
	if err != nil {
		return err
	}
	for i, m := range list {
		if k := m.Field.Type.Kind(); seen&(1<<i) == 0 && k != reflect.Pointer && k != reflect.Interface && m.Field.Tag.Get("serde") != "default" {
			return fmt.Errorf("missing field `%s`", m.Name)
		}
	}
	if len(extra) > 0 {
		out.FieldByName("Extra").Set(reflect.ValueOf(extra))
	}
	return nil
}

// marshalFlat escribe base y añade las claves extra (serde flatten), ordenadas.
func marshalFlat(base any, extra map[string]any) ([]byte, error) {
	data, err := jsonx.Marshal(base)
	if err != nil || len(extra) == 0 {
		return data, err
	}
	more, err := jsonx.Marshal(extra)
	if err != nil {
		return nil, err
	}
	data[len(data)-1] = ','
	return append(data, more[1:]...), nil
}
