// Package services es la base de los servicios de usuario: errores cerrados,
// HTTP acotado y el contrato del almacén protegido.
package services

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
)

// Error es la lista cerrada de fallos. No conserva cuerpo remoto, URL, rutas ni
// errores que puedan contener tokens.
type Error int

const (
	ErrUnconfigured Error = iota + 1
	ErrBridgeUnconfigured
	ErrAuthentication
	ErrDenied
	ErrDeviceLimit
	ErrOffline
	ErrInvalidCredential
	ErrExpired
	ErrClock
	ErrStorage
	ErrCorrupt
	ErrCheckoutRecovery
	ErrCheckoutPromotionPending
	ErrCheckoutPlanChangePending
	ErrCheckoutPromotionRecovery
	ErrProtocol
	ErrUnsupported
	ErrBrowserUnavailable
	ErrBusy
	ErrCanceled
	ErrUncertain
	ErrEvidencePending
	ErrTooLarge
	ErrConflict
	ErrPilotRejected
	ErrVersion
	ErrNotFound
	ErrPending
	ErrWeakPassword
	ErrCompromisedPassword
	ErrConfirmationMismatch
	ErrAccountConflict
	ErrAccountChangeIncomplete
	ErrDeletionUnavailable
	ErrRateLimited
	ErrMailVerificationRequired
	ErrMailErasurePending
)

var errorTexts = [...]struct{ name, text string }{
	ErrUnconfigured:              {"Unconfigured", "servicio no configurado"},
	ErrBridgeUnconfigured:        {"BridgeUnconfigured", "servicio no configurado: falta el puente de identidad"},
	ErrAuthentication:            {"Authentication", "se requiere iniciar sesión"},
	ErrDenied:                    {"Denied", "operación no autorizada"},
	ErrDeviceLimit:               {"DeviceLimit", "Tu cuenta está en otro equipo"},
	ErrOffline:                   {"Offline", "servicio sin conexión"},
	ErrInvalidCredential:         {"InvalidCredential", "credencial firmada inválida"},
	ErrExpired:                   {"Expired", "credencial vencida"},
	ErrClock:                     {"Clock", "La hora de tu PC no es correcta: activa la sincronización automática de hora de Windows"},
	ErrStorage:                   {"Storage", "almacenamiento protegido no disponible"},
	ErrCorrupt:                   {"Corrupt", "caché protegida ilegible"},
	ErrCheckoutRecovery:          {"CheckoutRecovery", "Intento de compra ilegible. Se conserva para recuperación asistida: contacta con soporte para comprobar la compra antes de crear otro intento."},
	ErrCheckoutPromotionPending:  {"CheckoutPromotionPending", "Espera: el pago anterior sigue en curso. Tu primer mes se conserva; vuelve a intentarlo cuando termine."},
	ErrCheckoutPlanChangePending: {"CheckoutPlanChangePending", "Hay un pago abierto para otro plan. Espera a que caduque antes de cambiar de plan; tu primer mes se conserva."},
	ErrCheckoutPromotionRecovery: {"CheckoutPromotionRecovery", "No se ha podido comprobar el pago anterior. Vuelve a intentarlo; tu primer mes se conserva. Si persiste, contacta con soporte."},
	ErrProtocol:                  {"Protocol", "respuesta o protocolo inválido"},
	ErrUnsupported:               {"Unsupported", "plataforma no compatible"},
	ErrBrowserUnavailable:        {"BrowserUnavailable", "No se pudo abrir ningún navegador. Copia el enlace y pégalo en un navegador para continuar. El enlace caduca a los tres minutos de iniciar el acceso."},
	ErrBusy:                      {"Busy", "operación en curso"},
	ErrCanceled:                  {"Canceled", "operación cancelada"},
	ErrUncertain:                 {"Uncertain", "resultado sin confirmar"},
	ErrEvidencePending:           {"EvidencePending", "Las capturas no están disponibles todavía. Quítalas del borrador para enviar el informe sin imágenes."},
	ErrTooLarge:                  {"TooLarge", "datos por encima del límite"},
	ErrConflict:                  {"Conflict", "conflicto de revisión"},
	ErrPilotRejected:             {"PilotRejected", "perfil pendiente de corrección: revisa los datos y vuelve a guardar"},
	ErrVersion:                   {"Version", "actualización requerida"},
	ErrNotFound:                  {"NotFound", "sin datos guardados"},
	ErrPending:                   {"Pending", "autorización pendiente"},
	ErrWeakPassword:              {"WeakPassword", "contraseña rechazada"},
	ErrCompromisedPassword:       {"CompromisedPassword", "contraseña filtrada"},
	ErrConfirmationMismatch:      {"ConfirmationMismatch", "el correo de confirmación no coincide con el correo actual"},
	ErrAccountConflict:           {"AccountConflict", "esta cuenta está protegida o ha cambiado de estado"},
	ErrAccountChangeIncomplete:   {"AccountChangeIncomplete", "el cambio quedó incompleto; consulta la cuenta antes de volver a confirmarlo"},
	ErrDeletionUnavailable:       {"DeletionUnavailable", "el borrado todavía no está disponible"},
	ErrRateLimited:               {"RateLimited", "espera un minuto antes de volver a intentarlo"},
	ErrMailVerificationRequired:  {"MailVerificationRequired", "Verifica tu correo principal antes de guardar el permiso de novedades y ofertas"},
	ErrMailErasurePending:        {"MailErasurePending", "El borrado anterior de correos sigue pendiente; espera y vuelve a intentarlo"},
}

func (e Error) Error() string { return errorTexts[e].text }

// Name es la etiqueta cerrada que Rust escribe con {:?} en los registros.
func (e Error) Name() string { return errorTexts[e].name }

// ContentHash es la huella para decisiones de confianza locales, nunca una firma.
func ContentHash(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// RandomID son 32 bytes de entropía del sistema en hexadecimal.
func RandomID() (string, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", ErrStorage
	}
	return hex.EncodeToString(b[:]), nil
}

// Secret viaja al disco y a la red como texto, pero nunca se imprime.
type Secret string

func (Secret) String() string   { return "[redacted]" }
func (Secret) GoString() string { return "[redacted]" }

// Format cubre también los verbos que no llaman a String, como %d.
func (Secret) Format(f fmt.State, _ rune) { _, _ = io.WriteString(f, "[redacted]") }
func (s Secret) Expose() string           { return string(s) }
