package account

import (
	"encoding/base64"
	"strings"
	"unicode"
)

func bounded(value string, limit int) string {
	n := 0
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || n == limit {
			return -1
		}
		n++
		return r
	}, value)
}

// Clean deja un texto del servicio sin controles, acotado y sin URL.
func Clean(value string) string {
	value = bounded(value, TextMax)
	if strings.Contains(value, "://") {
		return "No se pudo completar el acceso."
	}
	return value
}

// SafeName es el nombre que puede pintar la pantalla.
func SafeName(value string) string {
	return strings.ReplaceAll(bounded(value, NameMax), "://", " ")
}

// photo acepta solo base64 canónico y acotado de un JPEG.
func photo(value *string) *string {
	if value == nil {
		return nil
	}
	v := *value
	if v == "" || len(v) > PhotoBase64Max || len(v)%4 != 0 || strings.ContainsAny(v, "\r\n") {
		return nil
	}
	data, err := base64.StdEncoding.Strict().DecodeString(v)
	if err != nil || len(data) < 3 || data[0] != 0xff || data[1] != 0xd8 || data[2] != 0xff {
		return nil
	}
	out := "data:image/jpeg;base64," + v
	return &out
}
