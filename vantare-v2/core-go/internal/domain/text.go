package domain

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
