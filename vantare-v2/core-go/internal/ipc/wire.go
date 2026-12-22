package ipc

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"vantare/core/internal/jsonx"
)

func protocol(reason string) error { return fmt.Errorf("protocolo: %s", reason) }

type VersionError struct{ Got uint32 }

func (e VersionError) Error() string { return fmt.Sprintf("versión %d no admitida", e.Got) }

type WireDuration struct {
	Secs  uint64 `json:"secs" required:"true"`
	Nanos uint32 `json:"nanos" required:"true"`
}

func (d *WireDuration) UnmarshalJSON(data []byte) error {
	type wire WireDuration
	return decodeObject(data, (*wire)(d), false)
}
func durationToWire(d time.Duration) WireDuration {
	return WireDuration{uint64(d / time.Second), uint32(d % time.Second)}
}
func (d WireDuration) duration() (time.Duration, error) {
	const max = uint64(1<<63 - 1)
	n := uint64(d.Nanos)
	if d.Secs > (max-n)/uint64(time.Second) {
		return 0, protocol("duración fuera de rango")
	}
	return time.Duration(d.Secs*uint64(time.Second) + n), nil
}

type QualityTag uint8

const (
	QualityNotRequested QualityTag = iota
	QualityUnavailable
	QualityReliable
	QualityEstimated
	QualityStale
)

var qualityNames = [...]string{"not_requested", "unavailable", "reliable", "estimated", "stale"}

type WireQuality[T any] struct {
	Tag   QualityTag
	Value T
}

func (q WireQuality[T]) IsZero() bool { return q.Tag == QualityNotRequested }
func (q WireQuality[T]) MarshalJSON() ([]byte, error) {
	if q.Tag > QualityStale {
		return nil, protocol("calidad desconocida")
	}
	if q.Tag < QualityReliable {
		return strconv.AppendQuote(nil, qualityNames[q.Tag]), nil
	}
	switch value := any(q.Value).(type) {
	case jsonx.F64:
		return append(jsonx.AppendFloat(append([]byte{'{'}, strconv.Quote(qualityNames[q.Tag])+":"...), float64(value), 64), '}'), nil
	default:
		body, err := jsonx.Marshal(q.Value)
		if err != nil {
			return nil, err
		}
		return append(append(append([]byte{'{'}, strconv.Quote(qualityNames[q.Tag])+":"...), body...), '}'), nil
	}
}
func (q *WireQuality[T]) UnmarshalJSON(data []byte) error {
	var value WireQuality[T]
	if len(data) > 0 && data[0] == '"' {
		switch string(data) {
		case "\"not_requested\"":
		case "\"unavailable\"":
			value.Tag = QualityUnavailable
		default:
			return protocol("calidad desconocida")
		}
	} else {
		members, err := objectMembers(data)
		if err != nil {
			return err
		}
		if len(members) != 1 {
			return protocol("calidad inválida")
		}
		for k, raw := range members {
			tag := slices.Index(qualityNames[:], k)
			if tag < int(QualityReliable) {
				return protocol("calidad desconocida")
			}
			value.Tag = QualityTag(tag)
			if err := decodeWireValue(raw, &value.Value); err != nil {
				return err
			}
		}
	}
	*q = value
	return nil
}

type CarClassDTO struct {
	ID   uint32
	Name string
}

func (c CarClassDTO) MarshalJSON() ([]byte, error)     { return jsonx.Marshal([2]any{c.ID, c.Name}) }
func (c *CarClassDTO) UnmarshalJSON(data []byte) error { return readTuple(data, &c.ID, &c.Name) }

type FuelLapDTO struct {
	Lap    uint32
	Liters jsonx.F64
}

func (f FuelLapDTO) MarshalJSON() ([]byte, error)     { return jsonx.Marshal([2]any{f.Lap, f.Liters}) }
func (f *FuelLapDTO) UnmarshalJSON(data []byte) error { return readTuple(data, &f.Lap, &f.Liters) }
func readTuple(data []byte, values ...any) error {
	var parts []json.RawMessage
	if err := json.Unmarshal(data, &parts); err != nil {
		return err
	}
	if len(parts) != len(values) {
		return protocol("longitud de tupla inválida")
	}
	for i, v := range values {
		if err := decodeWireValue(parts[i], v); err != nil {
			return err
		}
	}
	return nil
}

