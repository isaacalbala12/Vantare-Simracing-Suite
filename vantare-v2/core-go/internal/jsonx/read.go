package jsonx

// Lectura única por reflexión, de una sola pasada, con las reglas de serde:
// obligatorios, ninguno conocido repetido y null solo en opcionales. Mandan la
// etiqueta required y los métodos SetDefaults y DenyUnknown.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math/bits"
	"reflect"
	"strconv"
	"strings"
	"sync"
)

// Defaulted pone los valores de los campos ausentes, como serde(default).
type Defaulted interface{ SetDefaults() }

// Strict es el deny_unknown_fields de Rust. Es del tipo, no de quien lo
// contiene: se aplica igual dentro de un documento que ignora lo desconocido.
type Strict interface{ DenyUnknown() }

// Decoder lee el valor siguiente en v.
type Decoder func(*Reader, reflect.Value) error

// Codec añade formas propias a la lectura. Sus funciones pueden faltar.
type Codec struct {
	// Shape es el lector de un tipo, o nil.
	Shape func(reflect.Type) Decoder
	// Field es el lector de un campo según sus etiquetas, o nil.
	Field func(reflect.StructField) Decoder
	// Inline dice qué estructuras con UnmarshalJSON se leen por sus campos.
	Inline func(reflect.Type) bool
	// Required dice si un campo tiene que venir; nil es la etiqueta required.
	Required func(reflect.StructField) bool

	decoders, roots sync.Map // reflect.Type -> Decoder
}

var plain Codec

var errLength = errors.New("json: longitud de lista inválida")

// Unmarshal valida data y lo lee en dst, ignorando lo desconocido salvo en los
// tipos Strict. En error dst queda como estaba. El UnmarshalJSON del propio dst
// no se llama: puede delegar aquí.
func Unmarshal(data []byte, dst any) error {
	if err := Validate(data); err != nil {
		return err
	}
	return plain.Decode(&Reader{data: data}, dst)
}

// Decode lee sobre cero en dst, un puntero, lo que queda en r.
func (c *Codec) Decode(r *Reader, dst any) error {
	target := reflect.ValueOf(dst).Elem()
	fresh := reflect.New(target.Type()).Elem()
	r.codec = c
	read, ok := c.roots.Load(fresh.Type())
	if !ok {
		t := fresh.Type()
		if t.Kind() == reflect.Struct && (c.Shape == nil || c.Shape(t) == nil) {
			read, _ = c.roots.LoadOrStore(t, wrap(t, c.Object(t)))
		} else {
			read, _ = c.roots.LoadOrStore(t, c.Of(t))
		}
	}
	if err := read.(Decoder)(r, fresh); err != nil {
		return err
	}
	target.Set(fresh)
	return nil
}

// Merge lee lo que queda en r sobre lo que dst, un puntero, ya tenga.
func (c *Codec) Merge(r *Reader, dst reflect.Value) error {
	r.codec = c
	return c.Of(dst.Type())(r, dst)
}

// Of es el lector de t dentro de otro valor.
func (c *Codec) Of(t reflect.Type) Decoder {
	if d, ok := c.decoders.Load(t); ok {
		return d.(Decoder)
	}
	d, _ := c.decoders.LoadOrStore(t, wrap(t, c.newDecoder(t)))
	return d.(Decoder)
}

func wrap(t reflect.Type, read Decoder) Decoder {
	if _, ok := reflect.New(t).Interface().(Strict); !ok {
		return read
	}
	return func(r *Reader, v reflect.Value) error {
		outer := r.Strict
		r.Strict = true
		defer func() { r.Strict = outer }()
		return read(r, v)
	}
}

// Reader recorre JSON ya validado.
type Reader struct {
	data  []byte
	pos   int
	codec *Codec
	// Strict hace que lo desconocido sea un error. Sparse deja en nil, sin
	// reservar, las listas vacías fuera de un tipo estricto.
	Strict, Sparse bool
}

// NewReader lee data, que ya está validado.
func NewReader(data []byte) *Reader { return &Reader{data: data} }

// Sub es un lector de una parte con las mismas reglas.
func (r *Reader) Sub(data []byte) *Reader {
	sub := *r
	sub.data, sub.pos = data, 0
	return &sub
}

// Read lee el valor siguiente en dst, un puntero, con el lector de su tipo.
func (r *Reader) Read(dst any) error {
	v := reflect.ValueOf(dst).Elem()
	return r.codec.Of(v.Type())(r, v)
}

