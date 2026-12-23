// Package frenterust declara en un solo sitio lo que las fotos de Go enseñan
// distinto de las de Rust (revisión 7, #3049). Lo usan cmd/comparar y los
// golden del núcleo; fuera de las pruebas no lo importa nadie.
//
// Cada regla calcula el valor esperado a partir de la propia foto de Rust. Se
// comprueba en todas las fotos, cambie o no, y lo comprobado se sustituye por
// los bytes de Rust: el resto de la foto se sigue comparando byte a byte.
package frenterust

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"strings"
)

// Las grabaciones congeladas no traen mLapStartET (el capturador lo dejó a 0),
// así que la regla del cronómetro da siempre hueco.
var rules = []rule{
	{"lap_elapsed_s", "regla 3: el cronómetro es reloj − inicio de vuelta; sin inicio, hueco", lapElapsed},
}

type rule struct {
	field, why string
	// want es el valor JSON que Go debe enseñar en el coche i.
	want func(p *photo, i int) (any, error)
}

func lapElapsed(*photo, int) (any, error) { return "unavailable", nil }

// Field resume lo que ha cambiado de un campo.
type Field struct {
	Why     string
	Values  int     // valores distintos de Rust
	Photos  int     // fotos con alguno
	MaxJump float64 // mayor diferencia entre dos números
	Gaps    int     // de los distintos, los que pasan de número a hueco
}

// Summary acumula las fotos comprobadas. El valor cero sirve.
type Summary struct {
	Fields map[string]*Field
	Photos int // fotos con algún cambio
}

func (s *Summary) String() string {
	var out strings.Builder
	fmt.Fprintf(&out, "%d fotos con cambios declarados\n", s.Photos)
	for _, r := range rules {
		if f := s.Fields[r.field]; f != nil {
			fmt.Fprintf(&out, "  %s: %d valores en %d fotos, %d pasan a hueco, mayor salto %g (%s)\n",
				r.field, f.Values, f.Photos, f.Gaps, f.MaxJump, f.Why)
		}
	}
	return out.String()
}

type car struct {
	fields map[string]any
}

type photo struct {
	state map[string]any
	cars  []car
}

func decode(data []byte, v any) error {
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	return d.Decode(v)
}

func parsePhoto(data []byte) (*photo, error) {
	var root struct {
		State map[string]any `json:"state"`
	}
	if err := decode(data, &root); err != nil {
		return nil, err
	}
	p := &photo{state: root.State}
	list, _ := root.State["cars"].([]any)
	for _, c := range list {
		fields, ok := c.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("coche que no es un objeto")
		}
		p.cars = append(p.cars, car{fields})
	}
	return p, nil
}

// Check comprueba la foto de Go contra las reglas y la devuelve con los campos
// declarados como en la de Rust, para compararla byte a byte.
func (s *Summary) Check(rust, goLine []byte) ([]byte, error) {
	before, err := parsePhoto(rust)
	if err != nil {
		return nil, fmt.Errorf("foto de Rust: %w", err)
	}
	after, err := parsePhoto(goLine)
	if err != nil {
		return nil, fmt.Errorf("foto de Go: %w", err)
	}
	if len(before.cars) != len(after.cars) || len(before.cars) == 0 {
		return goLine, nil // nada declarado: que hable la comparación estricta
	}
	changed := map[string]bool{}
	replace := make([]map[string]bool, len(after.cars))
	for _, r := range rules {
		for i := range after.cars {
			want, err := r.want(before, i)
			if err != nil {
				return nil, fmt.Errorf("coche %d, %s: %w", i, r.field, err)
			}
			got := after.cars[i].fields[r.field]
			if !same(got, want) {
				return nil, fmt.Errorf("coche %d, %s: Go enseña %s y la regla da %s", i, r.field, text(got), text(want))
			}
			old := before.cars[i].fields[r.field]
			if same(old, got) {
				continue
			}
			if s.Fields == nil {
				s.Fields = map[string]*Field{}
			}
			f := s.Fields[r.field]
			if f == nil {
				f = &Field{Why: r.why}
				s.Fields[r.field] = f
			}
			f.Values++
			a, hadA := number(old)
			b, hadB := number(got)
			switch {
			case hadA && hadB:
				f.MaxJump = max(f.MaxJump, math.Abs(a-b))
			case hadA:
				f.Gaps++
			}
			if !changed[r.field] {
				f.Photos++
				changed[r.field] = true
			}
			if replace[i] == nil {
				replace[i] = map[string]bool{}
			}
			replace[i][r.field] = true
		}
	}
	if len(changed) == 0 {
		return goLine, nil
	}
	s.Photos++
	return restore(rust, goLine, replace)
}

