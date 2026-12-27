package analysis

import "vantare/core/internal/hubhost/module"

// Puertas para las pruebas de fuera del paquete (relay_windows_test.go): el
// núcleo de la grabación importa este paquete desde sus pruebas.

func AllowedStatus() module.CoreStatus {
	status := allowedHost().status
	status.Person = "ana"
	return status
}

// ForTests apunta el ayudante y da por vivo al núcleo, que aquí no se llama
// vantare-core.exe.
func ForTests(m *Module, helper string) {
	m.helper, m.alive = helper, func(string) bool { return true }
}

func Rows(payload any) []Row { return payload.(catalogReply).Recordings }
