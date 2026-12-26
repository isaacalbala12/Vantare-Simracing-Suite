package hubhost

import (
	"testing"

	"vantare/core/internal/hubhost/module"
)

// El Calendario pregunta por el saludo con una interfaz opcional: si la sesión
// dejara de cumplirla, sondearía y avisaría antes de que haya interfaz.
func TestSessionSaysWhetherTheInterfaceHasGreeted(t *testing.T) {
	s := &Session{}
	var host module.Host = s
	greeter, ok := host.(interface{ Handshaken() bool })
	if !ok || greeter.Handshaken() {
		t.Fatalf("sin saludo: cumple=%v", ok)
	}
	s.handshaken = true
	if !greeter.Handshaken() {
		t.Fatal("tras el saludo debe decir que sí")
	}
}
