package acc

import (
	"testing"
	"time"

	"vantare/core/internal/domain"
)

// Cuando el dato del rival caduca del todo, se queda donde estaba: no salta
// atrás a su última muestra.
func TestAStaleRivalDoesNotJumpBack(t *testing.T) {
	tr := newTranslator(domain.SourceKindLive)
	tr.cars[3] = &rival{update: carUpdate{index: 3, x: 100, location: 1},
		velocity: velocity{filtered: true, filteredValue: [2]float64{50, 0}}}
	tr.pages[pageGraphics] = page{ok: true, at: 2 * udpTTL, bytes: make([]byte, 1588)}
	fresh, stale := tr.observedCar(3, udpTTL-time.Millisecond), tr.observedCar(3, 2*udpTTL)
	a, _ := fresh.Pose.LastKnown()
	b, _ := stale.Pose.LastKnown()
	if stale.Pose.Level != domain.QualityStale || a.XM != b.XM || a.XM <= 100 {
		t.Error(fresh.Pose, stale.Pose)
	}
}
