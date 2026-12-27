package services_test

import (
	"fmt"
	"strings"
	"testing"

	"vantare/core/internal/services"
)

// Ningún tipo con secretos los enseña, se imprima como se imprima.
func TestSecretsCannotBePrinted(t *testing.T) {
	const secret = "s3cr3t0"
	token := services.Secret(secret)
	for _, value := range []any{
		token,
		services.Response{Body: []byte(`{"access_token":"` + secret + `"}`), ClientToken: &token},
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
