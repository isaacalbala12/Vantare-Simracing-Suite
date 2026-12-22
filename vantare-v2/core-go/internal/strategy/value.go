// Package strategy es el documento Strategy y el cálculo determinista de
// estrategia. Referencia: vantare-v2/native/strategy.
package strategy

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"reflect"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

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

// ParseValue lee un valor JSON con los mismos tipos y redondeos que serde_json.
func ParseValue(data []byte) (any, error) { return parseValue(data, true) }

func parseValue(data []byte, serde bool) (any, error) {
	if !utf8.Valid(data) {
		return nil, errors.New("invalid utf-8")
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	var v any
	if err := d.Decode(&v); err != nil {
		return nil, err
	}
	if len(bytes.TrimLeft(data[d.InputOffset():], " \t\r\n")) != 0 {
		return nil, errors.New("trailing characters")
	}
	return convert(v, serde, 0)
}

func convert(v any, serde bool, depth int) (any, error) {
	if depth > 127 {
		return nil, errors.New("recursion limit exceeded")
	}
	var err error
	switch t := v.(type) {
	case map[string]any:
		for k, inner := range t {
			if t[k], err = convert(inner, serde, depth+1); err != nil {
				return nil, err
			}
		}
	case []any:
		for i, inner := range t {
			if t[i], err = convert(inner, serde, depth+1); err != nil {
				return nil, err
			}
		}
	case json.Number:
		return number(string(t), serde)
	}
	return v, nil
}

func number(s string, serde bool) (any, error) {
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
	if serde {
		f = serdeFloat(s, f)
	}
	return F64(f), nil
}

// serdeFloat repite el redondeo de serde_json sin `float_roundtrip`: cifras en
// un u64, a f64, y una sola multiplicación o división por la potencia de diez.
// Difiere del redondeo correcto solo en literales de más de 15 cifras.
func serdeFloat(s string, correct float64) float64 {
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	exp := 0
	if i := strings.IndexAny(s, "eE"); i >= 0 {
		e, err := strconv.Atoi(s[i+1:])
		if err != nil {
			return correct
		}
		exp, s = e, s[:i]
	}
	var sig uint64
	fraction, full := false, false
	for _, c := range []byte(s) {
		if c == '.' {
			fraction = true
			continue
		}
		digit := uint64(c - '0')
		if full || sig > (math.MaxUint64-digit)/10 {
			full = true
			if !fraction {
				exp++
			}
			continue
		}
		sig = sig*10 + digit
		if fraction {
			exp--
		}
	}
	if exp < -308 || exp > 308 {
		return correct
	}
	f := float64(sig)
	if exp < 0 {
		f /= math.Pow10(-exp)
	} else {
		f *= math.Pow10(exp)
	}
	if neg {
		f = -f
	}
	return f
}

// tree convierte un valor de Go en su forma JSON libre (json!(x) de Rust).
func tree(v any) any {
	data, err := jsonx.Marshal(v)
	if err != nil {
		return nil
	}
	out, err := parseValue(data, false)
	if err != nil {
		return nil
	}
	return out
}

// normalize copia un valor libre dando a cada número su tipo canónico, para que
// un float64 del llamante no se escriba como entero.
func normalize(v any) any {
	switch t := v.(type) {
	case nil, string, bool, int64, F64:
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
		return F64(t)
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

func deepCopy(v any) any {
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, inner := range t {
			out[k] = deepCopy(inner)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, inner := range t {
			out[i] = deepCopy(inner)
		}
		return out
	}
	return v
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

// parseRFC3339 acepta lo mismo que chrono::DateTime::parse_from_rfc3339.
func parseRFC3339(s string) (time.Time, error) {
	invalid := errors.New("input contains invalid characters")
	if len(s) < 20 || (s[10] != 'T' && s[10] != 't' && s[10] != ' ') {
		return time.Time{}, invalid
	}
	normal := s[:10] + "T" + s[11:]
	if strings.HasSuffix(normal, "z") {
		normal = normal[:len(normal)-1] + "Z"
	}
	leap := normal[17:19] == "60"
	if leap {
		normal = normal[:17] + "59" + normal[19:]
	}
	t, err := time.Parse(time.RFC3339Nano, normal)
	if err != nil || strings.Contains(normal, ",") {
		return time.Time{}, invalid
	}
	if leap {
		t = t.Add(time.Second)
	}
	return t, nil
}

// decodeStrict rellena una estructura como lo hace serde con
// deny_unknown_fields: los campos son obligatorios salvo puntero, `any` o
// `serde:"default"`; `serde:"flatten"` recoge lo desconocido.
func decodeStrict(v any, out any) error {
	return decodeInto(v, reflect.ValueOf(out).Elem())
}

func unmarshalStrict(data []byte, out any) error {
	v, err := ParseValue(data)
	if err != nil {
		return err
	}
	return decodeStrict(v, out)
}

func invalidType(v any, want reflect.Type) error {
	return fmt.Errorf("invalid type: %T, expected %s", v, want)
}

func decodeInto(v any, out reflect.Value) error {
	t := out.Type()
	switch t.Kind() {
	case reflect.Interface:
		if v != nil {
			out.Set(reflect.ValueOf(v))
		} else {
			out.SetZero()
		}
		return nil
	case reflect.Pointer:
		if v == nil {
			out.SetZero()
			return nil
		}
		out.Set(reflect.New(t.Elem()))
		return decodeInto(v, out.Elem())
	case reflect.String:
		s, ok := v.(string)
		if !ok {
			return invalidType(v, t)
		}
		out.SetString(s)
	case reflect.Bool:
		b, ok := v.(bool)
		if !ok {
			return invalidType(v, t)
		}
		out.SetBool(b)
	case reflect.Float64:
		f, ok := asF64(v)
		if !ok {
			return invalidType(v, t)
		}
		out.SetFloat(f)
	case reflect.Int:
		u, ok := asU64(v)
		if !ok || u > math.MaxInt64 {
			return invalidType(v, t)
		}
		out.SetInt(int64(u))
	case reflect.Uint32, reflect.Uint64:
		u, ok := asU64(v)
		if !ok || out.OverflowUint(u) {
			return invalidType(v, t)
		}
		out.SetUint(u)
	case reflect.Slice:
		a, ok := v.([]any)
		if !ok {
			return invalidType(v, t)
		}
		s := reflect.MakeSlice(t, len(a), len(a))
		for i, inner := range a {
			if err := decodeInto(inner, s.Index(i)); err != nil {
				return err
			}
		}
		out.Set(s)
	case reflect.Map:
		m, ok := v.(map[string]any)
		if !ok {
			return invalidType(v, t)
		}
		result := reflect.MakeMapWithSize(t, len(m))
		for k, inner := range m {
			value := reflect.New(t.Elem()).Elem()
			if err := decodeInto(inner, value); err != nil {
				return err
			}
			result.SetMapIndex(reflect.ValueOf(k), value)
		}
		out.Set(result)
	case reflect.Struct:
		return decodeStruct(v, out)
	default:
		return invalidType(v, t)
	}
	return nil
}

func decodeStruct(v any, out reflect.Value) error {
	t := out.Type()
	m, ok := v.(map[string]any)
	if !ok {
		return invalidType(v, t)
	}
	seen := 0
	flatten := -1
	known := make(map[string]bool, t.NumField())
	out.SetZero()
	for i := range t.NumField() {
		field := t.Field(i)
		rule := field.Tag.Get("serde")
		if rule == "flatten" {
			flatten = i
			continue
		}
		name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
		known[name] = true
		value, present := m[name]
		if !present {
			k := field.Type.Kind()
			if rule != "default" && k != reflect.Pointer && k != reflect.Interface {
				return fmt.Errorf("missing field `%s`", name)
			}
			continue
		}
		seen++
		if err := decodeInto(value, out.Field(i)); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
	}
	if seen == len(m) {
		return nil
	}
	extra := map[string]any{}
	for k, value := range m {
		if !known[k] {
			if flatten < 0 {
				return fmt.Errorf("unknown field `%s`", k)
			}
			extra[k] = value
		}
	}
	out.Field(flatten).Set(reflect.ValueOf(extra))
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
