package core

import (
	"testing"

	"vantare/core/internal/domain"
)

// Un daño imposible que llegara de un adaptador se queda en hueco.
func TestImpossibleDamageIsDropped(t *testing.T) {
	p := &domain.Player{Damage: domain.Damage{
		SuspensionWheels: domain.Reliable([4]float64{1, 1, -0.5, 1}),
		Zones:            domain.Reliable([8]uint8{0, 0, 0, 3}),
		RepairS:          domain.Reliable(-1.0),
	}}
	sanitizePlayer(p)
	if p.Damage != (domain.Damage{}) {
		t.Fatalf("%+v", p.Damage)
	}
}
