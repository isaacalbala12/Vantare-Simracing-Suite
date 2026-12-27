package calendar

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
)

var errShape = errors.New("calendar: documento con forma inválida")

// shape comprueba lo que serde exige y encoding/json no: las claves marcadas
// req:"" presentes y ningún null fuera de un puntero. Ignora campos ajenos.
func shape(data []byte, v any) error {
	var tree any
	if err := json.Unmarshal(data, &tree); err != nil {
		return err
	}
	if !matches(tree, reflect.TypeOf(v).Elem()) {
		return errShape
	}
	return json.Unmarshal(data, v)
}

func matches(tree any, t reflect.Type) bool {
	if t.Kind() == reflect.Pointer {
		return tree == nil || matches(tree, t.Elem())
	}
	if tree == nil {
		return false
	}
	switch t.Kind() {
	case reflect.Struct:
		object, ok := tree.(map[string]any)
		if !ok {
			return false
		}
		for i := range t.NumField() {
			f := t.Field(i)
			name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
			value, present := object[name]
			if _, required := f.Tag.Lookup("req"); !present && required || present && !matches(value, f.Type) {
				return false
			}
		}
	case reflect.Slice:
		list, ok := tree.([]any)
		if !ok {
			return false
		}
		for _, e := range list {
			if !matches(e, t.Elem()) {
				return false
			}
		}
	}
	return true
}
