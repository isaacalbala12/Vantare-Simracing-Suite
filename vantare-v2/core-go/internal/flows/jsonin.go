package flows

import (
	"bytes"
	"encoding/json"
	"errors"
	"strconv"
	"unicode/utf8"
)

// ErrInvalidData es el io::ErrorKind::InvalidData de Rust: lo que llega o hay
// en disco no cumple el contrato.
var ErrInvalidData = errors.New("datos inválidos")

type invalidData string

func (e invalidData) Error() string        { return string(e) }
func (e invalidData) Is(target error) bool { return target == ErrInvalidData }

// parseJSON acepta lo que acepta serde_json::from_slice: un solo valor, UTF-8,
// con los números sin convertir.
func parseJSON(b []byte) (any, bool) {
	if !utf8.Valid(b) || !json.Valid(b) {
		return nil, false
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	var v any
	return v, d.Decode(&v) == nil
}

// arr devuelve v como lista de n elementos, o nil.
func arr(v any, n int) []any {
	if a, ok := v.([]any); ok && len(a) == n {
		return a
	}
	return nil
}

// u64 es as_u64: entero sin signo, sin decimales ni exponente.
func u64(v any) (uint64, bool) {
	n, ok := v.(json.Number)
	if !ok {
		return 0, false
	}
	u, err := strconv.ParseUint(string(n), 10, 64)
	return u, err == nil
}

// tagged lee arrays con un discriminante numérico. Un tag ilegible no tiene campos.
func tagged(v any) ([]any, uint64) {
	if a, ok := v.([]any); ok && len(a) > 0 {
		if tag, ok := u64(a[0]); ok {
			return a, tag
		}
	}
	return nil, 0
}

// reader acumula el primer fallo al leer los campos de un mensaje.
type reader struct{ bad bool }

func (r *reader) u64(v any) uint64 {
	n, ok := u64(v)
	r.bad = r.bad || !ok
	return n
}

func (r *reader) upTo(v any, max uint64) uint64 {
	n := r.u64(v)
	r.bad = r.bad || n > max
	return n
}

func (r *reader) bool(v any) bool {
	b, ok := v.(bool)
	r.bad = r.bad || !ok
	return b
}

func (r *reader) str(v any) string {
	s, ok := v.(string)
	r.bad = r.bad || !ok
	return s
}
