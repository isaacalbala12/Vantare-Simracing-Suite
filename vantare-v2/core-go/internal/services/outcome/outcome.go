// Package outcome es la única clasificación de acceso (ADR 0102): qué significa
// un resultado y qué efectos tiene.
package outcome

import (
	"errors"
	"time"

	"vantare/core/internal/ipc"
	"vantare/core/internal/services"
)

// NoticeAfter: el transporte no desmiente un rechazo accionable anterior.
func NoticeAfter(current *ipc.LicenseNotice, next ipc.LicenseNotice) *ipc.LicenseNotice {
	if next.Kind == ipc.LicenseNoticeDeviceLimit || next.Outcome == ipc.RenewalOutcomeDefinitive {
		return &next
	}
	return current
}

// Rango de chrono: fuera de él no hay fecha que mostrar.
const maxDateMillis = 8_210_266_876_799_999

// PolicyMessage es el aviso del estado, con la frontera en hora local.
func PolicyMessage(policy ipc.Policy) (string, bool) {
	message := policy.State.Message()
	if message == "" {
		return "", false
	}
	if policy.State.Kind != ipc.AccessStateClockBehind {
		return message, true
	}
	if policy.State.UntilMs > maxDateMillis {
		return message + " La frontera guardada está fuera del rango de fechas.", true
	}
	until := time.UnixMilli(int64(policy.State.UntilMs)).Format("02/01/2006 15:04:05 -07:00")
	return message + " Frontera guardada (hora local): " + until + ".", true
}

// Origin conserva de dónde vino el fallo; ninguna renovación revoca.
type Origin struct {
	kind                            uint8
	automatic, cachedClockRejection bool
}

// Renewal es una renovación de licencia.
func Renewal(automatic bool) Origin { return Origin{kind: 0, automatic: automatic} }

// OAuth es una renovación de sesión.
func OAuth(automatic bool) Origin { return Origin{kind: 1, automatic: automatic} }

// Core es una respuesta del núcleo.
func Core(cachedClockRejection bool) Origin {
	return Origin{kind: 2, cachedClockRejection: cachedClockRejection}
}

// Revocation: las únicas acciones con autoridad para revocar derechos locales.
type Revocation uint8

const (
	Logout Revocation = iota
	IdentityChange
	DeviceReset
)

// Outcome dice el resultado y los efectos. Revoke exige el ACK durable antes de
// anunciar la revocación o cerrar la sesión.
type Outcome struct {
	Renewal                      ipc.RenewalOutcome
	Revoke, SignOut, NeedsSignIn bool
}

// Action son los efectos de una acción explícita del usuario.
func Action(a Revocation) Outcome {
	return Outcome{Renewal: ipc.RenewalOutcomeTransient, Revoke: true, SignOut: a == Logout}
}

// Failure clasifica un fallo según su origen.
func Failure(err error, origin Origin) Outcome {
	var known services.Error
	errors.As(err, &known)
	var core services.CoreError
	rejected := errors.As(err, &core) && core.Failure == services.CoreRejected
	// Columnas definitivas: renovación, OAuth y respuesta del núcleo.
	var renewal, oauth, fromCore bool
	switch {
	case known == services.ErrAuthentication:
		renewal, oauth = true, true
	case known == services.ErrDenied, known == services.ErrConflict, known == services.ErrDeviceLimit:
		renewal, fromCore = true, true
	case known == services.ErrInvalidCredential, known == services.ErrExpired:
		fromCore = true
	case rejected:
		renewal = true
	}
	var definitive, needsSignIn bool
	switch origin.kind {
	case 0:
		if origin.automatic && known == services.ErrAuthentication {
			needsSignIn = true
		} else {
			definitive = renewal
		}
	case 1:
		definitive, needsSignIn = oauth, oauth
	default:
		definitive = fromCore || origin.cachedClockRejection && known == services.ErrClock
	}
	result := Outcome{Renewal: ipc.RenewalOutcomeTransient, NeedsSignIn: needsSignIn}
	if definitive {
		result.Renewal = ipc.RenewalOutcomeDefinitive
	}
	return result
}

// Reply clasifica una respuesta de servicios, sin efectos locales.
func Reply(reply ipc.ServicesReply) Outcome {
	renewal := ipc.RenewalOutcomeTransient
	switch reply.Result {
	case ipc.ServicesReplyLicense:
		if reply.Policy.State.PermitsAccess() && reply.Policy.CurrentAt(reply.Policy.CheckedAtMs) {
			renewal = ipc.RenewalOutcomeVerified
		}
	case ipc.ServicesReplyLicenseFailure:
		renewal = reply.Outcome
	case ipc.ServicesReplyDeviceLimit:
		renewal = ipc.RenewalOutcomeDefinitive
	}
	return Outcome{Renewal: renewal}
}

const (
	// RenewAheadAutoMs: margen de la renovación automática fuera de carrera.
	RenewAheadAutoMs = 36 * 60 * 60_000
	// RenewAheadUrgentMs: única ventana que abre la red en carrera.
	RenewAheadUrgentMs = 60 * 60_000
)

// RenewalUrgent: renovar antes del vencimiento firmado, sin gracia local.
func RenewalUrgent(policy ipc.Policy, wall uint64) bool {
	return within(policy, wall, RenewAheadUrgentMs)
}

// RenewalDue: toca renovar; sin fecha firmada nunca se adelanta.
func RenewalDue(policy ipc.Policy, wall uint64) bool { return within(policy, wall, RenewAheadAutoMs) }

// RenewalDeadline es la fecha firmada.
func RenewalDeadline(policy ipc.Policy) *uint64 { return policy.SignedUntilMs }

func within(policy ipc.Policy, wall, ahead uint64) bool {
	limit := wall + ahead
	if limit < wall {
		limit = ^uint64(0)
	}
	return policy.SignedUntilMs != nil && *policy.SignedUntilMs <= limit
}
