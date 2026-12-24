package strict

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

type inner struct {
	N uint8 `json:"n"`
}

type outer struct {
	A    string   `json:"a"`
	O    *string  `json:"o"`
	R    *string  `json:"r" strict:"required"`
	D    bool     `json:"d" strict:"default"`
	List []inner  `json:"list"`
	Two  [2]*bool `json:"two"`
}

func TestUnmarshalAsSerde(t *testing.T) {
	const base = `{"a":"x","r":null,"list":[{"n":1}],"two":[true,null]}`
	var v outer
	if err := Unmarshal([]byte(base), &v); err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{
		"desconocido":  `{"a":"x","r":null,"list":[],"two":[true,true],"z":1}`,
		"mayúsculas":   `{"A":"x","r":null,"list":[],"two":[true,true]}`,
		"repetido":     `{"a":"x","a":"y","r":null,"list":[],"two":[true,true]}`,
		"falta":        `{"r":null,"list":[],"two":[true,true]}`,
		"falta r":      `{"a":"x","list":[],"two":[true,true]}`,
		"null":         `{"a":null,"r":null,"list":[],"two":[true,true]}`,
		"lista null":   `{"a":"x","r":null,"list":null,"two":[true,true]}`,
		"desborda":     `{"a":"x","r":null,"list":[{"n":256}],"two":[true,true]}`,
		"decimal":      `{"a":"x","r":null,"list":[{"n":1.0}],"two":[true,true]}`,
		"longitud":     `{"a":"x","r":null,"list":[],"two":[true]}`,
		"cola":         base + `{}`,
		"media pareja": `{"a":"\ud83c","r":null,"list":[],"two":[true,true]}`,
		"utf-8 roto":   "{\"a\":\"\xff\",\"r\":null,\"list\":[],\"two\":[true,true]}",
	} {
		var v outer
		if err := Unmarshal([]byte(text), &v); err == nil {
			t.Errorf("%s: aceptado", name)
		}
	}
}

// serde_json admite 127 arrays u objetos anidados; el siguiente es un error.
func TestNestingAsSerde(t *testing.T) {
	for depth, ok := range map[int]bool{127: true, 128: false} {
		var v any
		text := strings.Repeat("[", depth) + strings.Repeat("]", depth)
		if err := Unmarshal([]byte(text), &v); (err == nil) != ok {
			t.Error(depth, err)
		}
	}
}

type embedded struct {
	Base string `json:"base"`
}

type loose struct {
	embedded
	Any    any         `json:"any" strict:"default"`
	Number json.Number `json:"number" strict:"default"`
	Kept   int         `json:"kept" strict:"default"`
}

// Lo que no viene conserva el valor de antes, y un documento rechazado no deja
// nada a medias.
func TestUnmarshalOverWhatWasThere(t *testing.T) {
	v := loose{Kept: 5, Number: "1"}
	if err := Unmarshal([]byte(`{"base":"x","any":{"a":[1,null]},"number":1.50}`), &v); err != nil {
		t.Fatal(err)
	}
	want := loose{embedded{"x"}, map[string]any{"a": []any{1.0, nil}}, "1.50", 5}
	if !reflect.DeepEqual(v, want) {
		t.Fatalf("%+v", v)
	}
	for _, bad := range []string{`{"base":"y","kept":7,"z":1}`, `{"base":"y","number":null}`, `{"kept":7}`,
		`{"base":"y","kept":7,"kept":8}`, `{"base":"y","number":{}}`} {
		if err := Unmarshal([]byte(bad), &v); err == nil || !reflect.DeepEqual(v, want) {
			t.Errorf("%s: %v %+v", bad, err, v)
		}
	}
	if err := Unmarshal([]byte(`{}`), loose{}); err == nil {
		t.Error("destino sin puntero")
	}
}

func BenchmarkUnmarshal(b *testing.B) {
	data := []byte(`{"a":"x","r":null,"list":[` + strings.TrimSuffix(strings.Repeat(`{"n":7},`, 200), ",") + `],"two":[true,null]}`)
	b.SetBytes(int64(len(data)))
	b.ReportAllocs()
	for b.Loop() {
		var v outer
		if err := Unmarshal(data, &v); err != nil {
			b.Fatal(err)
		}
	}
}
