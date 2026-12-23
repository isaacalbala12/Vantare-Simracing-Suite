package account

import (
	"fmt"
	"strings"
	"testing"

	"vantare/core/internal/services"
)

// Ningún tipo con secretos los enseña, se imprima como se imprima.
func TestSecretsCannotBePrinted(t *testing.T) {
	const secret = "s3cr3t0"
	s := session{Access: secret, Refresh: secret}
	g := grant{code: secret, verifier: secret, refresh: secret, device: secret}
	for _, value := range []any{
		s,
		document(savedSignedIn, s),
		attempt{manualURL: secret, state: secret, verifier: secret},
		g,
		Exchange{grant: g},
		Completion{session: s},
		login{client: services.Secret(secret), session: secret},
		Account{session: &s},
	} {
		for _, format := range []string{"%v", "%+v", "%#v", "%s", "%q", "%x", "%d"} {
			// Suelto, por puntero y dentro de otra estructura, como lo vería un registro.
			for _, printed := range []any{value, &value, []any{value}, struct{ Field any }{value}} {
				text := fmt.Sprintf(format, printed)
				if strings.Contains(text, secret) || strings.Contains(text, fmt.Sprintf("%x", secret)) || strings.Contains(text, "115 51 99") {
					t.Errorf("%T con %s: %s", value, format, text)
				}
			}
		}
	}
}
