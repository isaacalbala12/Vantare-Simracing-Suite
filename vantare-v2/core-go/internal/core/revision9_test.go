package core_test

// Revisión 9: consumo previsto, tendencia y sectores en momentos que se dan en
// pista. Cada prueba falla con el código revisado.

import (
	"encoding/binary"
	"math"
	"testing"
	"time"

	"vantare/core/internal/core"
	"vantare/core/internal/domain"
)

const (
	rev9Track  = 13600.0
	rev9PerLap = 3.0
)

// rev9Sim entrega fotos de un jugador con un rival, a 60 Hz si no se dice.
type rev9Sim struct {
	t     *testing.T
	c     *core.Core
	at    time.Duration
	lap   uint32
	fuel  float64
	pits  bool
	rival domain.Quality[float64]
}

func (s *rev9Sim) photo(distance float64) *domain.State {
	s.t.Helper()
	s.at += time.Second / 60
	o := &domain.Observation{
		Origin: domain.Origin{SourceTime: s.at, HasSourceTime: true, ReceivedAt: s.at},
		State: domain.State{
			SourceState: domain.SourceStateLive,
			Session:     domain.Session{ID: 1, TrackLengthM: domain.Reliable(rev9Track), ElapsedS: domain.Reliable(s.at.Seconds())},
			Player:      &domain.Player{Car: 1, Fuel: domain.Fuel{LevelL: domain.Reliable(s.fuel), CapacityL: domain.Reliable(100.0)}},
			Cars: []domain.Car{
				{ID: 1, Laps: domain.Reliable(s.lap), LapDistanceM: domain.Reliable(distance), InPits: domain.Reliable(s.pits)},
				{ID: 2, RelativeS: s.rival, InPits: domain.Reliable(false)},
			},
		},
	}
	if err := s.c.Observe(o); err != nil {
		s.t.Fatal(err)
	}
	return &latest(s.c).State
}

// drive recorre de from a to metros y devuelve la previsión más alejada del
// gasto real y dónde se enseñó, y en cuántas fotos de cuántas había dato.
func (s *rev9Sim) drive(from, to float64) (worst, where float64, shown, photos int) {
	worst = rev9PerLap
	for d := from; d < to; d += 20 {
		s.fuel -= rev9PerLap * 20 / rev9Track
		v, ok := s.photo(d).Player.Fuel.LapProjectionL.Current()
		photos++
		if ok {
			shown++
			if math.Abs(v-rev9PerLap) > math.Abs(worst-rev9PerLap) {
				worst, where = v, d
			}
		}
	}
	return
}

func rev9Check(t *testing.T, worst, where float64) {
	t.Helper()
	if math.Abs(worst-rev9PerLap) > 0.3*rev9PerLap {
		t.Fatalf("consumo previsto %.2f L/vuelta en el metro %.0f; el gasto real es %.2f", worst, where, rev9PerLap)
	}
}

// Vuelta de formación y primera vuelta: el contador sigue en 0 al cruzar meta,
// así que el gasto de las dos se reparte entre lo recorrido desde meta.
func TestRevision9ProjectionAfterAFormationLap(t *testing.T) {
	s := &rev9Sim{t: t, c: core.New(1), fuel: 90}
	s.drive(rev9Track-60, rev9Track) // parrilla
	s.drive(0, rev9Track)            // formación
	worst, where, _, _ := s.drive(0, rev9Track-20)
	rev9Check(t, worst, where)
}

// Repostaje a caudal real: 2,4 L/s son 0,04 L por foto, menos que el umbral de
// 0,05 L, así que no se ve. Con el cajón después de meta, la vuelta de salida
// descuenta los litros cargados.
func TestRevision9ProjectionAfterASplash(t *testing.T) {
	for _, litres := range []float64{2, 40} {
		s := &rev9Sim{t: t, c: core.New(1), fuel: 12, lap: 9}
		s.drive(rev9Track-1000, rev9Track)
		s.lap, s.pits = 10, true
		s.drive(0, 200)
		for added := 0.0; added < litres; added += 2.4 / 60 {
			s.fuel += 2.4 / 60
			s.photo(200)
		}
		s.drive(200, 400)
		s.pits = false
		worst, where, shown, photos := s.drive(400, rev9Track-20)
		if math.Abs(worst-rev9PerLap) > 0.3*rev9PerLap {
			t.Errorf("tras cargar %.0f L: previsto %.2f L/vuelta en el metro %.0f; real %.2f", litres, worst, where, rev9PerLap)
		}
		if shown < photos/2 {
			t.Errorf("tras cargar %.0f L: previsión en %d de %d fotos de la vuelta de salida", litres, shown, photos)
		}
	}
}

