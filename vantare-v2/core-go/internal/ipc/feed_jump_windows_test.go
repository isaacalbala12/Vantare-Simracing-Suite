package ipc

import (
	"testing"
	"time"
)

// Un salto de la hora de Windows entre dos lecturas no deja la política sin
// vigencia, y tampoco la alarga.
func TestAClockJumpBetweenReadsNeitherBlinksNorExtends(t *testing.T) {
	now := wallOrNever()
	for _, jump := range []int64{-3_600_000, -5000, 5000, 3_600_000} {
		checked := uint64(int64(now) - jump)
		end := checked + 60_000
		policy := active(1, 1, checked)
		policy.SignedUntilMs = &end
		got := arrival{time.Now(), checked}.rebase(policy, now)
		if !got.ObservableAt(now) || !got.State.PermitsAccess() {
			t.Fatal(jump, "parpadea", got)
		}
		if left := int64(*got.SignedUntilMs) - int64(now); left > 60_000 {
			t.Fatal(jump, "alarga lo firmado", left)
		}
		// La antigüedad sigue contando: a los 2 s ya no vale.
		old := arrival{time.Now().Add(-3 * time.Second), checked}.rebase(policy, now+3000)
		if old.ObservableAt(now + 3000) {
			t.Fatal(jump, "alarga la vigencia")
		}
	}
}
