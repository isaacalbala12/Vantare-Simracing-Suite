package ipc

import (
	"fmt"
	"io"
)

// Los tipos con secretos (nonce, credencial, contraseña, enlace de acceso) no
// se pueden imprimir: Format cubre todos los verbos de fmt.

func (CoreLink) String() string   { return "CoreLink([redacted])" }
func (CoreLink) GoString() string { return "CoreLink([redacted])" }
func (CoreLink) Format(f fmt.State, _ rune) {
	_, _ = io.WriteString(f, "CoreLink([redacted])")
}

func (Bootstrap) String() string   { return "Bootstrap([redacted])" }
func (Bootstrap) GoString() string { return "Bootstrap([redacted])" }
func (Bootstrap) Format(f fmt.State, _ rune) {
	_, _ = io.WriteString(f, "Bootstrap([redacted])")
}

func (ControlCommand) String() string   { return "ControlCommand([redacted])" }
func (ControlCommand) GoString() string { return "ControlCommand([redacted])" }
func (ControlCommand) Format(f fmt.State, _ rune) {
	_, _ = io.WriteString(f, "ControlCommand([redacted])")
}

func (ControlRequest) String() string   { return "ControlRequest([redacted])" }
func (ControlRequest) GoString() string { return "ControlRequest([redacted])" }
func (ControlRequest) Format(f fmt.State, _ rune) {
	_, _ = io.WriteString(f, "ControlRequest([redacted])")
}

func (SupervisorHello) String() string   { return "SupervisorHello([redacted])" }
func (SupervisorHello) GoString() string { return "SupervisorHello([redacted])" }
func (SupervisorHello) Format(f fmt.State, _ rune) {
	_, _ = io.WriteString(f, "SupervisorHello([redacted])")
}

func (ServicesRequest) String() string   { return "ServicesRequest([redacted])" }
func (ServicesRequest) GoString() string { return "ServicesRequest([redacted])" }
func (ServicesRequest) Format(f fmt.State, _ rune) {
	_, _ = io.WriteString(f, "ServicesRequest([redacted])")
}

func (EmailAction) String() string   { return "EmailAction([redacted])" }
func (EmailAction) GoString() string { return "EmailAction([redacted])" }
func (EmailAction) Format(f fmt.State, _ rune) {
	_, _ = io.WriteString(f, "EmailAction([redacted])")
}

func (ServicesCommand) String() string   { return "ServicesCommand([redacted])" }
func (ServicesCommand) GoString() string { return "ServicesCommand([redacted])" }
func (ServicesCommand) Format(f fmt.State, _ rune) {
	_, _ = io.WriteString(f, "ServicesCommand([redacted])")
}

func (LoginLink) String() string   { return "LoginLink([redacted])" }
func (LoginLink) GoString() string { return "LoginLink([redacted])" }
func (LoginLink) Format(f fmt.State, _ rune) {
	_, _ = io.WriteString(f, "LoginLink([redacted])")
}

func (ServicesReply) String() string   { return "ServicesReply([redacted])" }
func (ServicesReply) GoString() string { return "ServicesReply([redacted])" }
func (ServicesReply) Format(f fmt.State, _ rune) {
	_, _ = io.WriteString(f, "ServicesReply([redacted])")
}

func (ServicesResponse) String() string   { return "ServicesResponse([redacted])" }
func (ServicesResponse) GoString() string { return "ServicesResponse([redacted])" }
func (ServicesResponse) Format(f fmt.State, _ rune) {
	_, _ = io.WriteString(f, "ServicesResponse([redacted])")
}

func (AccountGeneration) String() string   { return "AccountGeneration([redacted])" }
func (AccountGeneration) GoString() string { return "AccountGeneration([redacted])" }
func (AccountGeneration) Format(f fmt.State, _ rune) {
	_, _ = io.WriteString(f, "AccountGeneration([redacted])")
}
