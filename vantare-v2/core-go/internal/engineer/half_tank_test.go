package engineer

import (
	"slices"
	"testing"

	"vantare/core/internal/domain"
)

// «Medio depósito» es un cruce que se ve, no un nivel: de más de la mitad a la
// mitad o menos, rodando en pista y una vez por depósito (#3049).
func TestHalfTankOnlyWhenSeenCrossing(t *testing.T) {
	type step struct {
		level        float64 // 0: sin dato
		pits, paused bool
		session      domain.SessionID
		want         bool
	}
	for name, steps := range map[string][]step{
		"empezar por debajo":              {{level: 45}, {level: 44}},
		"empezar justo en la mitad":       {{level: 60}, {level: 59}},
		"cruzar en pista":                 {{level: 61}, {level: 60, want: true}, {level: 59}},
		"volver de pausa por debajo":      {{level: 61}, {level: 59, paused: true}, {level: 50}},
		"pausa después de decirlo":        {{level: 61}, {level: 59, want: true}, {level: 59, paused: true}, {level: 58}},
		"corte de datos del depósito":     {{level: 61}, {}, {level: 59}},
		"salir de boxes por debajo":       {{level: 70, pits: true}, {level: 50, pits: true}, {level: 50}, {level: 49}},
		"entrar en boxes sin cruzar":      {{level: 61}, {level: 59, pits: true}, {level: 59}},
		"cambiar de sesión ya por debajo": {{level: 100}, {level: 50, session: 2}, {level: 49, session: 2}},
		"ruido en la mitad":               {{level: 61}, {level: 59.9, want: true}, {level: 60.1}, {level: 59.9}},
		"repostar por encima lo rearma": {{level: 61}, {level: 59, want: true}, {level: 55, pits: true},
			{level: 100, pits: true}, {level: 99}, {level: 60, want: true}},
		"repostar sin llegar a la mitad": {{level: 61}, {level: 59, want: true}, {level: 40, pits: true},
			{level: 55, pits: true}, {level: 54}},
	} {
		s := photo()
		var f families
		for i, c := range steps {
			s.State.Player.Fuel = domain.Fuel{CapacityL: domain.Reliable(120.0)}
			if c.level > 0 {
				s.State.Player.Fuel.LevelL = domain.Reliable(c.level)
			}
			s.State.Cars[0].InPits = domain.Reliable(c.pits)
			s.State.Session.ID = c.session
			s.State.SourceState = domain.SourceStateLive
			if c.paused {
				// La pausa: la fuente deja de estar en directo un momento.
				s.State.SourceState = domain.SourceStateStale
				say(&f, s, 0)
				s.State.SourceState = domain.SourceStateLive
			}
			var want []Intent
			if c.want {
				want = []Intent{FuelHalf}
			}
			if got := say(&f, s, 0); !slices.Equal(got, want) {
				t.Error(name, "paso", i, got)
			}
		}
	}
}
