package rights

import (
	"fmt"
	"io"
)

// Los tipos con secretos (nonce, credencial, contraseña, enlace de acceso) no
// se pueden imprimir: Format cubre todos los verbos de fmt.

func (Options) String() string   { return "Options([redacted])" }
func (Options) GoString() string { return "Options([redacted])" }
func (Options) Format(f fmt.State, _ rune) {
	_, _ = io.WriteString(f, "Options([redacted])")
}

func (*Host) String() string   { return "Host([redacted])" }
func (*Host) GoString() string { return "Host([redacted])" }
func (*Host) Format(f fmt.State, _ rune) {
	_, _ = io.WriteString(f, "Host([redacted])")
}

func (*Owner) String() string   { return "Owner([redacted])" }
func (*Owner) GoString() string { return "Owner([redacted])" }
func (*Owner) Format(f fmt.State, _ rune) {
	_, _ = io.WriteString(f, "Owner([redacted])")
}

func (binding) String() string   { return "binding([redacted])" }
func (binding) GoString() string { return "binding([redacted])" }
func (binding) Format(f fmt.State, _ rune) {
	_, _ = io.WriteString(f, "binding([redacted])")
}

func (Verified) String() string   { return "Verified([redacted])" }
func (Verified) GoString() string { return "Verified([redacted])" }
func (Verified) Format(f fmt.State, _ rune) {
	_, _ = io.WriteString(f, "Verified([redacted])")
}
