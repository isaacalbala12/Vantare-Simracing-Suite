package module

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
)

// Call es la petición en curso; por ella se llega al anfitrión.
type Call struct {
	Host
	ID     uint32
	Method string
}

// Order lee los parámetros de una orden y devuelve lo que queda por hacer: quien
// tenga que mirar un permiso lo hace en medio.
type Order[S any] func(params json.RawMessage) (func(S, Call) (any, error), error)

// Orders es la tabla de órdenes de un módulo; S es lo que reciben.
type Orders[S any] map[string]Order[S]

// Checked son parámetros con más reglas que su forma. Check va al leerlos, antes
// de cualquier permiso, y su error cierra la sesión.
type Checked interface{ Check() error }

// On atiende una orden cuyos parámetros son P. Una petición mal formada no es un
// fallo de la orden: su error cierra la sesión.
func On[S, P any](run func(S, Call, *P) (any, error)) Order[S] {
	return func(params json.RawMessage) (func(S, Call) (any, error), error) {
		p := new(P)
		if err := Decode(params, p, "method"); err != nil {
			return nil, err
		}
		if checked, ok := any(p).(Checked); ok {
			if err := checked.Check(); err != nil {
				return nil, err
			}
		}
		return func(s S, c Call) (any, error) { return run(s, c, p) }, nil
	}
}

// Plain atiende una orden sin parámetros.
func Plain[S any](run func(S, Call) (any, error)) Order[S] {
	return On(func(s S, c Call, _ *struct{}) (any, error) { return run(s, c) })
}

// Methods son los nombres de la tabla, para [Module].
func (o Orders[S]) Methods() []string { return slices.Sorted(maps.Keys(o)) }

// Read lee una petición sin hacer nada todavía.
func (o Orders[S]) Read(method string, params json.RawMessage) (func(S, Call) (any, error), error) {
	order := o[method]
	if order == nil {
		return nil, fmt.Errorf("hub: unknown method %q", method)
	}
	return order(params)
}

// Request lee una petición y la atiende.
func (o Orders[S]) Request(s S, h Host, id uint32, method string, params json.RawMessage) (any, error) {
	run, err := o.Read(method, params)
	if err != nil {
		return nil, err
	}
	return run(s, Call{h, id, method})
}

// Value es la respuesta o el evento {"value":…}.
type Value[T any] struct {
	Value T `json:"value"`
}

// ValueOf envuelve v.
func ValueOf[T any](v T) Value[T] { return Value[T]{v} }

// Reply responde con {"value":…}, o con el fallo.
func Reply[T any](value T, err error) (any, error) {
	if err != nil {
		return nil, err
	}
	return ValueOf(value), nil
}

// Noted anota un fallo de err en la sección de Diagnóstico.
func Noted(section string, err error) error {
	var failure *Error
	if errors.As(err, &failure) {
		return failure.In(section)
	}
	return err
}