func decodeEnum[T ~string](data []byte, dst *T, fallback T, allowed ...T) error {
	var decoded string
	if err := json.Unmarshal(data, &decoded); err != nil {
		return err
	}
	value := T(decoded)
	if slices.Contains(allowed, value) {
		*dst = value
		return nil
	}
	if fallback != "" {
		*dst = fallback
		return nil
	}
	return protocol("variante desconocida")
}

func objectMembers(data []byte) (map[string]json.RawMessage, error) {
	d := json.NewDecoder(bytes.NewReader(data))
	token, err := d.Token()
	if err != nil {
		return nil, err
	}
	if token != json.Delim('{') {
		return nil, protocol("se esperaba un objeto")
	}
	out := make(map[string]json.RawMessage)
	for d.More() {
		key, err := d.Token()
		if err != nil {
			return nil, err
		}
		name := key.(string)
		if _, ok := out[name]; ok {
			return nil, fmt.Errorf("campo repetido %q", name)
		}
		var raw json.RawMessage
		if err = d.Decode(&raw); err != nil {
			return nil, err
		}
		out[name] = raw
	}
	if _, err = d.Token(); err != nil {
		return nil, err
	}
	if _, err = d.Token(); err != io.EOF {
		return nil, protocol("datos después del objeto")
	}
	return out, nil
}

func wireName(field reflect.StructField) string {
	if name := field.Tag.Get("wire"); name != "" {
		return name
	}
	name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
	return name
}
func decodeObject(data []byte, dst any, strict bool) error {
	members, err := objectMembers(data)
	if err != nil {
		return err
	}
	target := reflect.ValueOf(dst).Elem()
	fresh := reflect.New(target.Type()).Elem()
	for i := range fresh.NumField() {
		field := fresh.Type().Field(i)
		key := wireName(field)
		raw, ok := members[key]
		if !ok {
			if field.Tag.Get("required") == "true" {
				return fmt.Errorf("falta el campo %q", key)
			}
			continue
		}
		delete(members, key)
		if err := decodeField(raw, field, fresh.Field(i)); err != nil {
			return err
		}
	}
	if strict && len(members) > 0 {
		for name := range members {
			return fmt.Errorf("campo desconocido %q", name)
		}
	}
	target.Set(fresh)
	return nil
}
func decodeField(raw []byte, field reflect.StructField, dst reflect.Value) error {
	if err := decodeWireValue(raw, dst.Addr().Interface()); err != nil {
		return fmt.Errorf("%s: %w", wireName(field), err)
	}
	if check := field.Tag.Get("checked"); check != "" {
		if !validLauncherField(check, dst.String()) {
			return fmt.Errorf("campo %s inválido", wireName(field))
		}
	}
	return nil
}
func decodeWireValue(raw []byte, dst any) error {
	value := reflect.ValueOf(dst).Elem()
	switch value.Kind() {
	case reflect.Pointer:
	case reflect.Slice:
		if value.Type() == reflect.TypeFor[json.RawMessage]() {
			break
		}
		fallthrough
	default:
		if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
			return protocol("valor nulo")
		}
	}
	// Elemento a elemento: encoding/json dejaría un null como valor cero.
	list := value.Kind() == reflect.Slice && value.Type().Elem().Kind() != reflect.Uint8 && value.Type() != reflect.TypeFor[json.RawMessage]()
	if value.Kind() == reflect.Array || list {
		var parts []json.RawMessage
		if err := json.Unmarshal(raw, &parts); err != nil {
			return err
		}
		if list {
			value.Set(reflect.MakeSlice(value.Type(), len(parts), len(parts)))
		} else if len(parts) != value.Len() {
			return protocol("longitud de lista inválida")
		}
		for i, part := range parts {
			if err := decodeWireValue(part, value.Index(i).Addr().Interface()); err != nil {
				return err
			}
		}
		return nil
	}
	return json.Unmarshal(raw, dst)
}

func marshalTagged(v any, tag string, variants map[string][]string) ([]byte, error) {
	fields, ok := variants[tag]
	if !ok {
		return nil, protocol("variante desconocida")
	}
	value := reflect.ValueOf(v)
	tagName := wireName(value.Type().Field(0))
	body := strconv.AppendQuote([]byte{'{'}, tagName)
	body = append(body, ':')
	body = strconv.AppendQuote(body, tag)
	for _, name := range fields {
		field, _ := value.Type().FieldByName(name)
		data, err := marshalWireValue(value.FieldByIndex(field.Index))
		if err != nil {
			return nil, err
		}
		body = append(body, ',')
		body = strconv.AppendQuote(body, wireName(field))
		body = append(body, ':')
		body = append(body, data...)
	}
	return append(body, '}'), nil
}

