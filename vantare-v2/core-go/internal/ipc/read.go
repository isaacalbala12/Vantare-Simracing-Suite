package ipc

// Lectura estricta única, de una sola pasada, con las reglas de serde:
// obligatorios, ninguno conocido repetido, null solo en opcionales y variantes
// cerradas. Mandan las etiquetas required, checked y tolerant, y la marca denyUnknown.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/bits"
	"reflect"
	"slices"
	"strconv"
	"sync"

	"vantare/core/internal/jsonx"
)

// decodeWire valida y lee un mensaje de fotos (lo desconocido se ignora).
func decodeWire(data []byte, dst any) error {
	if !jsonx.Syntax(data) {
		return ErrInvalidData
	}
	return decode(data, dst, false)
}

// strictJSON es el UnmarshalJSON de los documentos que prohíben lo desconocido.
func strictJSON(data []byte, dst any) error { return decodeObject(data, dst, true) }

// decodeObject lee un documento aún sin validar.
func decodeObject(data []byte, dst any, strict bool) error {
	if !json.Valid(data) {
		return ErrInvalidData
	}
	return decode(data, dst, strict)
}

// decode lee JSON ya validado sobre cero; en error dst queda como estaba.
func decode(data []byte, dst any, strict bool) error {
	target := reflect.ValueOf(dst).Elem()
	fresh := reflect.New(target.Type()).Elem()
	if err := decoderOf(fresh.Type())(&reader{data: data, strict: strict}, fresh); err != nil {
		return err
	}
	target.Set(fresh)
	return nil
}

