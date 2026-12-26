package core

import (
	"testing"

	"vantare/core/internal/domain"
)

// Por vueltas: las del piloto; con el líder en meta, una hasta que él acaba.
func TestLapsRemainingOfALapRace(t *testing.T) {
	for name, tc := range map[string]struct {
		leader, mine uint32
		done         bool
		want         uint32
	}{
		"en la vuelta del líder": {30, 29, false, 11},
		"doblado":                {30, 27, false, 11},
		"el líder acaba antes":   {40, 39, false, 1},
		"doblado, en la suya":    {40, 37, false, 1},
		"doblado, en meta":       {40, 38, true, 0},
		"el piloto las da":       {40, 40, false, 0},
	} {
		cars := []domain.Car{{ID: 1, Position: domain.Reliable(uint32(1)), Laps: domain.Reliable(tc.leader)},
			{ID: 2, Position: domain.Reliable(uint32(2)), Laps: domain.Reliable(tc.mine), Done: tc.done}}
		s := domain.Session{LapsTotal: domain.Reliable(uint32(40))}
		lapsRemaining(&s, cars, &cars[1], option{float64(tc.mine), true})
		if s.LapsRemaining != domain.Estimated(tc.want) {
			t.Errorf("%s: %+v, se esperaba %d", name, s.LapsRemaining, tc.want)
		}
	}
}
