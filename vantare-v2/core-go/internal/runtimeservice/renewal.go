// Planificación de la renovación de licencia con relojes inyectados; nunca a
// partir de textos de la interfaz.

package runtimeservice

import (
	"log"
	"time"

	"vantare/core/internal/ipc"
	"vantare/core/internal/services/outcome"
)

// Respuesta correcta sin fecha nueva: consulta cada hora mientras quede más de
// una hora firmada y, en la última, cada 15 min. Nunca amplía la credencial.
const (
	unchangedPoll       = time.Hour
	unchangedPollUrgent = 15 * time.Minute
)

type renewalOrigin uint8

const (
	originAutomatic renewalOrigin = iota
	originPurchase
)

// liveAllowed: en carrera solo sin acceso, con la fecha encima o tras comprar.
func liveAllowed(policy ipc.Policy, wall uint64, origin renewalOrigin) bool {
	return !policy.State.PermitsAccess() || outcome.RenewalUrgent(policy, wall) || origin == originPurchase
}

// skip es por qué no toca renovar; "" si toca.
type skip string

const (
	skipNoSession skip = "license-auto-no-session"
	skipBlocked   skip = "license-auto-definitive"
	skipStale     skip = "license-auto-stale-policy"
	skipNotDue    skip = "license-auto-not-due"
	skipLive      skip = "license-auto-live"
	skipBackoff   skip = "license-auto-backoff"
)

type renewal struct {
	session      ipc.AccountSession // "" = desconocida
	lastAttempt  time.Time
	failures     uint8
	rejections   uint8 // rechazos definitivos seguidos
	lastVerified bool
	verifiedAt   time.Time
	blocked      bool
	lastSkip     skip
	lastCheck    time.Time
	loginDue     bool
}

func (r *renewal) signedIn() bool { return r.session == ipc.AccountSessionSignedIn }

// observe: sondear un inicio pendiente no repone el suelo ni un rechazo definitivo.
func (r *renewal) observe(reply *ipc.ServicesReply) {
	if reply.Result == ipc.ServicesReplyAccount {
		r.session = reply.AccountSession
	}
}

func (r *renewal) shouldCheck(connected bool, now time.Time) bool {
	return connected || r.lastCheck.IsZero() || now.Sub(r.lastCheck) >= 30*time.Second
}

func (r *renewal) completed(result ipc.RenewalOutcome, now time.Time) {
	r.lastVerified = result == ipc.RenewalOutcomeVerified
	switch result {
	case ipc.RenewalOutcomeVerified:
		r.verifiedAt, r.failures, r.rejections, r.blocked = now, 0, 0, false
	case ipc.RenewalOutcomeDefinitive:
		r.blocked = true
		if r.rejections < 255 {
			r.rejections++
		}
	default:
		r.blocked = false
		if r.failures < 255 {
			r.failures++
		}
	}
}

// userRecovery conserva lastAttempt: una acción no crea una ráfaga automática.
func (r *renewal) userRecovery() {
	r.lastVerified, r.blocked, r.failures, r.rejections = false, false, 0, 0
}

func (r *renewal) confirmedLogin() {
	r.userRecovery()
	r.loginDue = true
}

func (r *renewal) delay() time.Duration {
	switch r.failures {
	case 0, 1:
		return time.Minute
	case 2:
		return 2 * time.Minute
	case 3:
		return 4 * time.Minute
	case 4:
		return 8 * time.Minute
	}
	return 15 * time.Minute
}

// claim reserva un intento o dice por qué no.
func (r *renewal) claim(policy ipc.Policy, wall uint64, now time.Time, origin renewalOrigin) skip {
	why := r.reason(policy, wall, now, origin)
	if why != "" {
		// Solo al cambiar: no llenar el registro en cada tic.
		if r.lastSkip != why {
			log.Print(string(why))
		}
		r.lastSkip = why
		return why
	}
	r.lastSkip, r.lastAttempt, r.loginDue = "", now, false
	return ""
}

func (r *renewal) reason(policy ipc.Policy, wall uint64, now time.Time, origin renewalOrigin) skip {
	switch {
	case !r.signedIn():
		return skipNoSession
	// Un rechazo solo es definitivo mientras quede acceso: sin ninguna
	// credencial buena se reintenta, cada vez más despacio.
	case r.blocked && policy.State.PermitsAccess():
		return skipBlocked
	case policy.Version != ipc.ControlVersion || policy.Revision == 0 || wall < policy.CheckedAtMs || wall-policy.CheckedAtMs >= 2000:
		return skipStale
	case policy.Live && !liveAllowed(policy, wall, origin):
		return skipLive
	case !r.lastAttempt.IsZero() && now.Sub(r.lastAttempt) < r.policyDelay(policy, wall, origin):
		return skipBackoff
	}
	due := origin == originPurchase || r.loginDue || r.failures > 0 || !policy.State.PermitsAccess() ||
		// Sin fecha firmada (Free incluido): al arrancar y cada día. Relanzar el
		// auxiliar no repone este estado.
		(policy.SignedUntilMs == nil && (r.verifiedAt.IsZero() || now.Sub(r.verifiedAt) >= 24*time.Hour)) ||
		(r.lastAttempt.IsZero() && policy.Catalog == ipc.CatalogAccessFree) ||
		// Fuera de carrera se adelanta a 36 h; en carrera manda liveAllowed.
		outcome.RenewalDue(policy, wall)
	if !due {
		return skipNotDue
	}
	return ""
}

func (r *renewal) policyDelay(policy ipc.Policy, wall uint64, origin renewalOrigin) time.Duration {
	if r.blocked {
		return min(time.Hour, time.Minute<<min(r.rejections, 6))
	}
	if end := outcome.RenewalDeadline(policy); end != nil && wall < *end && *end-wall <= 5*60_000 {
		// Aún hay intentos junto al vencimiento, con suelo de un minuto.
		return time.Minute
	}
	if origin != originPurchase && r.lastVerified && policy.State.PermitsAccess() && outcome.RenewalDue(policy, wall) {
		// Un 200 válido sin fecha nueva no es un fallo de transporte.
		if outcome.RenewalUrgent(policy, wall) {
			return unchangedPollUrgent
		}
		return unchangedPoll
	}
	return r.delay()
}