type reader struct {
	data   []byte
	pos    int
	strict bool // lo desconocido es un error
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
type tagged interface{ variantFields() map[string][]string }
type customJSON interface{ customJSON() }
type defaulted interface{ setDefaults() }
type fallbackEnum interface{ fallback() string }

var decoders sync.Map // reflect.Type -> decoder

func decoderOf(t reflect.Type) decoder {
	if d, ok := decoders.Load(t); ok {
		return d.(decoder)
	}
	read := newDecoder(t)
	if _, ok := reflect.New(t).Interface().(denyUnknown); ok {
		read = strictly(read)
	}
	d, _ := decoders.LoadOrStore(t, read)
	return d.(decoder)
}

func strictly(read decoder) decoder {
	return func(r *reader, v reflect.Value) error {
		outer := r.strict
		r.strict = true
		defer func() { r.strict = outer }()
		return read(r, v)
	}
}

func notNull(r *reader) error {
	if r.peek() == 'n' {
		return protocol("valor nulo")
	}
	return nil
}

func newDecoder(t reflect.Type) decoder {
	if t == reflect.TypeFor[json.RawMessage]() {
		return func(r *reader, v reflect.Value) error {
			v.SetBytes(bytes.Clone(r.tokenAfterSpace()))
			return nil
		}
	}
	if d := domainDecoder(t); d != nil {
		return d
	}
	if isQuality(t) {
		return qualityDecoder(t)
	}
	switch z := reflect.New(t).Interface().(type) {
	case externalEnum:
		return externalDecoder(t)
	case tupleStruct:
		return tupleDecoder
	case tagged:
		return taggedDecoder(t, z.variantFields())
	case stringEnum:
		allowed, other := z.variants(), ""
		if f, ok := z.(fallbackEnum); ok {
			other = f.fallback()
		}
		return func(r *reader, v reflect.Value) error {
			text, err := r.text()
			if err != nil {
				return err
			}
			// Se guarda la constante: comparar y asignar no reserva.
			i := slices.IndexFunc(allowed, func(a string) bool { return a == string(text) })
			switch {
			case i >= 0:
				v.SetString(allowed[i])
			case other != "":
				v.SetString(other)
			default:
				return protocol("variante desconocida")
			}
			return nil
		}
	case json.Unmarshaler:
		// Las estructuras de ipc se leen por reflexión: su UnmarshalJSON es
		// la puerta para encoding/json y volvería aquí.
		if _, custom := z.(customJSON); custom || t.Kind() != reflect.Struct || t.PkgPath() != reflect.TypeFor[reader]().PkgPath() {
			return func(r *reader, v reflect.Value) error {
				if err := notNull(r); err != nil {
					return err
				}
				return v.Addr().Interface().(json.Unmarshaler).UnmarshalJSON(r.token())
			}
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
			// En un documento, [] es una lista vacía; en una foto, nil y sin reservar.
			if r.strict {
				v.Set(reflect.MakeSlice(t, 0, 0))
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
	case reflect.Map:
		return func(r *reader, v reflect.Value) error {
			if err := r.open('{'); err != nil {
				return err
			}
			// En un mapa de serde gana la última copia.
			v.Set(reflect.MakeMap(t))
			for r.next('}') {
				key, err := r.key()
				if err != nil {
					return err
				}
				value := reflect.New(t.Elem()).Elem()
				if err := decoderOf(t.Elem())(r, value); err != nil {
					return err
				}
				v.SetMapIndex(reflect.ValueOf(string(key)).Convert(t.Key()), value)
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
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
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
	name              string
	path              []int
	required          bool
	tolerant, checked string
	// Solo en la foto: la señal que lo entrega y si puede no venir pedida.
	signalled, absent bool
	signal            Signal
}

func memberOf(field reflect.StructField) member {
	tag := field.Tag.Get
	m := member{name: wireName(field), path: field.Index, required: tag("required") == "true",
		tolerant: tag("tolerant"), checked: tag("checked"), absent: tag("absent") == "true"}
	if name, ok := field.Tag.Lookup("signal"); ok {
		m.signalled, m.signal = true, Signal(slices.Index(signalNames[:], name))
	}
	return m
}

var members sync.Map // reflect.Type -> []member

// membersOf son los miembros de t en el cable; los de un campo flat:"true" van
// en el mismo objeto.
func membersOf(t reflect.Type) []member {
	if m, ok := members.Load(t); ok {
		return m.([]member)
	}
	var list []member
	for i := range t.NumField() {
		field := t.Field(i)
		switch {
		case field.Tag.Get("flat") == "true":
			for _, m := range membersOf(field.Type) {
				m.path = append([]int{i}, m.path...)
				list = append(list, m)
			}
		case wireName(field) != "-":
			list = append(list, memberOf(field))
		}
	}
	m, _ := members.LoadOrStore(t, list)
	return m.([]member)
}

func (m member) decode(r *reader, field reflect.Value) error {
	if m.tolerant != "" {
		return decodeTolerant(r.tokenAfterSpace(), field, m.tolerant == "strict")
	}
	if err := decoderOf(field.Type())(r, field); err != nil {
		return err
	}
	if m.checked != "" && !validLauncherField(m.checked, field.String()) {
		return protocol("campo inválido")
	}
	return nil
}

// markNotRequested prepara una calidad, o una lista fija, antes de leerla.
func markNotRequested(v reflect.Value) {
	switch {
	case isQuality(v.Type()):
		v.Field(0).SetUint(uint64(notRequested))
	case v.Kind() == reflect.Array:
		for i := range v.Len() {
			markNotRequested(v.Index(i))
		}
	}
}

func objectDecoder(t reflect.Type) decoder {
	list := membersOf(t)
	byName := make(map[string]int, len(list))
	var required uint64
	var marked []int // señales que no pueden faltar
	for i, m := range list {
		byName[m.name] = i
		if m.required {
			required |= 1 << i
		}
		if m.signalled && !m.absent {
			marked = append(marked, i)
		}
	}
	return func(r *reader, v reflect.Value) error {
		if err := r.open('{'); err != nil {
			return err
		}
		if d, ok := v.Addr().Interface().(defaulted); ok {
			d.setDefaults()
		}
		for _, i := range marked {
			markNotRequested(v.FieldByIndex(list[i].path))
		}
		var seen uint64
		for r.next('}') {
			key, err := r.key()
			if err != nil {
				return err
			}
			i, ok := byName[string(key)]
			if !ok {
				if r.strict {
					return fmt.Errorf("campo desconocido %q", key)
				}
				r.token()
				continue
			}
			if seen&(1<<i) != 0 {
				return fmt.Errorf("campo repetido %q", key)
			}
			seen |= 1 << i
			if err := list[i].decode(r, v.FieldByIndex(list[i].path)); err != nil {
				return fmt.Errorf("%s: %w", key, err)
			}
		}
		if missing := required &^ seen; missing != 0 {
			return fmt.Errorf("falta el campo %q", list[bits.TrailingZeros64(missing)].name)
		}
		return nil
	}
}

// taggedDecoder lee un enum etiquetado por dentro: el primer campo de t es la
// etiqueta y fields dice qué campos tiene cada variante.
func taggedDecoder(t reflect.Type, fields map[string][]string) decoder {
	tagName := wireName(t.Field(0))
	return func(r *reader, v reflect.Value) error {
		members, err := objectMembers(r.tokenAfterSpace())
		if err != nil {
			return err
		}
		var tag string
		if json.Unmarshal(members[tagName], &tag) != nil {
			return fmt.Errorf("falta el campo %q", tagName)
		}
		names, ok := fields[tag]
		if !ok {
			return protocol("variante desconocida")
		}
		delete(members, tagName)
		v.Field(0).SetString(tag)
		for _, name := range names {
			field, _ := t.FieldByName(name)
			key := wireName(field)
			raw, ok := members[key]
			m := memberOf(field)
			if !ok {
				if m.required {
					return fmt.Errorf("falta el campo %q", key)
				}
				continue
			}
			delete(members, key)
			if err := m.decode(&reader{data: raw, strict: r.strict}, v.FieldByIndex(field.Index)); err != nil {
				return fmt.Errorf("%s: %w", key, err)
			}
		}
		// serde ignora lo que sobre en una variante sin datos (lista nil); una
		// variante vacía ([]string{}) sí lo rechaza.
		for name := range members {
			if names != nil {
				return fmt.Errorf("campo desconocido %q", name)
			}
		}
		return nil
	}
}

func (r *reader) tokenAfterSpace() []byte { r.peek(); return r.token() }

// decodeTolerant deja el puntero vacío si no entiende el valor (algo futuro);
// solo falla lo que tampoco leería serde::Value. En modo estricto se lee como
// un Value: gana la última clave repetida.
func decodeTolerant(raw []byte, field reflect.Value, strict bool) error {
	if err := jsonx.Validate(raw); err != nil {
		return err
	}
	if strict {
		var err error
		if raw, err = normalizeValue(raw); err != nil {
			return err
		}
	}
	value := reflect.New(field.Type().Elem())
	if decode(raw, value.Interface(), strict) != nil {
		return nil
	}
	if v, ok := value.Interface().(interface{ valid() bool }); !ok || v.valid() {
		field.Set(value)
	}
	return nil
}

// variant lee un enum etiquetado por fuera y devuelve su índice en names: "x" (o
// {"x":null}) en las variantes sin datos y {"x":…} en las que payload lee.
func (r *reader) variant(names []string, hasData func(int) bool, payload func(int) error) (int, error) {
	object := r.peek() == '{'
	var tag []byte
	var err error
	if object {
		r.pos++
		if !r.next('}') {
			return 0, protocol("falta la variante")
		}
		tag, err = r.key()
	} else {
		tag, err = r.text()
	}
	if err != nil {
		return 0, err
	}
	i := slices.IndexFunc(names, func(name string) bool { return name == string(tag) })
	switch {
	case i < 0:
		return 0, protocol("variante desconocida")
	case !hasData(i):
		if object && string(r.tokenAfterSpace()) != "null" {
			err = protocol("variante sin datos")
		}
	case !object:
		err = protocol("faltan datos de la variante")
	default:
		err = payload(i)
	}
	if err == nil && object && r.next('}') {
		err = protocol("más de una variante")
	}
	return i, err
}

func externalDecoder(t reflect.Type) decoder {
	names := make([]string, t.NumField())
	for i := range names {
		names[i] = wireName(t.Field(i))
	}
	unit := reflect.TypeFor[*struct{}]()
	hasData := func(i int) bool { return t.Field(i).Type != unit }
	return func(r *reader, v reflect.Value) error {
		i, err := r.variant(names, hasData, func(i int) error {
			field := v.Field(i)
			field.Set(reflect.New(field.Type().Elem()))
			return decoderOf(field.Type().Elem())(r, field.Elem())
		})
		if err == nil && !hasData(i) {
			v.Field(i).Set(reflect.ValueOf(unitVariant))
		}
		return err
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
