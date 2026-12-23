package ipc

// Lector de una sola pasada para la foto y sus mensajes. encoding/json volvía a
// recorrer cada objeto anidado en cada nivel: 13 ms por foto de 47 coches.
// Parte de un JSON ya validado; aplica las reglas de serde: campos obligatorios,
// ninguno conocido repetido, null solo en opcionales y variantes cerradas.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"sync"
	"unicode/utf8"
)

// decodeWire valida y lee un documento entero en dst.
func decodeWire(data []byte, dst any) error {
	if !utf8.Valid(data) || loneSurrogate(data) || !json.Valid(data) {
		return ErrInvalidData
	}
	return decodeValid(data, dst)
}

// decodeValid lee JSON ya validado; en error dst queda como estaba.
func decodeValid(data []byte, dst any) error {
	target := reflect.ValueOf(dst).Elem()
	fresh := reflect.New(target.Type()).Elem()
	r := &reader{data: data}
	if err := decoderOf(fresh.Type())(r, fresh); err != nil {
		return err
	}
	target.Set(fresh)
	return nil
}

type reader struct {
	data []byte
	pos  int
}

// peek salta los blancos y devuelve el siguiente carácter.
func (r *reader) peek() byte {
	for ; r.pos < len(r.data); r.pos++ {
		switch c := r.data[r.pos]; c {
		case ' ', '\t', '\n', '\r':
		default:
			return c
		}
	}
	return 0
}

// next consume open o la coma entre elementos; false al llegar al cierre.
func (r *reader) next(close byte) bool {
	c := r.peek()
	if c == ',' {
		r.pos++
		c = r.peek()
	}
	if c == close {
		r.pos++
		return false
	}
	return true
}

func (r *reader) open(c byte) error {
	if r.peek() != c {
		return protocol("tipo inesperado")
	}
	r.pos++
	return nil
}

// token devuelve el texto del valor siguiente y lo consume.
func (r *reader) token() []byte {
	r.peek()
	start := r.pos
	depth := 0
	for ; r.pos < len(r.data); r.pos++ {
		switch r.data[r.pos] {
		case '"':
			for r.pos++; r.data[r.pos] != '"'; r.pos++ {
				if r.data[r.pos] == '\\' {
					r.pos++
				}
			}
			if depth == 0 {
				r.pos++
				return r.data[start:r.pos]
			}
		case '{', '[':
			depth++
		case '}', ']':
			if depth == 0 {
				return r.data[start:r.pos]
			}
			if depth--; depth == 0 {
				r.pos++
				return r.data[start:r.pos]
			}
		case ',', ' ', '\t', '\n', '\r':
			if depth == 0 {
				return r.data[start:r.pos]
			}
		}
	}
	return r.data[start:r.pos]
}

// text lee una cadena; sin escapes no hace falta interpretarla.
func (r *reader) text() ([]byte, error) {
	if r.peek() != '"' {
		return nil, protocol("se esperaba una cadena")
	}
	token := r.token()
	if bytes.IndexByte(token, '\\') < 0 {
		return token[1 : len(token)-1], nil
	}
	var s string
	err := json.Unmarshal(token, &s)
	return []byte(s), err
}

// key lee el nombre de un miembro y sus dos puntos.
func (r *reader) key() ([]byte, error) {
	key, err := r.text()
	if err != nil {
		return nil, err
	}
	return key, r.open(':')
}

type decoder func(*reader, reflect.Value) error

// Marcas de las formas de serde que no se deducen del tipo de Go.
type externalEnum interface{ externalEnum() }
type tupleStruct interface{ tupleStruct() }
type stringEnum interface{ variants() []string }
type qualityValue interface{ decodeQuality(*reader) error }

var decoders sync.Map // reflect.Type -> decoder

func decoderOf(t reflect.Type) decoder {
	if d, ok := decoders.Load(t); ok {
		return d.(decoder)
	}
	d, _ := decoders.LoadOrStore(t, newDecoder(t))
	return d.(decoder)
}

func notNull(r *reader) error {
	if r.peek() == 'n' {
		return protocol("valor nulo")
	}
	return nil
}