// Volver al garaje a media vuelta y salir con menos gasolina: los litros que
// quita el mecánico cuentan como gastados.
func TestRevision9ProjectionAfterUnloadingFuelInTheGarage(t *testing.T) {
	s := &rev9Sim{t: t, c: core.New(1), fuel: 90, lap: 3}
	s.drive(0, 2000)
	s.pits = true
	s.photo(300)
	s.fuel = 15
	for range 60 {
		s.photo(300)
	}
	s.pits = false
	worst, where, _, _ := s.drive(300, rev9Track-20)
	rev9Check(t, worst, where)
}

// Vantare arranca a 200 m de meta: lo que cambia el hueco en esos metros se
// enseña toda la vuelta siguiente como si fuera el cambio de una vuelta.
func TestRevision9TrendNeedsAWholeLap(t *testing.T) {
	s := &rev9Sim{t: t, c: core.New(1), fuel: 50, lap: 5}
	const perLap = -2.0
	gap := 10.0
	run := func(from, to float64) (state *domain.State) {
		for d := from; d < to; d += 20 {
			gap += perLap * 20 / rev9Track
			s.rival = domain.Reliable(gap)
			state = s.photo(d)
		}
		return
	}
	run(rev9Track-200, rev9Track)
	s.lap++
	state := run(0, 1000)
	if v, ok := state.Cars[1].RelativeTrendSPerLap.Current(); ok && math.Abs(v-perLap) > 0.5 {
		t.Fatalf("tendencia %+.2f s/vuelta con el rival acercándose a %+.2f", v, perLap)
	}
}

// Dos vueltas propias: 60,0+72,0 y 61,0+70,5. El mejor S2 es 70,5. LMU da el
// mejor S1 y el mejor S1+S2 (acumulado), que son de vueltas distintas: la resta
// es un sector que nadie ha hecho.
func TestRevision9BestSectorTwoWasReallyDriven(t *testing.T) {
	r := newRev7Race(t, 2, 200*time.Millisecond)
	row := rev7Scoring + rev7Player*rev7Row
	type lap struct{ s1, s2, s3 float64 }
	laps := []lap{{60, 72, 80}, {61, 70.5, 80}}
	bestS1, bestS12, best, bestLapS12, realS2 := math.Inf(1), math.Inf(1), math.Inf(1), 0.0, math.Inf(1)
	var s *domain.Snapshot
	for i, l := range laps {
		total := l.s1 + l.s2 + l.s3
		bestS1, bestS12, realS2 = min(bestS1, l.s1), min(bestS12, l.s1+l.s2), min(realS2, l.s2)
		if total < best {
			best, bestLapS12 = total, l.s1+l.s2
		}
		r.player(uint16(6+i), 100, 1.7, best, 50)
		for at, v := range map[int]float64{128: bestS1, 136: bestS12, 152: l.s1, 160: l.s1 + l.s2, 168: total} {
			r.f64(row+at, v)
		}
		binary.LittleEndian.PutUint32(r.b[row+532:], math.Float32bits(float32(bestLapS12)))
		s = r.photo()
		if got, ok := s.State.PlayerCar().LastSectorsS[1].Current(); !ok || math.Abs(got-l.s2) > 1e-9 {
			t.Fatalf("S2 de la vuelta %d: %v", i, got)
		}
	}
	got, ok := s.State.PlayerCar().BestSectorsS[1].Current()
	if ok && math.Abs(got-realS2) > 0.05 {
		t.Fatalf("mejor S2 %.2f s; el mejor hecho es %.2f s", got, realS2)
	}
}

// Carrera por tiempo con el reloj agotado: queda la vuelta en curso del líder y
// faltan 0 s, no se deja de saber.
func TestRevision9RemainingAfterTimeRunsOut(t *testing.T) {
	r := newRev7Race(t, 2, 200*time.Millisecond)
	r.clock = 39999.9
	r.player(100, 5000, 80, 240, 50)
	if v, ok := r.photo().State.Session.RemainingS.Current(); !ok || math.Abs(v-0.1) > 1e-6 {
		t.Fatalf("antes del final: %v %v", v, ok)
	}
	if v, ok := r.photo().State.Session.RemainingS.Current(); !ok || v != 0 {
		t.Fatalf("0,1 s después del final: %v ok=%v, se esperaba 0", v, ok)
	}
}
