// Package frenterust declara en un solo sitio lo que las fotos de Go enseñan
// distinto de las de Rust (revisión 7, #3049). Lo usan cmd/comparar y los
// golden del núcleo; fuera de las pruebas no lo importa nadie.
//
// Cada regla calcula el valor esperado a partir de la propia foto de Rust. Se
// comprueba en todas las fotos, cambie o no, y lo comprobado se sustituye por
// los bytes de Rust: el resto de la foto se sigue comparando byte a byte.
//
// Cambian además, sin que ninguna grabación congelada llegue a ejercitarlo (las
// cubren las pruebas de internal/core, internal/lmu y cmd/lmu-simulado, y la
// comparación sigue siendo estricta): combustible y energía por vuelta y vueltas
// que quedan (solo vueltas representativas; un ritmo nuevo entra a la cuarta
// vuelta seguida), consumo previsto (desde donde se mide, nunca en boxes), flags,
// id de sesión, stint, parrilla con una fila descartada, los delta óptimo, con el líder
// y de respaldo y, de la revisión 9, diferencias de clase en carrera por el paso
// de cada coche, tendencia desde un paso por meta visto, mejores S2 y S3 hechos de
// verdad y 0 s al agotarse el tiempo, y de la revisión 10: una diferencia de 0 s en un
// coche que no es el primero no es un dato (en carrera se pone la del paso de
// cada coche, en general y en clase) y una distancia que se pasa hasta un 1 % de
// la vuelta se coloca en su sitio. Casi todas dependen de fotos anteriores:
// no hay foto suelta de la que recalcularlas.
package frenterust

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
)

// Las grabaciones congeladas no traen mLapStartET (el capturador lo dejó a 0),
// así que la regla del cronómetro da siempre hueco.
var rules = []rule{
	{"lap_elapsed_s", "regla 3: el cronómetro es reloj − inicio de vuelta; sin inicio ni paso por meta visto, hueco", lapElapsed},
	{"relative_s", "regla 1: camino corto en la escala del jugador", relative},
	{"relative_laps", "regla 2: avance menos relativo, al más cercano; sin vuelta segura, hueco", relativeLaps},
}

type rule struct {
	field, why string
	// want es el valor JSON que Go debe enseñar en el coche i.
	want func(p *photo, i int) (any, error)
}

func lapElapsed(*photo, int) (any, error) { return "unavailable", nil }

// relative: en la foto de Rust, lap_elapsed_s es mTimeIntoLap. Una foto
// caducada por silencio se calculó en vivo y después se degradó entera.
func relative(p *photo, i int) (any, error) {
	player := p.player()
	pits := "reliable"
	if p.degraded() {
		pits = "stale"
	}
	if player < 0 || p.is(i, "in_pits", pits, true) {
		return "unavailable", nil
	}
	me, other := p.cars[player].fields, p.cars[i].fields
	mine, ok1 := p.value(me["lap_elapsed_s"])
	estimate, ok2 := p.positive(me["estimated_lap_s"])
	theirs, ok3 := p.value(other["lap_elapsed_s"])
	their, ok4 := p.positive(other["estimated_lap_s"])
	if ok1 && ok2 && ok3 && ok4 {
		d := float64(theirs*(estimate/their)) - mine
		return p.estimated(d - float64(math.Round(d/estimate)*estimate)), nil
	}
	session, _ := p.state["session"].(map[string]any)
	length, ok1 := p.positive(session["track_length_m"])
	from, ok2 := p.value(me["lap_distance_m"])
	to, ok3 := p.value(other["lap_distance_m"])
	var period float64
	for _, field := range []string{"estimated_lap_s", "best_lap_s", "last_lap_s"} {
		if period, ok4 = p.positive(me[field]); ok4 {
			break
		}
	}
	if !ok1 || !ok2 || !ok3 || !ok4 || from < 0 || from > length || to < 0 || to > length {
		return "unavailable", nil
	}
	d := to - from
	d -= float64(math.Round(d/length) * length)
	return p.estimated(float64(d / length * period)), nil
}

// relativeLaps: las vueltas enteras que separan la carrera del relativo en
// segundos: diferencia de avance − segundos/estimada.
func relativeLaps(p *photo, i int) (any, error) {
	player := p.player()
	session, _ := p.state["session"].(map[string]any)
	length, ok := p.positive(session["track_length_m"])
	if player < 0 || !ok {
		return "unavailable", nil
	}
	mine, ok1 := p.done(player, length)
	theirs, ok2 := p.done(i, length)
	if !ok1 || !ok2 {
		return "unavailable", nil
	}
	laps := theirs - mine
	seconds, err := relative(p, i)
	if err != nil {
		return nil, err
	}
	s, ok1 := number(seconds)
	estimate, ok2 := p.positive(p.cars[player].fields["estimated_lap_s"])
	if ok1 && ok2 {
		laps -= s / estimate
	}
	return p.estimated(math.Round(laps)), nil
}

// done es el avance de una foto suelta: contador y distancia. Junto a meta el
// contador solo vale con el coche parado, y en vuelta 0 solo pasada la salida.
func (p *photo) done(i int, length float64) (float64, bool) {
	fields := p.cars[i].fields
	distance, ok1 := p.value(fields["lap_distance_m"])
	laps, ok2 := p.value(fields["laps"])
	if !ok1 || !ok2 || distance < 0 || distance >= length {
		return 0, false
	}
	at := distance / length
	if at < 0.15 || at > 0.85 {
		velocity, ok := fields["velocity_mps"].(map[string]any)
		if !ok || laps == 0 && at >= 0.5 {
			return 0, false
		}
		for level, v := range velocity {
			xy, ok := v.([]any)
			if level != "reliable" && !(p.degraded() && level == "stale") || !ok || len(xy) != 2 {
				return 0, false
			}
			x, _ := xy[0].(json.Number).Float64()
			y, _ := xy[1].(json.Number).Float64()
			if math.Hypot(x, y) >= 1 {
				return 0, false
			}
		}
	}
	return laps + at, true
}

func (p *photo) player() int {
	player, _ := p.state["player"].(map[string]any)
	for i, c := range p.cars {
		if player != nil && c.fields["id"] == player["car"] {
			return i
		}
	}
	return -1
}

func (p *photo) degraded() bool { return p.state["source_state"] == "stale" }

// value es el número que el núcleo tenía al derivar.
func (p *photo) value(v any) (float64, bool) {
	if l := level(v); l != "reliable" && l != "estimated" && !(p.degraded() && l == "stale") {
		return 0, false
	}
	return number(v)
}

func (p *photo) positive(v any) (float64, bool) {
	f, ok := p.value(v)
	return f, ok && f > 0
}

func (p *photo) estimated(v float64) any {
	name := "estimated"
	if p.degraded() {
		name = "stale"
	}
	return map[string]any{name: json.Number(strconv.FormatFloat(v+0, 'g', -1, 64))}
}

func (p *photo) is(i int, field, name string, value any) bool {
	q, _ := p.cars[i].fields[field].(map[string]any)
	return q != nil && q[name] == value
}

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
