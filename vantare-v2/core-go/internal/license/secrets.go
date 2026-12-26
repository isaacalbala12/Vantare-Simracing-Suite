package license

import (
	"fmt"
	"io"
)

// Los tipos con secretos (nonce, credencial, contraseña, enlace de acceso) no
// se pueden imprimir: Format cubre todos los verbos de fmt.

func (ClaimsV1) String() string   { return "ClaimsV1([redacted])" }
func (ClaimsV1) GoString() string { return "ClaimsV1([redacted])" }
func (ClaimsV1) Format(f fmt.State, _ rune) {
	_, _ = io.WriteString(f, "ClaimsV1([redacted])")
}

func (CredentialV1) String() string   { return "CredentialV1([redacted])" }
func (CredentialV1) GoString() string { return "CredentialV1([redacted])" }
func (CredentialV1) Format(f fmt.State, _ rune) {
	_, _ = io.WriteString(f, "CredentialV1([redacted])")
}
