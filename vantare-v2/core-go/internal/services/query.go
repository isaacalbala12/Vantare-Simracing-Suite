package services

import (
	"net/url"
	"strings"
)

// Pair es un par de consulta o de formulario, en orden.
type Pair = [2]string

// AppendQuery añade pares como query_pairs_mut.
func AppendQuery(u *url.URL, pairs ...Pair) {
	encoded := string(form(pairs))
	if u.RawQuery != "" {
		encoded = u.RawQuery + "&" + encoded
	}
	u.RawQuery = encoded
}

// QueryPairs lee la consulta como form_urlencoded: conserva orden y repetidos y
// deja tal cual un %xx inválido.
func QueryPairs(raw string) []Pair {
	var out []Pair
	for part := range strings.SplitSeq(raw, "&") {
		if part == "" {
			continue
		}
		key, value, _ := strings.Cut(part, "=")
		out = append(out, Pair{unescape(key), unescape(value)})
	}
	return out
}

func unescape(s string) string {
	s = strings.ReplaceAll(s, "+", " ")
	out := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '%' && i+2 < len(s) {
			if high, low := hexValue(s[i+1]), hexValue(s[i+2]); high >= 0 && low >= 0 {
				out = append(out, byte(high<<4|low))
				i += 2
				continue
			}
		}
		out = append(out, s[i])
	}
	return strings.ToValidUTF8(string(out), "\uFFFD")
}

func hexValue(c byte) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c >= 'a' && c <= 'f':
		return int(c-'a') + 10
	case c >= 'A' && c <= 'F':
		return int(c-'A') + 10
	}
	return -1
}
