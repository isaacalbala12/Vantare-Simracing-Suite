package domain

import (
	"reflect"
	"slices"
)

// Clone copia en profundidad: la copia se puede modificar sin tocar el original
// (equivale a State::clone de Rust).
func (s *State) Clone() State {
	out := *s
	out.Flags.Value = slices.Clone(s.Flags.Value)
	out.Cars = slices.Clone(s.Cars)
	for i := range out.Cars {
		c := &out.Cars[i]
		if c.Class != nil {
			class := *c.Class
			c.Class = &class
		}
		c.LastSectorsS = slices.Clone(c.LastSectorsS)
		c.BestSectorsS = slices.Clone(c.BestSectorsS)
		c.CurrentSectorsS = slices.Clone(c.CurrentSectorsS)
	}
	if s.Player != nil {
		player := *s.Player
		out.Player = &player
	}
	return out
}

func (s *Snapshot) Clone() Snapshot {
	out := *s
	out.State = s.State.Clone()
	return out
}

// deepCopy es el Clone de Rust para los ajustes: ni punteros ni listas
// compartidos con el original.
func deepCopy[T any](v T) T {
	out := v
	unshare(reflect.ValueOf(&out).Elem())
	return out
}

func unshare(v reflect.Value) {
	switch v.Kind() {
	case reflect.Pointer:
		if !v.IsNil() {
			p := reflect.New(v.Type().Elem())
			p.Elem().Set(v.Elem())
			v.Set(p)
			unshare(p.Elem())
		}
	case reflect.Slice:
		if !v.IsNil() {
			s := reflect.MakeSlice(v.Type(), v.Len(), v.Len())
			reflect.Copy(s, v)
			v.Set(s)
			for i := range s.Len() {
				unshare(s.Index(i))
			}
		}
	case reflect.Struct:
		for i := range v.NumField() {
			unshare(v.Field(i))
		}
	}
}
