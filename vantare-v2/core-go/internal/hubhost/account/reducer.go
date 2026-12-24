package account

import (
	"log"

	"vantare/core/internal/ipc"
	"vantare/core/internal/services"
	"vantare/core/internal/services/outcome"
)

type transition int

const (
	idle transition = iota
	login
	renewal
	logout
	cancel
	choose
)

// sessionState: la identidad confirmada y la fase de observación tienen un solo dueño.
type sessionState struct {
	identity                   ipc.AccountSession
	pending, waiting, preserve bool
}

func (s *sessionState) current() ipc.AccountSession {
	if s.pending && !s.preserve {
		return ipc.AccountSessionPending
	}
	return s.identity
}

func (s *sessionState) observe(session ipc.AccountSession, preserve bool) {
	if session == ipc.AccountSessionPending {
		s.pending, s.waiting, s.preserve = true, true, preserve
		return
	}
	*s = sessionState{identity: session}
}

// reducer es la máquina de estados del acceso.
type reducer struct {
	configured     bool
	sessionChecked bool
	loginRequested bool
	err            *string
	linkAvailable  bool
	linkCopied     bool
	policy         *ipc.Policy
	session        sessionState
	transition     transition
}

func newReducer() reducer {
	return reducer{
		// Solo reserva la pantalla durante el primer IPC: Status confirma la
		// configuración real del binario de servicios.
		configured: services.ClerkIssuer != "" && services.ClerkClientID != "" && services.ClerkRedirect != "",
		session:    sessionState{identity: ipc.AccountSessionSignedOut},
	}
}

type observation int

const (
	other observation = iota
	begin
	cancelled
	loggedOut
	emailStart
	emailCancel
	emailOther
)

func observationOf(c ipc.ServicesCommand) observation {
	switch c.Command {
	case ipc.ServicesCommandAccountBegin:
		return begin
	case ipc.ServicesCommandAccountCancel:
		return cancelled
	case ipc.ServicesCommandLogout:
		return loggedOut
	case ipc.ServicesCommandAccountEmail:
		switch c.Action.Action {
		case ipc.EmailActionBegin, ipc.EmailActionFinish:
			return emailStart
		case ipc.EmailActionCancel:
			return emailCancel
		}
		return emailOther
	}
	return other
}

func (r *reducer) requested(o observation) {
	if o != other {
		r.err, r.linkAvailable, r.linkCopied = nil, false, false
	}
	switch o {
	case emailStart:
		r.loginRequested, r.policy, r.transition = false, nil, login
	case emailCancel:
		r.loginRequested, r.transition = false, idle
	case emailOther:
		r.loginRequested = false
	case begin, loggedOut:
		r.policy = nil
		r.transition = login
		if o == loggedOut {
			r.transition = logout
		}
		r.loginRequested = true
	case cancelled:
		r.transition, r.loginRequested = cancel, false
	}
}

func (r *reducer) sessionKnown() bool {
	s := r.session.current()
	return s == ipc.AccountSessionSignedIn || s == ipc.AccountSessionNeedsSignIn
}

// observeCachedSession: una observación de fondo no responde a un inicio,
// cancelación ni cierre.
func (r *reducer) observeCachedSession(session *ipc.AccountSession) bool {
	if r.transition != idle || r.loginRequested || session == nil || *session == ipc.AccountSessionPending {
		return false
	}
	if *session == ipc.AccountSessionSignedOut {
		r.policy = nil
	}
	r.session.observe(*session, false)
	r.sessionChecked = true
	return true
}

func (r *reducer) logoutFailed() bool {
	return r.transition == logout && r.err != nil && !r.loginRequested
}

func (r *reducer) canReturnAfterLogout(now uint64) bool {
	return r.logoutFailed() && r.policy != nil && verifies(r.session.current(), r.policy, now)
}

func (r *reducer) observeCorePolicy(policy ipc.Policy) {
	if (r.transition == idle || r.logoutFailed()) && !r.loginRequested && r.sessionKnown() {
		r.policy = &policy
	}
}

func (r *reducer) policyDenial(now uint64) (string, bool) {
	switch p := r.policy; {
	case p == nil:
	case p.State.RequiresAttention():
		return outcome.PolicyMessage(*p)
	case p.Revision > 0 && !p.CurrentAt(now):
		return "Política caducada", true
	case p.CurrentAt(now):
		return "", false
	}
	return "Sin política vigente", true
}

func (r *reducer) required() bool {
	return r.configured && (!r.sessionChecked || !r.sessionKnown() || r.loginRequested ||
		r.transition == logout || r.transition == cancel || r.transition == choose || r.transition == login)
}