// number es el número de una calidad JSON: {"estimated":3.5}.
func number(v any) (float64, bool) {
	q, ok := v.(map[string]any)
	if !ok || len(q) != 1 {
		return 0, false
	}
	for _, inner := range q {
		if n, ok := inner.(json.Number); ok {
			f, err := n.Float64()
			return f, err == nil
		}
	}
	return 0, false
}

func level(v any) string {
	if q, ok := v.(map[string]any); ok {
		for name := range q {
			return name
		}
	}
	return "unavailable"
}

func same(a, b any) bool {
	x, ok1 := number(a)
	y, ok2 := number(b)
	if ok1 && ok2 {
		return level(a) == level(b) && math.Abs(x-y) <= 1e-9
	}
	return text(a) == text(b)
}

func text(v any) string {
	out, _ := json.Marshal(v)
	return string(out)
}

// restore devuelve goLine con los campos de replace tomados de rust.
func restore(rust, goLine []byte, replace []map[string]bool) ([]byte, error) {
	var source struct {
		State struct {
			Cars []map[string]json.RawMessage `json:"cars"`
		} `json:"state"`
	}
	if err := json.Unmarshal(rust, &source); err != nil {
		return nil, err
	}
	return Edit(goLine, func(key string, value json.RawMessage) (json.RawMessage, error) {
		if key != "state" {
			return value, nil
		}
		return Edit(value, func(key string, value json.RawMessage) (json.RawMessage, error) {
			if key != "cars" {
				return value, nil
			}
			var cars []json.RawMessage
			if err := json.Unmarshal(value, &cars); err != nil {
				return nil, err
			}
			out := []byte{'['}
			for i := range cars {
				next, err := Edit(cars[i], func(key string, value json.RawMessage) (json.RawMessage, error) {
					if replace[i][key] {
						return source.State.Cars[i][key], nil
					}
					return value, nil
				})
				if err != nil {
					return nil, err
				}
				if i > 0 {
					out = append(out, ',')
				}
				out = append(out, next...)
			}
			return append(out, ']'), nil
		})
	})
}

// Edit reescribe un objeto JSON conservando el orden y los bytes de sus
// valores; change devuelve nil para quitar el campo.
func Edit(data []byte, change func(string, json.RawMessage) (json.RawMessage, error)) (json.RawMessage, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	if _, err := decoder.Token(); err != nil {
		return nil, err
	}
	out := []byte{'{'}
	for decoder.More() {
		token, err := decoder.Token()
		if err != nil {
			return nil, err
		}
		name, ok := token.(string)
		if !ok {
			return nil, fmt.Errorf("se esperaba un objeto")
		}
		var value json.RawMessage
		if err := decoder.Decode(&value); err != nil {
			return nil, err
		}
		if value, err = change(name, value); err != nil {
			return nil, err
		}
		if value == nil {
			continue
		}
		key, err := json.Marshal(name)
		if err != nil {
			return nil, err
		}
		if len(out) > 1 {
			out = append(out, ',')
		}
		out = append(append(append(out, key...), ':'), value...)
	}
	return append(out, '}'), nil
}