// Peek salta los blancos y devuelve el siguiente carácter.
func (r *Reader) Peek() byte {
	for ; r.pos < len(r.data); r.pos++ {
		switch c := r.data[r.pos]; c {
		case ' ', '\t', '\n', '\r':
		default:
			return c
		}
	}
	return 0
}

// Next consume la coma entre elementos; false, y lo consume, al llegar a close.
func (r *Reader) Next(close byte) bool {
	c := r.Peek()
	if c == ',' {
		r.pos++
		c = r.Peek()
	}
	if c == close {
		r.pos++
		return false
	}
	return true
}

// Open consume c, que tiene que ser lo siguiente.
func (r *Reader) Open(c byte) error {
	if r.Peek() != c {
		return errors.New("json: tipo inesperado")
	}
	r.pos++
	return nil
}

// Token devuelve el texto del valor siguiente y lo consume.
func (r *Reader) Token() []byte {
	r.Peek()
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

// Text lee una cadena; sin escapes no hace falta interpretarla.
func (r *Reader) Text() ([]byte, error) {
	if r.Peek() != '"' {
		return nil, errors.New("json: se esperaba una cadena")
	}
	token := r.Token()
	if bytes.IndexByte(token, '\\') < 0 {
		return token[1 : len(token)-1], nil
	}
	var s string
	err := json.Unmarshal(token, &s)
	return []byte(s), err
}

// Key lee el nombre de un miembro y sus dos puntos.
func (r *Reader) Key() ([]byte, error) {
	key, err := r.Text()
	if err != nil {
		return nil, err
	}
	return key, r.Open(':')
}

// Member es un campo tal como va en el cable.
type Member struct {
	Name  string
	Index []int
	Field reflect.StructField
}

// Name es el nombre de cable de un campo: su etiqueta wire o json.
func Name(field reflect.StructField) string {
	if name := field.Tag.Get("wire"); name != "" {
		return name
	}
	name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
	return name
}

var members sync.Map // reflect.Type -> []Member

// Members son los miembros de t; los de un campo flat:"true" van en el mismo
// objeto. Sin nombre de cable o sin exportar, un campo no se lee.
func Members(t reflect.Type) []Member {
	if m, ok := members.Load(t); ok {
		return m.([]Member)
	}
	var list []Member
	for i := range t.NumField() {
		field := t.Field(i)
		switch name := Name(field); {
		case field.Tag.Get("flat") == "true", field.Anonymous && name == "" && field.Type.Kind() == reflect.Struct:
			for _, m := range Members(field.Type) {
				m.Index = append([]int{i}, m.Index...)
				list = append(list, m)
			}
		case name != "" && name != "-" && field.IsExported():
			list = append(list, Member{name, field.Index, field})
		}
	}
	m, _ := members.LoadOrStore(t, list)
	return m.([]Member)
}

// FieldDecoder es el lector de un campo de una estructura.
func (c *Codec) FieldDecoder(field reflect.StructField) Decoder {
	if c.Field != nil {
		if d := c.Field(field); d != nil {
			return d
		}
	}
	// Al usarlo y no ahora: un tipo puede contenerse.
	return func(r *Reader, v reflect.Value) error { return c.Of(field.Type)(r, v) }
}

// fieldSet marca campos de una estructura: hasta 256.
type fieldSet [4]uint64

// Object lee un objeto en los campos de t.
func (c *Codec) Object(t reflect.Type) Decoder {
	list := Members(t)
	byName := make(map[string]int, len(list))
	read := make([]Decoder, len(list))
	var required fieldSet
	if len(list) > len(required)*64 {
		return func(*Reader, reflect.Value) error { return fmt.Errorf("%s: demasiados campos", t) }
	}
	for i, m := range list {
		byName[m.Name], read[i] = i, c.FieldDecoder(m.Field)
		if c.Required != nil && c.Required(m.Field) || c.Required == nil && m.Field.Tag.Get("required") == "true" {
			required[i/64] |= 1 << (i % 64)
		}
	}
	return func(r *Reader, v reflect.Value) error {
		if err := r.Open('{'); err != nil {
			return err
		}
		if d, ok := v.Addr().Interface().(Defaulted); ok {
			d.SetDefaults()
		}
		var seen fieldSet
		for r.Next('}') {
			key, err := r.Key()
			if err != nil {
				return err
			}
			i, ok := byName[string(key)]
			if !ok {
				if r.Strict {
					return fmt.Errorf("campo desconocido %q", key)
				}
				r.Token()
				continue
			}
			if seen[i/64]&(1<<(i%64)) != 0 {
				return fmt.Errorf("campo repetido %q", key)
			}
			seen[i/64] |= 1 << (i % 64)
			if err := read[i](r, v.FieldByIndex(list[i].Index)); err != nil {
				return fmt.Errorf("%s: %w", key, err)
			}
		}
		for n := range required {
			if missing := required[n] &^ seen[n]; missing != 0 {
				return fmt.Errorf("falta el campo %q", list[n*64+bits.TrailingZeros64(missing)].Name)
			}
		}
		return nil
	}
}

func (c *Codec) newDecoder(t reflect.Type) Decoder {
	if t == reflect.TypeFor[json.RawMessage]() {
		return func(r *Reader, v reflect.Value) error {
			v.SetBytes(bytes.Clone(r.Token()))
			return nil
		}
	}
	if c.Shape != nil {
		if d := c.Shape(t); d != nil {
			return d
		}
	}
	if _, ok := reflect.New(t).Interface().(json.Unmarshaler); ok &&
		(t.Kind() != reflect.Struct || c.Inline == nil || !c.Inline(t)) {
		return func(r *Reader, v reflect.Value) error {
			if r.Peek() == 'n' {
				return errors.New("json: valor nulo")
			}
			return v.Addr().Interface().(json.Unmarshaler).UnmarshalJSON(r.Token())
		}
	}
	switch t.Kind() {
	case reflect.Pointer:
		elem := t.Elem()
		return func(r *Reader, v reflect.Value) error {
			if r.Peek() == 'n' {
				r.Token()
				v.SetZero()
				return nil
			}
			v.Set(reflect.New(elem))
			return c.Of(elem)(r, v.Elem())
		}
	case reflect.Struct:
		return c.Object(t)
	case reflect.Slice:
		return func(r *Reader, v reflect.Value) error {
			if err := r.Open('['); err != nil {
				return err
			}
			if r.Strict || !r.Sparse {
				v.Set(reflect.MakeSlice(t, 0, 0))
			}
			read := c.Of(t.Elem())
			for n := 0; r.Next(']'); n++ {
				v.Grow(1)
				v.SetLen(n + 1)
				if err := read(r, v.Index(n)); err != nil {
					return err
				}
			}
			return nil
		}
	case reflect.Map:
		return func(r *Reader, v reflect.Value) error {
			if err := r.Open('{'); err != nil {
				return err
			}
			// En un mapa de serde gana la última copia.
			v.Set(reflect.MakeMap(t))
			for r.Next('}') {
				key, err := r.Key()
				if err != nil {
					return err
				}
				value := reflect.New(t.Elem()).Elem()
				if err := c.Of(t.Elem())(r, value); err != nil {
					return err
				}
				v.SetMapIndex(reflect.ValueOf(string(key)).Convert(t.Key()), value)
			}
			return nil
		}
	case reflect.Array:
		return func(r *Reader, v reflect.Value) error {
			if err := r.Open('['); err != nil {
				return err
			}
			n := 0
			for ; r.Next(']'); n++ {
				if n == v.Len() {
					return errLength
				}
				if err := c.Of(t.Elem())(r, v.Index(n)); err != nil {
					return err
				}
			}
			if n != v.Len() {
				return errLength
			}
			return nil
		}
	case reflect.String:
		return func(r *Reader, v reflect.Value) error {
			text, err := r.Text()
			if err == nil {
				v.SetString(string(text))
			}
			return err
		}
	case reflect.Bool:
		return func(r *Reader, v reflect.Value) error {
			switch string(r.Token()) {
			case "true":
				v.SetBool(true)
			case "false":
				v.SetBool(false)
			default:
				return errors.New("json: se esperaba un booleano")
			}
			return nil
		}
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return func(r *Reader, v reflect.Value) error {
			n, err := strconv.ParseUint(string(r.Token()), 10, t.Bits())
			v.SetUint(n)
			return err
		}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return func(r *Reader, v reflect.Value) error {
			n, err := strconv.ParseInt(string(r.Token()), 10, t.Bits())
			v.SetInt(n)
			return err
		}
	case reflect.Float64, reflect.Float32:
		return func(r *Reader, v reflect.Value) error {
			n, err := strconv.ParseFloat(string(r.Token()), t.Bits())
			v.SetFloat(n)
			return err
		}
	}
	return func(*Reader, reflect.Value) error { return fmt.Errorf("json: tipo sin lector %v", t) }
}
