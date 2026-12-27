package services

// CoreFailure es el motivo cerrado de un fallo al hablar con el núcleo.
type CoreFailure uint8

const (
	CoreTimeout CoreFailure = iota
	CoreDisconnected
	CoreEOF
	CorePeerGone
	CoreTransport
	CoreUnavailable
	CoreUnknownLegacy
	CoreIdentity
	CoreCommandNotAllowed
	CoreProtocol
	CoreVersion
	CoreInvalidCredential
	CoreRejected
)

var coreDiagnostics = [...]string{
	"rights-transport-timeout", "rights-disconnected", "rights-eof", "rights-peer-gone",
	"rights-transport-transient", "rights-operation-unavailable", "rights-legacy-unknown",
	"rights-peer-identity", "rights-command-not-allowed", "rights-protocol-invalid",
	"rights-version-incompatible", "rights-credential-invalid", "rights-rejected",
}

// Diagnostic es la etiqueta que va a los registros.
func (f CoreFailure) Diagnostic() string { return coreDiagnostics[f] }

// CoreError es Error::Core de Rust.
type CoreError struct{ Failure CoreFailure }

func (e CoreError) Error() string {
	switch e.Failure {
	case CoreVersion:
		return "componentes incompatibles: reinicia la app con la misma versión"
	case CoreRejected:
		return "operación rechazada por el núcleo"
	case CoreIdentity:
		return "no se pudo verificar el componente local"
	case CoreProtocol:
		return "respuesta local inválida; vuelve a intentarlo"
	}
	return "conexión local interrumpida; se volverá a intentar"
}
