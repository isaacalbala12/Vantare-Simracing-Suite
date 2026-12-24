package strict

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// Una estructura con más de 64 campos también exige todos y rechaza repetidos.
func TestManyFields(t *testing.T) {
	object := func(n int) (any, []string) {
		fields, members := make([]reflect.StructField, n), make([]string, n)
		for i := range n {
			fields[i] = reflect.StructField{Name: fmt.Sprintf("F%d", i), Type: reflect.TypeFor[int](),
				Tag: reflect.StructTag(fmt.Sprintf(`json:"f%d"`, i))}
			members[i] = fmt.Sprintf(`"f%d":1`, i)
		}
		return reflect.New(reflect.StructOf(fields)).Interface(), members
	}
	read := func(v any, members []string) error {
		return Unmarshal([]byte("{"+strings.Join(members, ",")+"}"), v)
	}
	v, members := object(70)
	if err := read(v, members); err != nil {
		t.Fatal(err)
	}
	for name, bad := range map[string][]string{
		"falta el último": members[:69], "falta el 65": append(append([]string{}, members[:64]...), members[65:]...),
		"repetido": append(append([]string{}, members...), members[66]),
	} {
		if read(v, bad) == nil {
			t.Errorf("%s: admitido", name)
		}
	}
	if v, members := object(257); read(v, members) == nil {
		t.Error("257 campos: admitidos")
	}
}
