package app

import (
	"testing"

	"vantare/core/internal/domain"
)

// En la última vuelta, cuando el líder ya vio la bandera, al piloto aún le queda
// la suya.
func TestR14SinVueltasRestantesEnLaUltima(t *testing.T) {
	holes := 0
	r14Race{laps: 11, timed: 600, tank: 60, start: 60, class: "LMP2", demand: wants(0), each: func(lap float64, s *domain.State) {
		// Un líder de otra clase acaba cuando al piloto le falta media vuelta.
		if lap > 10.5 {
			s.Session.Timing.FinishedAtS = domain.Reliable(630.0)
		}
	}, see: func(lap, _ float64, p *domain.Photo) {
		if lap > 10.5 && p.State.Session.LapsRemaining.Level == domain.QualityUnavailable {
			holes++
		}
	}}.run(t)
	if holes > 0 {
		t.Fatalf("%d fotos sin vueltas restantes con el piloto aún en pista", holes)
	}
}

// El consejo vuelve con otra sesión tras un pánico; las vueltas restantes, nunca.
func TestR14PanicoDeVueltasNoVuelve(t *testing.T) {
	s, r := newStrategist(wants(0), nil), racing{id: 1}
	s.mute() // lo que corre guard.Catch
	var photo domain.Snapshot
	r.id = 2
	for range 2000 {
		o := r.next()
		photo.Origin, photo.State = o.Origin, o.State
		photo.State.Session.LapsTotal, photo.State.Session.RemainingS = domain.Quality[uint32]{}, domain.Reliable(900.0)
		s.Derive(&photo)
	}
	if photo.State.Session.LapsRemaining.Level == domain.QualityUnavailable {
		t.Fatal("en la sesión siguiente siguen sin salir")
	}
}

// Con límite de vueltas y de tiempo gana lo que llegue antes; el consejo solo
// mira las vueltas.
func TestR14CarreraConLosDosLimites(t *testing.T) {
	last := domain.Strategy{}
	r14Race{laps: 60, until: 9, tank: 60, start: 60, class: "LMP2", demand: wantsStrategy, each: func(lap float64, s *domain.State) {
		s.Session.RemainingS = domain.Reliable(max(0, 720-lap*60)) // 12 minutos
	}, see: func(_, _ float64, p *domain.Photo) { last = p.State.Player.Strategy.Value }}.run(t)
	if last.Verdict == domain.VerdictStop {
		t.Fatalf("quedan 3 minutos y gasolina para 6 vueltas, y dice: %+v", last)
	}
}