func (r *reducer) renewalAcknowledged(reply *ipc.ServicesReply) (poll bool) {
	if r.transition == logout {
		return false
	}
	switch reply.Result {
	case ipc.ServicesReplyError, ipc.ServicesReplyDeviceLimit:
		r.transition, r.err = idle, &reply.Message
	case ipc.ServicesReplyLicense:
		r.transition, r.err = idle, nil
		p := reply.Policy
		if p.State.RequiresAttention() || p.Version != ipc.ControlVersion || p.Revision == 0 {
			message, ok := outcome.PolicyMessage(p)
			if !ok {
				message = "No se pudo verificar la política de acceso"
			}
			r.err = &message
		}
		// OAuth pudo rotar; AccountPoll solo observa la sesión.
		return r.err == nil
	}
	return false
}

// nextPoll dice si toca leer la sesión tras esta respuesta.
func (r *reducer) nextPoll(reply *ipc.ServicesReply) bool {
	pending := reply.Result == ipc.ServicesReplyAccountLink && r.loginRequested ||
		reply.Result == ipc.ServicesReplyAccount && reply.AccountSession == ipc.AccountSessionPending ||
		reply.Result == ipc.ServicesReplyEmail && reply.Stage == ipc.EmailStageAuthorizing
	// Una renovación fallida pudo cambiar la sesión: se lee, no se adivina.
	check := r.transition != logout && reply.Result == ipc.ServicesReplyLicenseFailure ||
		reply.Result == ipc.ServicesReplyStatus && reply.AccountConfigured
	if pending || check {
		return true
	}
	if reply.Result == ipc.ServicesReplyAccount && reply.AccountSession != ipc.AccountSessionPending && r.transition == login {
		// El supervisor renueva tras confirmar la sesión; no se duplica.
		r.transition = idle
	}
	return false
}

// reduce aplica una respuesta; true si la observación de cuenta se acepta.
func (r *reducer) reduce(reply *ipc.ServicesReply, account, profile bool) (accepted bool) {
	previous := r.err
	// Un error de transporte no revoca la política (su caducidad sigue); el
	// cierre definitivo sí retira el acceso.
	switch reply.Result {
	case ipc.ServicesReplyClosed:
		r.policy = nil
		if r.transition == login {
			r.transition = renewal
		}
		r.linkAvailable, r.linkCopied = false, false
	case ipc.ServicesReplyStatus:
		r.configured = reply.AccountConfigured
		if !r.configured {
			r.policy = nil
		}
		r.err = nil
	case ipc.ServicesReplyAccount:
		session := reply.AccountSession
		pending := session == ipc.AccountSessionPending
		// Un callback tardío no revierte un cierre pedido.
		if r.transition == logout && session != ipc.AccountSessionSignedOut {
			r.err = nil
			if reply.Error != nil {
				message := "No se pudo cerrar la sesión: " + *reply.Error
				r.err = &message
				r.session.observe(session, false)
			}
			r.loginRequested = reply.Error == nil
			return reply.Error != nil
		}
		if profile && session == ipc.AccountSessionSignedIn {
			return true
		}
		accepted = true
		if r.transition == logout {
			r.transition = renewal
		}
		if r.transition == cancel {
			r.transition = idle
		}
		// Un sondeo pendiente no sustituye una sesión ya confirmada.
		if pending && r.sessionKnown() && r.transition == idle {
			r.session.observe(session, true)
			return true
		}
		// Releer una sesión igual no retira la política vigente.
		if session != ipc.AccountSessionSignedIn && session != ipc.AccountSessionNeedsSignIn {
			r.policy = nil
		}
		r.session.observe(session, false)
		r.sessionChecked = true
		r.linkAvailable = pending && reply.CopyLink
		r.linkCopied = r.linkCopied && r.linkAvailable
		r.loginRequested = pending
		r.err = nil
		// Con NeedsSignIn el aviso de sesión va aparte.
		if session != ipc.AccountSessionNeedsSignIn && reply.Error != nil {
			message := "No se pudo completar el acceso: " + *reply.Error
			r.err = &message
		}
	case ipc.ServicesReplyLicenseStatus:
		accepted = r.observeCachedSession(reply.Session)
	case ipc.ServicesReplyEmail:
		r.loginRequested, r.err = false, nil
	case ipc.ServicesReplyError:
		if account {
			r.loginRequested = false
			if r.transition == login || r.transition == cancel {
				r.transition = idle
			}
			prefix := "No se pudo completar el acceso: "
			if r.transition == logout {
				prefix = "No se pudo cerrar la sesión: "
			}
			message := prefix + reply.Message
			r.err = &message
		}
	}
	if r.err != nil && (previous == nil || *previous != *r.err) {
		// El texto se ve en pantalla; el registro no copia datos.
		log.Print("account-access: failed; user-message-visible")
	}
	return accepted
}
