package ipc

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"reflect"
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

// Vec es un Vec de Rust: vacío se escribe [], nunca null.
type Vec[T any] []T

func (v Vec[T]) MarshalJSON() ([]byte, error) { return jsonx.Marshal(orEmpty([]T(v))) }

type CarClassDTO struct {
	ID   uint32
	Name string
}

func (c CarClassDTO) MarshalJSON() ([]byte, error) { return jsonx.Marshal([2]any{c.ID, c.Name}) }
func (CarClassDTO) tupleStruct()                   {}

type FuelLapDTO struct {
	Lap    uint32
	Liters jsonx.F64
}

func (f FuelLapDTO) MarshalJSON() ([]byte, error) { return jsonx.Marshal([2]any{f.Lap, f.Liters}) }
func (FuelLapDTO) tupleStruct()                   {}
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

func marshalTagged(v tagged) ([]byte, error) {
	value := reflect.ValueOf(v)
	tag := value.Field(0).String()
	if tag == "" && value.Type() == reflect.TypeFor[AccessState]() {
		tag = AccessStateNoCredential
	}
	fields, ok := v.variantFields()[tag]
	if !ok {
		return nil, protocol("variante desconocida")
	}
	tagName := wireName(value.Type().Field(0))
	body := strconv.AppendQuote([]byte{'{'}, tagName)
	body = append(body, ':')
	body = strconv.AppendQuote(body, tag)
	for _, name := range fields {
		field, _ := value.Type().FieldByName(name)
		data, err := jsonx.Marshal(value.FieldByIndex(field.Index).Interface())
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
	data, err := jsonx.Marshal(payload.Interface())
	if err != nil {
		return nil, err
	}
	head := strconv.AppendQuote([]byte{'{'}, tag)
	return append(append(append(head, ':'), data...), '}'), nil
}
