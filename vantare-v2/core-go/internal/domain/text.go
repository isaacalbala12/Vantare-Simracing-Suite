package domain

import "strings"

// IsInvisible: marcas que ocupan sitio sin verse (bidireccionales, de anchura
// cero, BOM). Permiten que lo que se lee no sea lo que hay.
func IsInvisible(r rune) bool {
	switch {
	case r >= 0x202a && r <= 0x202e, r == 0x061c, r >= 0x200b && r <= 0x200f,
		r >= 0x2060 && r <= 0x2064, r >= 0x2066 && r <= 0x2069, r == 0xfeff:
		return true
	}
	return false
}

// SanitizeDisplay sanea el texto del simulador que acaba pintado: los controles
// pasan a espacio, las marcas invisibles se quitan y se recortan los extremos.
func SanitizeDisplay(value string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		switch {
		case r <= 0x1f, r >= 0x7f && r <= 0x9f, r == 0x2028, r == 0x2029:
			return ' '
		case IsInvisible(r):
			return -1
		}
		return r
	}, value))
}