func newDecoder(t reflect.Type) decoder {
	// Su UnmarshalJSON llama a este lector: se lee como objeto.
	if t == reflect.TypeFor[SnapshotDTO]() {
		return objectDecoder(t)
	}
	zero := reflect.New(t).Interface()
	switch z := zero.(type) {
	case qualityValue:
		return func(r *reader, v reflect.Value) error { return v.Addr().Interface().(qualityValue).decodeQuality(r) }
	case externalEnum:
		return externalDecoder(t)
	case tupleStruct:
		return tupleDecoder
	case stringEnum:
		allowed := z.variants()
		return func(r *reader, v reflect.Value) error {
			text, err := r.text()
			if err != nil {
				return err
			}
			// Se guarda la constante: comparar y asignar no reserva.
			i := slices.IndexFunc(allowed, func(a string) bool { return a == string(text) })
			if i < 0 {
				return protocol("variante desconocida")
			}
			v.SetString(allowed[i])
			return nil
		}
	case json.Unmarshaler:
		return func(r *reader, v reflect.Value) error {
			if err := notNull(r); err != nil {
				return err
			}
			return v.Addr().Interface().(json.Unmarshaler).UnmarshalJSON(r.token())
		}
	}
	switch t.Kind() {
	case reflect.Pointer:
		elem := t.Elem()
		return func(r *reader, v reflect.Value) error {
			if r.peek() == 'n' {
				r.token()
				v.SetZero()
				return nil
			}
			v.Set(reflect.New(elem))
			return decoderOf(elem)(r, v.Elem())
		}
	case reflect.Struct:
		return objectDecoder(t)
	case reflect.Slice:
		elem := t.Elem()
		return func(r *reader, v reflect.Value) error {
			if err := r.open('['); err != nil {
				return err
			}
			decode := decoderOf(elem)
			for n := 0; r.next(']'); n++ {
				v.Grow(1)
				v.SetLen(n + 1)
				if err := decode(r, v.Index(n)); err != nil {
					return err
				}
			}
			return nil
		}
	case reflect.Array:
		return func(r *reader, v reflect.Value) error {
			if err := r.open('['); err != nil {
				return err
			}
			n := 0
			for ; r.next(']'); n++ {
				if n == v.Len() {
					return protocol("longitud de lista inválida")
				}
				if err := decoderOf(t.Elem())(r, v.Index(n)); err != nil {
					return err
				}
			}
			if n != v.Len() {
				return protocol("longitud de lista inválida")
			}
			return nil
		}
	case reflect.String:
		return func(r *reader, v reflect.Value) error {
			text, err := r.text()
			if err == nil {
				v.SetString(string(text))
			}
			return err
		}
	case reflect.Bool:
		return func(r *reader, v reflect.Value) error {
			switch string(r.token()) {
			case "true":
				v.SetBool(true)
			case "false":
				v.SetBool(false)
			default:
				return protocol("se esperaba un booleano")
			}
			return nil
		}
	case reflect.Uint8, reflect.Uint32, reflect.Uint64:
		return func(r *reader, v reflect.Value) error {
			r.peek()
			n, err := strconv.ParseUint(string(r.token()), 10, t.Bits())
			v.SetUint(n)
			return err
		}
	case reflect.Int8, reflect.Int32:
		return func(r *reader, v reflect.Value) error {
			r.peek()
			n, err := strconv.ParseInt(string(r.token()), 10, t.Bits())
			v.SetInt(n)
			return err
		}
	case reflect.Float64, reflect.Float32:
		return func(r *reader, v reflect.Value) error {
			r.peek()
			n, err := strconv.ParseFloat(string(r.token()), t.Bits())
			v.SetFloat(n)
			return err
		}
	}
	return func(*reader, reflect.Value) error { return fmt.Errorf("ipc: tipo sin lector %v", t) }
}

type member struct {
	index    int
	required bool
	tolerant bool
}

