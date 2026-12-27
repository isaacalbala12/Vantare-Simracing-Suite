package ipc

import (
	"fmt"
	"strings"
	"testing"
)

func TestSecretsCannotBePrinted(t *testing.T) {
	const secret = "s3cr3t0"
	for _, value := range []any{
		CoreLink{Nonce: secret},
		Bootstrap{Nonce: secret},
		ControlCommand{Command: ControlCommandInstall, Credential: secret},
		ControlRequest{Nonce: secret, Command: ControlCommand{Credential: secret}},
		SupervisorHello{Nonce: secret},
		ServicesRequest{Nonce: secret},
		EmailAction{Email: secret, Password: secret, Code: secret},
		ServicesCommand{Action: EmailAction{Password: secret}},
		LoginLink(secret),
		AccountGeneration(secret),
		ServicesReply{AccountLinkURL: secret, URL: secret},
		ServicesResponse{Reply: ServicesReply{AccountLinkURL: secret}},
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
