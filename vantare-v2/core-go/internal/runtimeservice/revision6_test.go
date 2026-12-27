package runtimeservice

import (
	"testing"
	"time"

	"vantare/core/internal/ipc"
)

// Revisión 6 (#3049): tras el rechazo que recibe un inicio de sesión con el PC
// unos segundos adelantado, nadie vuelve a pedir la licencia.
func TestRevision6ARejectedFirstRenewalIsTriedAgain(t *testing.T) {
	start := time.Now()
	r := renewal{session: ipc.AccountSessionPending}
	r.observe(&ipc.ServicesReply{Result: ipc.ServicesReplyAccount, AccountSession: ipc.AccountSessionSignedIn})
	r.confirmedLogin()
	policy := func(at time.Time) ipc.Policy {
		p := ipc.Denied(ipc.AccessState{Kind: ipc.AccessStateRevoked})
		p.Epoch, p.Revision, p.CheckedAtMs = 1, 1, uint64(at.UnixMilli())
		return p
	}
	claim := func(at time.Time) skip { return r.claim(policy(at), uint64(at.UnixMilli()), at, originAutomatic) }
	if why := claim(start); why != "" {
		t.Fatal("la primera no sale:", why)
	}
	r.completed(ipc.RenewalOutcomeDefinitive, start)
	for at := start; at.Sub(start) < 24*time.Hour; at = at.Add(time.Minute) {
		if claim(at) == "" {
			return
		}
	}
	t.Fatal("24 h con internet y sesión iniciada sin un solo reintento:", r.lastSkip)
}