func unmarshalTagged(data []byte, dst any, variants map[string][]string) error {
	members, err := objectMembers(data)
	if err != nil {
		return err
	}
	target := reflect.ValueOf(dst).Elem()
	fresh := reflect.New(target.Type()).Elem()
	tagKey := wireName(fresh.Type().Field(0))
	var tag string
	if len(members[tagKey]) == 0 {
		return fmt.Errorf("falta el campo %q", tagKey)
	}
	if err = json.Unmarshal(members[tagKey], &tag); err != nil {
		return err
	}
	keys, ok := variants[tag]
	if !ok {
		return protocol("variante desconocida")
	}
	delete(members, tagKey)
	fresh.Field(0).SetString(tag)
	for _, name := range keys {
		field, _ := fresh.Type().FieldByName(name)
		key := wireName(field)
		raw, ok := members[key]
		if !ok {
			if field.Tag.Get("required") == "true" {
				return fmt.Errorf("falta el campo %q", key)
			}
			continue
		}
		delete(members, key)
		if err = decodeField(raw, field, fresh.FieldByIndex(field.Index)); err != nil {
			return err
		}
	}
	// serde ignora lo que sobre en una variante sin datos (lista nil), aunque
	// el tipo prohíba campos desconocidos; una estructura vacía sí los rechaza.
	if len(members) > 0 && keys != nil {
		for k := range members {
			return fmt.Errorf("campo desconocido %q", k)
		}
	}
	target.Set(fresh)
	return nil
}

func marshalExternal(v any) ([]byte, error) {
	value := reflect.ValueOf(v)
	index := -1
	for i := range value.NumField() {
		if value.Field(i).IsNil() {
			continue
		}
		if index >= 0 {
			return nil, protocol("más de una variante")
		}
		index = i
	}
	if index < 0 {
		return nil, protocol("falta la variante")
	}
	payload := value.Field(index).Elem()
	tag := wireName(value.Type().Field(index))
	if payload.Type() == reflect.TypeFor[struct{}]() {
		return strconv.AppendQuote(nil, tag), nil
	}
	data, err := marshalWireValue(payload)
	if err != nil {
		return nil, err
	}
	head := strconv.AppendQuote([]byte{'{'}, tag)
	return append(append(append(head, ':'), data...), '}'), nil
}

func unmarshalExternal(data []byte, dst any) error {
	var tag string
	var payload json.RawMessage
	if len(data) > 0 && data[0] == '"' {
		if err := json.Unmarshal(data, &tag); err != nil {
			return err
		}
	} else {
		members, err := objectMembers(data)
		if err != nil {
			return err
		}
		if len(members) != 1 {
			return protocol("se esperaba una variante")
		}
		for tag, payload = range members {
		}
	}
	target := reflect.ValueOf(dst).Elem()
	fresh := reflect.New(target.Type()).Elem()
	for i := range fresh.NumField() {
		if wireName(fresh.Type().Field(i)) != tag {
			continue
		}
		field := fresh.Field(i)
		decoded := reflect.New(field.Type().Elem())
		if decoded.Elem().Type() == reflect.TypeFor[struct{}]() {
			if payload != nil {
				return protocol("variante sin datos")
			}
		} else {
			if payload == nil {
				return protocol("faltan datos de la variante")
			}
			var err error
			if _, custom := decoded.Interface().(json.Unmarshaler); !custom && decoded.Elem().Kind() == reflect.Struct {
				err = decodeObject(payload, decoded.Interface(), false)
			} else {
				err = decodeWireValue(payload, decoded.Interface())
			}
			if err != nil {
				return err
			}
		}
		field.Set(decoded)
		target.Set(fresh)
		return nil
	}
	return protocol("variante desconocida")
}

func marshalWireValue(v reflect.Value) ([]byte, error) {
	if v.Kind() == reflect.Slice && v.IsNil() && v.Type() != reflect.TypeFor[json.RawMessage]() {
		return []byte("[]"), nil
	}
	return jsonx.Marshal(v.Interface())
}
