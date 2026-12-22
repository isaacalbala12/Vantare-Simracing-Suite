package hubhost

import "vantare/core/internal/hubhost/module"

// El supervisor conserva la sesión (núcleo, overlays, grabación) y suelta solo el Hub.
const (
	exitRestart = 10
	exitDetach  = 11
)

// closeCanAdvance: un motivo pendiente solo sube: Window < Restart < Live/EOF
// del dueño. Los dos últimos son equivalentes y ninguno reinicia un cierre forzado.
func closeCanAdvance(current, next module.CloseReason) bool {
	rank := func(reason module.CloseReason) int {
		switch reason {
		case "":
			return -1
		case module.CloseWindow:
			return 0
		case module.CloseRestart:
			return 1
		}
		return 2
	}
	return rank(next) > rank(current)
}

// codeForOwner: una sesión que se está parando no hace caso de un desacople: si
// el dueño suelta la entrada de control, es una salida normal (#2940).
func codeForOwner(code uint8, controlled bool, controlClosed func() bool) uint8 {
	if code == exitDetach && controlled && controlClosed() {
		return 0
	}
	return code
}

// closeCode es el código de un cierre aún sin respuesta. El reinicio de una
// actualización gana el suyo solo cuando la interfaz lo acepta.
func closeCode(reason module.CloseReason, sourceConnected bool) uint8 {
	if reason == module.CloseLive || reason == module.CloseWindow && sourceConnected {
		return exitDetach
	}
	return 0
}

// conclude: un cierre que solo suelta el Hub conserva el resultado aunque la
// interfaz o su tubería fallen: un error haría que el supervisor lo reabriera
// (#2934). Igual la salida normal de una sesión que se para (#2946).
func conclude(code uint8, ended error, ownerReleased bool) (uint8, error) {
	if code == exitDetach || code == 0 && ownerReleased || ended == nil {
		return code, nil
	}
	return 0, ended
}
