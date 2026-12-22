// Package jsonx escribe JSON con las mismas reglas que serde_json, la
// referencia de Rust: sin escapar HTML, sin salto final y con los números
// decimales en su formato.
package jsonx

import (
	"bytes"
	"encoding/json"
	"math"
	"strconv"
)

// Marshal equivale a serde_json::to_vec. Los campos f64 y f32 deben ser F64 y F32.
func Marshal(v any) ([]byte, error) {
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	if err := e.Encode(v); err != nil {
		return nil, err
	}
	return rawSeparators(bytes.TrimSuffix(b.Bytes(), []byte("\n"))), nil
}

// rawSeparators deshace el escape de U+2028 y U+2029, que serde_json no hace.
func rawSeparators(b []byte) []byte {
	if !bytes.Contains(b, []byte(`\u202`)) {
		return b
	}
	out := b[:0]
	for i := 0; i < len(b); i++ {
		if b[i] != '\\' {
			out = append(out, b[i])
			continue
		}
		if i+6 <= len(b) && (string(b[i:i+6]) == `\u2028` || string(b[i:i+6]) == `\u2029`) {
			out = append(out, 0xE2, 0x80, 0xA8+b[i+5]-'8')
			i += 5
			continue
		}
		out = append(out, b[i], b[i+1])
		i++
	}
	return out
}

// F64 es un f64 de Rust: 1 se escribe 1.0 y NaN o infinito, null.
type F64 float64

// F32 es un f32 de Rust, con los dígitos más cortos de 32 bits.
type F32 float32

func (f F64) MarshalJSON() ([]byte, error) { return AppendFloat(nil, float64(f), 64), nil }
func (f F32) MarshalJSON() ([]byte, error) { return AppendFloat(nil, float64(f), 32), nil }

// UnmarshalJSON lee como f32 de serde: lo que no cabe es infinito, no un error.
func (f *F32) UnmarshalJSON(data []byte) error {
	if string(data) == "null" {
		return nil
	}
	var v float64
	err := json.Unmarshal(data, &v)
	if err == nil {
		*f = F32(v)
	}
	return err
}

// AppendFloat añade f como lo escribe serde_json.
func AppendFloat(dst []byte, f float64, bits int) []byte {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return append(dst, "null"...)
	}
	var buf [32]byte
	s := strconv.AppendFloat(buf[:0], f, 'e', -1, bits)
	i := bytes.IndexByte(s, 'e')
	exp, _ := strconv.Atoi(string(s[i+1:]))
	low, high := -5, 16
	if bits == 32 {
		low, high = -6, 13
	}
	if f == 0 || (exp >= low && exp < high) {
		start := len(dst)
		dst = strconv.AppendFloat(dst, f, 'f', -1, bits)
		if bytes.IndexByte(dst[start:], '.') < 0 {
			dst = append(dst, ".0"...)
		}
		return dst
	}
	dst = append(dst, s[:i]...)
	dst = append(dst, 'e')
	if exp >= 0 {
		dst = append(dst, '+')
	}
	return strconv.AppendInt(dst, int64(exp), 10)
}
