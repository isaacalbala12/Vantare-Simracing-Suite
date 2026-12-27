package ipc

// Las formas de serde propias de ipc sobre la lectura de jsonx. Mandan las
// etiquetas checked y tolerant y las marcas de cada tipo.

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"

	"vantare/core/internal/jsonx"
)

// wire es la lectura del contrato. Se completa en init: sus lectores la usan.
var wire = &jsonx.Codec{}

func init() {
	wire.Shape, wire.Field = shapeOf, fieldOf
	// Las estructuras de ipc se leen por sus campos: su UnmarshalJSON es la
	// puerta para encoding/json y volvería aquí.
	wire.Inline = func(t reflect.Type) bool {
		_, custom := reflect.New(t).Interface().(customJSON)
		return !custom && t.PkgPath() == reflect.TypeFor[Message]().PkgPath()
	}
}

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

// decode lee JSON ya validado sobre cero; en error dst queda como estaba. Sin
// strict, en una foto, las listas vacías quedan en nil y sin reservar.
func decode(data []byte, dst any, strict bool) error {
	r := jsonx.NewReader(data)
	r.Strict, r.Sparse = strict, true
	return wire.Decode(r, dst)
}

// Marcas de las formas de serde que no se deducen del tipo de Go.
type externalEnum interface{ externalEnum() }
type tupleStruct interface{ tupleStruct() }
type stringEnum interface{ variants() []string }
type tagged interface{ variantFields() map[string][]string }
type customJSON interface{ customJSON() }
type fallbackEnum interface{ fallback() string }

func shapeOf(t reflect.Type) jsonx.Decoder {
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
		return func(r *jsonx.Reader, v reflect.Value) error {
			text, err := r.Text()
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
	}
	return nil
}

func fieldOf(field reflect.StructField) jsonx.Decoder {
	if tolerant := field.Tag.Get("tolerant"); tolerant != "" {
		return func(r *jsonx.Reader, v reflect.Value) error {
			return decodeTolerant(r.Token(), v, tolerant == "strict")
		}
	}
	checked := field.Tag.Get("checked")
	if checked == "" {
		return nil
	}
	return func(r *jsonx.Reader, v reflect.Value) error {
		if err := wire.Of(field.Type)(r, v); err != nil {
			return err
		}
		if !validLauncherField(checked, v.String()) {
			return protocol("campo inválido")
		}
		return nil
	}
}

// taggedDecoder lee un enum etiquetado por dentro: el primer campo de t es la
// etiqueta y fields dice qué campos tiene cada variante.
func taggedDecoder(t reflect.Type, fields map[string][]string) jsonx.Decoder {
	tagName := jsonx.Name(t.Field(0))
	return func(r *jsonx.Reader, v reflect.Value) error {
		members, err := objectMembers(r.Token())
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
			key := jsonx.Name(field)
			raw, ok := members[key]
			if !ok {
				if field.Tag.Get("required") == "true" {
					return fmt.Errorf("falta el campo %q", key)
				}
				continue
			}
			delete(members, key)
			if err := wire.FieldDecoder(field)(r.Sub(raw), v.FieldByIndex(field.Index)); err != nil {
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
// variant lee un enum etiquetado por fuera y devuelve su índice en names: "x" (o
// {"x":null}) en las variantes sin datos y {"x":…} en las que payload lee.
func variant(r *jsonx.Reader, names []string, hasData func(int) bool, payload func(int) error) (int, error) {
	object := r.Peek() == '{'
	var tag []byte
	var err error
	if object {
		if err := r.Open('{'); err != nil {
			return 0, err
		}
		if !r.Next('}') {
			return 0, protocol("falta la variante")
		}
		tag, err = r.Key()
	} else {
		tag, err = r.Text()
	}
	if err != nil {
		return 0, err
	}
	i := slices.IndexFunc(names, func(name string) bool { return name == string(tag) })
	switch {
	case i < 0:
		return 0, protocol("variante desconocida")
	case !hasData(i):
		if object && string(r.Token()) != "null" {
			err = protocol("variante sin datos")
		}
	case !object:
		err = protocol("faltan datos de la variante")
	default:
		err = payload(i)
	}
	if err == nil && object && r.Next('}') {
		err = protocol("más de una variante")
	}
	return i, err
}

func externalDecoder(t reflect.Type) jsonx.Decoder {
	names := make([]string, t.NumField())
	for i := range names {
		names[i] = jsonx.Name(t.Field(i))
	}
	unit := reflect.TypeFor[*struct{}]()
	hasData := func(i int) bool { return t.Field(i).Type != unit }
	return func(r *jsonx.Reader, v reflect.Value) error {
		i, err := variant(r, names, hasData, func(i int) error {
			field := v.Field(i)
			field.Set(reflect.New(field.Type().Elem()))
			return wire.Of(field.Type().Elem())(r, field.Elem())
		})
		if err == nil && !hasData(i) {
			v.Field(i).Set(reflect.ValueOf(unitVariant))
		}
		return err
	}
}

func tupleDecoder(r *jsonx.Reader, v reflect.Value) error {
	if err := r.Open('['); err != nil {
		return err
	}
	n := 0
	for ; r.Next(']'); n++ {
		if n == v.NumField() {
			return protocol("longitud de tupla inválida")
		}
		if err := wire.Of(v.Field(n).Type())(r, v.Field(n)); err != nil {
			return err
		}
	}
	if n != v.NumField() {
		return protocol("longitud de tupla inválida")
	}
	return nil
}
