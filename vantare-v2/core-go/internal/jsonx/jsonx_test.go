package jsonx

import (
	"encoding/json"
	"math"
	"strings"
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

// zmij 1.0.23: f32 en decimal para exponentes de -6 a 12.
func TestF32Format(t *testing.T) {
	for _, c := range []struct {
		f    float32
		want string
	}{
		{1e-6, "0.000001"}, {1e-7, "1e-7"}, {1e12, "1000000000000.0"}, {1e13, "1e+13"},
		{-1e-7, "-1e-7"}, {0.1, "0.1"},
	} {
		if got, _ := F32(c.f).MarshalJSON(); string(got) != c.want {
			t.Errorf("%g: %s, se esperaba %s", c.f, got, c.want)
		}
	}
}

func TestF32OverflowIsInfinite(t *testing.T) {
	var f F32
	if err := json.Unmarshal([]byte("1e39"), &f); err != nil || !math.IsInf(float64(f), 1) {
		t.Fatal(f, err)
	}
	if json.Unmarshal([]byte("1e400"), &f) == nil || json.Unmarshal([]byte(`"1"`), &f) == nil {
		t.Fatal("aceptado")
	}
}

func TestValidate(t *testing.T) {
	deep := func(n int) string { return strings.Repeat("[", n) + strings.Repeat("]", n) }
	for _, in := range []string{
		`{"a":"\ud83d\ude00 \\ud800 ñ"}`, `[1e-400,"\u0041"]`, deep(127),
	} {
		if err := Validate([]byte(in)); err != nil {
			t.Errorf("rechazado %.40s: %v", in, err)
		}
	}
	for _, in := range []string{
		"\"a\xff\"", `"\ud800"`, `"\udc00"`, `"\ud800x"`, `"\ud800\n"`, `"\ud800\u0041"`,
		`"\ud800\ud800\udc00"`, `{"\ud800":1}`, `1e400`, `{} {}`, `{`, deep(128),
	} {
		if Validate([]byte(in)) == nil {
			t.Errorf("aceptado %.40q", in)
		}
	}
}
