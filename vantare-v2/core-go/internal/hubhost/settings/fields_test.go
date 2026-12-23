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
