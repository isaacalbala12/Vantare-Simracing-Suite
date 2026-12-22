package jsonx

import (
	"math"
	"testing"
)

// Valores tomados de las pruebas de zmij 1.0.23, el formateador de serde_json.
func TestFloatFormat(t *testing.T) {
	for _, c := range []struct {
		f    float64
		want string
	}{
		{0, "0.0"}, {math.Copysign(0, -1), "-0.0"}, {1, "1.0"}, {1.5, "1.5"},
		{6.62607015e-34, "6.62607015e-34"}, {5.444310685350916e+14, "544431068535091.6"},
		{5e-324, "5e-324"}, {3.439070283483335e+35, "3.439070283483335e+35"},
		{2.9802322387695312e-08, "2.9802322387695312e-8"}, {1e15, "1000000000000000.0"},
		{1e16, "1e+16"}, {1e-5, "0.00001"}, {1e-6, "1e-6"}, {math.NaN(), "null"},
	} {
		if got := string(AppendFloat(nil, c.f, 64)); got != c.want {
			t.Errorf("%g: %s, se esperaba %s", c.f, got, c.want)
		}
	}
	b, err := Marshal(struct {
		A F64    `json:"a"`
		B string `json:"b"`
	}{2, "<&>"})
	if err != nil || string(b) != `{"a":2.0,"b":"<&>"}` {
		t.Fatalf("%s %v", b, err)
	}
}

func TestLineSeparatorsStayRaw(t *testing.T) {
	in := "a\u2028b\u2029c\\u2028\\\u2028"
	b, err := Marshal(in)
	if want := "\"a\u2028b\u2029c\\\\u2028\\\\\u2028\""; err != nil || string(b) != want {
		t.Fatalf("%q, se esperaba %q (%v)", b, want, err)
	}
}
