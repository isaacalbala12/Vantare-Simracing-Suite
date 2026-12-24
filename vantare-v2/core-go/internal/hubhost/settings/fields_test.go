package settings

import (
	"fmt"
	"strings"
	"testing"
)

func TestParseFieldsLimits(t *testing.T) {
	object := func(n int) string {
		var keys []string
		for i := range n {
			keys = append(keys, fmt.Sprintf(`"k%d":1`, i))
		}
		return "{" + strings.Join(keys, ",") + "}"
	}
	for _, ok := range []string{"{}", object(64), `{"` + strings.Repeat("k", 128) + `":1}`, ` {"a":1} `} {
		if _, err := ParseFields([]byte(ok)); err != nil {
			t.Error(ok, err)
		}
	}
	for _, bad := range []string{object(65), `{"` + strings.Repeat("k", 129) + `":1}`, `{"a":1,"a":2}`, `{}{}`, `{"a":1} x`, `{"a":1`, `[1]`, ``, "{\"a\":\"\xff\"}"} {
		if _, err := ParseFields([]byte(bad)); err == nil {
			t.Error("accepted", bad)
		}
	}
}

// Se mira la estructura, no el texto: un null con espacios no es una frecuencia y
// un identificador puede contener ":null".
func TestWidgetOverridesAreReadAsAStructure(t *testing.T) {
	for widgets, ok := range map[string]bool{
		`{"a":null}`: false, `{"a": null}`: false, `{"a":30}`: true, `{"a:null":30}`: true, `{":null":0}`: true,
	} {
		_, err := ParseDocument([]byte(`{"version":2,"instances":[],"performance":{"widgets":` + widgets + `}}`))
		if (err == nil) != ok {
			t.Error(widgets, err)
		}
	}
}