func objectDecoder(t reflect.Type) decoder {
	members := map[string]member{}
	var required uint64
	for i := range t.NumField() {
		field := t.Field(i)
		m := member{i, field.Tag.Get("required") == "true", field.Tag.Get("tolerant") == "true"}
		members[wireName(field)] = m
		if m.required {
			required |= 1 << i
		}
	}
	return func(r *reader, v reflect.Value) error {
		if err := r.open('{'); err != nil {
			return err
		}
		var seen uint64
		for r.next('}') {
			key, err := r.key()
			if err != nil {
				return err
			}
			m, ok := members[string(key)]
			if !ok {
				r.token()
				continue
			}
			if seen&(1<<m.index) != 0 {
				return fmt.Errorf("campo repetido %q", key)
			}
			seen |= 1 << m.index
			field := v.Field(m.index)
			if m.tolerant {
				err = decodeTolerant(r.tokenAfterSpace(), field)
			} else {
				err = decoderOf(field.Type())(r, field)
			}
			if err != nil {
				return fmt.Errorf("%s: %w", key, err)
			}
		}
		if missing := required &^ seen; missing != 0 {
			for name, m := range members {
				if missing&(1<<m.index) != 0 {
					return fmt.Errorf("falta el campo %q", name)
				}
			}
		}
		return nil
	}
}

func (r *reader) tokenAfterSpace() []byte { r.peek(); return r.token() }

// decodeTolerant deja el puntero vacío si no entiende el valor (un aviso
// futuro); solo falla lo que tampoco leería serde::Value.
func decodeTolerant(raw []byte, field reflect.Value) error {
	if err := validateEventJSON(raw); err != nil {
		return err
	}
	value := reflect.New(field.Type().Elem())
	if decodeObject(raw, value.Interface(), false) == nil {
		field.Set(value)
	}
	return nil
}

func externalDecoder(t reflect.Type) decoder {
	variants := map[string]int{}
	for i := range t.NumField() {
		variants[wireName(t.Field(i))] = i
	}
	unit := reflect.TypeFor[*struct{}]()
	return func(r *reader, v reflect.Value) error {
		object := r.peek() == '{'
		var tag []byte
		var err error
		if object {
			r.pos++
			if !r.next('}') {
				return protocol("falta la variante")
			}
			tag, err = r.key()
		} else {
			tag, err = r.text()
		}
		if err != nil {
			return err
		}
		i, ok := variants[string(tag)]
		if !ok {
			return protocol("variante desconocida")
		}
		field := v.Field(i)
		switch {
		case field.Type() == unit:
			// serde admite también {"variante":null}.
			if object && string(r.tokenAfterSpace()) != "null" {
				return protocol("variante sin datos")
			}
			field.Set(reflect.ValueOf(unitVariant))
		case !object:
			return protocol("faltan datos de la variante")
		default:
			field.Set(reflect.New(field.Type().Elem()))
			if err := decoderOf(field.Type().Elem())(r, field.Elem()); err != nil {
				return err
			}
		}
		if object && r.next('}') {
			return protocol("más de una variante")
		}
		return nil
	}
}

func tupleDecoder(r *reader, v reflect.Value) error {
	if err := r.open('['); err != nil {
		return err
	}
	n := 0
	for ; r.next(']'); n++ {
		if n == v.NumField() {
			return protocol("longitud de tupla inválida")
		}
		if err := decoderOf(v.Field(n).Type())(r, v.Field(n)); err != nil {
			return err
		}
	}
	if n != v.NumField() {
		return protocol("longitud de tupla inválida")
	}
	return nil
}

func (q *WireQuality[T]) decodeQuality(r *reader) error {
	if r.peek() != '{' {
		text, err := r.text()
		switch {
		case err != nil:
			return err
		case string(text) == "not_requested":
			q.Tag = QualityNotRequested
		case string(text) == "unavailable":
			q.Tag = QualityUnavailable
		default:
			return protocol("calidad desconocida")
		}
		return nil
	}
	r.pos++
	if !r.next('}') {
		return protocol("calidad inválida")
	}
	key, err := r.key()
	if err != nil {
		return err
	}
	tag := slices.IndexFunc(qualityNames[:], func(name string) bool { return name == string(key) })
	if tag < int(QualityReliable) {
		return protocol("calidad desconocida")
	}
	q.Tag = QualityTag(tag)
	value := reflect.ValueOf(&q.Value).Elem()
	if err := decoderOf(value.Type())(r, value); err != nil {
		return err
	}
	if r.next('}') {
		return protocol("calidad inválida")
	}
	return nil
}
