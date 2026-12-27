package rights

import (
	"fmt"
	"strings"
	"testing"
)

func TestSecretsCannotBePrinted(t *testing.T) {
	const secret = "s3cr3t0"
	for _, value := range []any{
		Options{Nonce: secret},
		&Host{nonce: []byte(secret)},
		&Owner{boundSubject: secret},
		binding{Credential: secret, Subject: secret, Device: secret},
		Verified{subject: secret, device: secret},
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
