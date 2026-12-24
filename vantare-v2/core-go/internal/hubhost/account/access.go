package account

import (
	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/ipc"
)

// verifies dice si la política de esta sesión verifica por sí sola en now. La
// navegación local no verifica licencias ni concede derechos al núcleo.
func verifies(session ipc.AccountSession, policy *ipc.Policy, now uint64) bool {
	if session != ipc.AccountSessionSignedIn && session != ipc.AccountSessionNeedsSignIn {
		return false
	}
	return policy.State.PermitsAccess() && policy.CurrentAt(now)
}

// licenseView es nil salvo con acceso verificado y sin bloqueo, y una política
// de la sesión vigente en wall.
func licenseView(access module.AccessView, session ipc.AccountSession, policy *ipc.Policy, wall uint64) *LicenseView {
	if policy == nil || !access.Verified || access.Blocked || !verifies(session, policy, wall) {
		return nil
	}
	out := &LicenseView{Tester: policy.Tester, Status: "active", UntilMs: policy.SignedUntilMs}
	switch {
	case policy.State.Kind == ipc.AccessStateGrace:
		// La pantalla exige fecha en gracia: sin fecha, sin fila.
		out.Status = "grace"
		if policy.GraceUntilMs != nil {
			out.UntilMs = policy.GraceUntilMs
		}
		if out.UntilMs == nil {
			return nil
		}
	case out.UntilMs != nil && (*out.UntilMs < wall || *out.UntilMs-wall <= WarnMs):
		out.Status = "expiring"
	}
	return out
}
