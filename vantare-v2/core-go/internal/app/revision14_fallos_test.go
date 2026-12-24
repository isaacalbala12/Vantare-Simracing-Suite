//go:build r14fallos

package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"vantare/core/internal/core"
	"vantare/core/internal/domain"
	"vantare/core/internal/planreserve"
)

// Un plan de resistencia con 3 vueltas de reserva vale también para un sprint en
// el mismo circuito: con gasolina para 12,5 vueltas de 10 se lee «no llegas».
func TestR14FalloReservaDiceNoLlegasLlegando(t *testing.T) {
	bad, first, stop := 0, 0.0, domain.Strategy{}
	r14Race{laps: 10, tank: 60, start: 50, class: "LMP2", demand: wantsStrategy, reserves: r14Reserve(3), see: func(lap, _ float64, p *domain.Photo) {
		if v := p.State.Player.Strategy.Value; v.Verdict == domain.VerdictStop {
			if bad == 0 {
				first, stop = lap, v
			}
			bad++
		}
	}}.run(t)
	if bad > 0 {
		t.Fatalf("sobran 2,5 vueltas y %d fotos dicen «no llegas», desde la vuelta %.1f: %+v", bad, first, stop)
	}
}

// Una reserva que deja menos de una vuelta útil manda a boxes desde la salida.
func TestR14FalloReservaCasiComoElDeposito(t *testing.T) {
	r14Race{laps: 40, until: 6, tank: 60, start: 60, class: "LMP2", demand: wantsStrategy, reserves: r14Reserve(14), see: func(lap, litres float64, p *domain.Photo) {
		if v := p.State.Player.Strategy.Value; v.Reason == domain.StrategyNoWindow {
			t.Fatalf("en la vuelta %.1f, con %.0f L (%.0f vueltas): «entra en boxes cuanto antes» %+v", lap, litres, litres/4, v)
		}
	}}.run(t)
}

// Y una mayor que el depósito calla el consejo toda la carrera sin decir por qué.
func TestR14FalloReservaMayorQueElDeposito(t *testing.T) {
	last, said := domain.Strategy{}, false
	r14Race{laps: 14, tank: 60, start: 60, class: "LMP2", demand: wantsStrategy, reserves: r14Reserve(16), see: func(_, _ float64, p *domain.Photo) {
		last = p.State.Player.Strategy.Value
		said = said || last.Verdict != domain.VerdictNone
	}}.run(t)
	if !said {
		t.Fatalf("ni un consejo en toda la carrera; lo último: %+v (Other = «Calculando»)", last)
	}
}

// «No está» y «ahora no se puede mirar» no son lo mismo: aquí, una ruta que
// Windows rechaza hace de carpeta que no contesta.
func TestR14FalloSinPoderMirarSePierdeLaReserva(t *testing.T) {
	path := filepath.Join(t.TempDir(), planreserve.Name)
	writePlans(t, path, onePlan("Spa", "GT3", 2))
	out := logged(t)
	r := &planReserves{path: path}
	r.refresh()
	r.path = path + "?"
	if _, err := os.Stat(r.path); err == nil || errors.Is(err, os.ErrNotExist) {
		t.Skip("no imita el fallo:", err)
	}
	r.refresh()
	if len(*r.plans.Load()) == 0 {
		t.Fatalf("la reserva desaparece; registro: %q", out)
	}
}

// En la última vuelta, cuando el líder ya vio la bandera, al piloto aún le queda
// la suya.
func TestR14FalloSinVueltasRestantesEnLaUltima(t *testing.T) {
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
func TestR14FalloPanicoDeVueltasNoVuelve(t *testing.T) {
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

// Una lectura que falla y se arregla en la vuelta siguiente escribe cada vez.
func TestR14FalloErrorIntermitenteLlenaElRegistro(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	lines, a := 0, &r14Flaky{}
	c := core.New(1)
	defer c.Close()
	if err := Drive(ctx, c, a, 1, nil, func(error) { lines++ }, func(*core.Core, bool) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if lines > 10 {
		perDay := float64(lines) / 2 * 86400 * float64(len("núcleo: el snapshot de LMU no se estabilizó\n")) / 1e6
		t.Fatalf("%d líneas en 2 s con una lectura buena entre dos malas: %.0f MB en 24 h", lines, perDay)
	}
}

// r14Flaky lee a 60 Hz y falla una de cada dos.
type r14Flaky struct {
	n    int
	next time.Duration
}

func (f *r14Flaky) Poll(now time.Duration) (domain.Observation, bool, error) {
	f.n++
	f.next = now + time.Second/60
	if f.n%2 == 0 {
		return domain.Observation{}, false, errors.New("el snapshot de LMU no se estabilizó")
	}
	return domain.Observation{}, false, nil
}
func (f *r14Flaky) NextPoll() (time.Duration, bool)       { return f.next, true }
func (*r14Flaky) FreshnessDetail(*domain.Snapshot) string { return "" }

// Con límite de vueltas y de tiempo gana lo que llegue antes; el consejo solo
// mira las vueltas.
func TestR14FalloCarreraConLosDosLimites(t *testing.T) {
	last := domain.Strategy{}
	r14Race{laps: 60, until: 9, tank: 60, start: 60, class: "LMP2", demand: wantsStrategy, each: func(lap float64, s *domain.State) {
		s.Session.RemainingS = domain.Reliable(max(0, 720-lap*60)) // 12 minutos
	}, see: func(_, _ float64, p *domain.Photo) { last = p.State.Player.Strategy.Value }}.run(t)
	if last.Verdict == domain.VerdictStop {
		t.Fatalf("quedan 3 minutos y gasolina para 6 vueltas, y dice: %+v", last)
	}
}
