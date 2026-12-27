package lmu

// Recorre un JSON ya comprobado (jsonx.Syntax) una sola vez, sin árboles
// intermedios: lo que no se pide se salta, con los mismos límites que
// serde_json (profundidad y números fuera de rango, también en lo ignorado).

import (
	"bytes"
	"encoding/json"
	"strconv"
)

// serde_json admite 127 arrays u objetos anidados.
const maxDepth = 127

type cursor struct {
	data  []byte
	i     int
	depth int
	bad   bool
}

// peek salta los espacios y dice cómo empieza lo siguiente.
func (c *cursor) peek() byte {
	for c.i < len(c.data) {
		switch c.data[c.i] {
		case ' ', '\t', '\r', '\n', ',', ':':
			c.i++
		default:
			return c.data[c.i]
		}
	}
	return 0
}

// value consume un valor y devuelve su texto.
func (c *cursor) value() []byte {
	first := c.peek()
	start := c.i
	switch first {
	case '{':
		c.object(func([]byte) { c.value() })
	case '[':
		c.array(func() { c.value() })
	case '"':
		for c.i++; c.data[c.i] != '"'; c.i++ {
			if c.data[c.i] == '\\' {
				c.i++
			}
		}
		c.i++
	default:
		exponent := false
		for ; c.i < len(c.data); c.i++ {
			b := c.data[c.i]
			if b == ',' || b == '}' || b == ']' || b == ' ' || b == '\t' || b == '\r' || b == '\n' {
				break
			}
			exponent = exponent || b == 'E' || b == 'e' && first != 't' && first != 'f'
		}
		// Sin exponente solo desborda un número de cientos de cifras.
		if exponent || c.i-start > 300 {
			if _, err := strconv.ParseFloat(string(c.data[start:c.i]), 64); err != nil {
				c.bad = true
			}
		}
	}
	return c.data[start:c.i]
}

// enter abre un contenedor; demasiado hondo, abandona el documento.
func (c *cursor) enter() bool {
	c.i++
	if c.depth++; c.depth > maxDepth {
		c.bad, c.i = true, len(c.data)
		return false
	}
	return true
}

func (c *cursor) leave() {
	c.i++
	c.depth--
}

// object llama a member con cada clave; member debe consumir su valor.
func (c *cursor) object(member func(key []byte)) {
	if !c.enter() {
		return
	}
	for c.peek() == '"' {
		raw := c.value()
		key := raw[1 : len(raw)-1]
		if bytes.IndexByte(key, '\\') >= 0 {
			text, _ := jsonString(raw)
			key = []byte(text)
		}
		member(key)
	}
	if c.i < len(c.data) {
		c.leave()
	}
}

func (c *cursor) array(element func()) {
	if !c.enter() {
		return
	}
	for next := c.peek(); next != ']' && next != 0; next = c.peek() {
		element()
	}
	if c.i < len(c.data) {
		c.leave()
	}
}

// jsonString es el texto de raw, si raw es una cadena.
func jsonString(raw []byte) (string, bool) {
	if len(raw) < 2 || raw[0] != '"' {
		return "", false
	}
	if bytes.IndexByte(raw, '\\') < 0 {
		return string(raw[1 : len(raw)-1]), true
	}
	var text string
	err := json.Unmarshal(raw, &text)
	return text, err == nil
}

func jsonNumber(raw []byte) (float64, bool) {
	if len(raw) == 0 || raw[0] != '-' && (raw[0] < '0' || raw[0] > '9') {
		return 0, false
	}
	n, err := strconv.ParseFloat(string(raw), 64)
	return n, err == nil
}
