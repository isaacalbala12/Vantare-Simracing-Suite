package strict

import (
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
