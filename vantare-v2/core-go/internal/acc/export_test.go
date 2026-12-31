package acc

import "testing"

// AsRust deja el lector como el de Rust mientras dure la prueba.
func AsRust(t testing.TB) {
	advanceRivals = false
	t.Cleanup(func() { advanceRivals = true })
}
