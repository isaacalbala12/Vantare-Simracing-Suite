package core_test

import (
	"math"
	"testing"

	"vantare/core/internal/core"
	"vantare/core/internal/domain"
)

const lapM = 13623.9677734375

// lapCar es un coche a metres de meta: su mTimeIntoLap va en su propia vuelta
// estimada, con un ritmo que cambia a lo largo de la vuelta.
func lapCar(id domain.CarID, estimate, metres float64) domain.Car {
	into := func(m float64) float64 {
		f := m / lapM
		return estimate * (f + 0.04*math.Sin(2*math.Pi*f))
	}
	return domain.Car{
		ID: id, Laps: domain.Reliable(uint32(3)), LapDistanceM: domain.Reliable(metres),
		EstimatedLapS: domain.Estimated(estimate), TrackTimeS: domain.Reliable(into(metres)),
		BestLapS: domain.Reliable(estimate * 1.1), InPits: domain.Reliable(false),
	}
}

// relativePhoto publica los coches con el primero de jugador.
func relativePhoto(t *testing.T, c *core.Core, player domain.CarID, cars ...domain.Car) []domain.Car {
	t.Helper()
	o := &domain.Observation{State: domain.State{
		SourceState: domain.SourceStateLive, Cars: cars, Player: &domain.Player{Car: player},
		Session: domain.Session{TrackLengthM: domain.Reliable(lapM)},
	}}
	if err := c.Observe(o); err != nil {
		t.Fatal(err)
	}
	return latest(c).State.Cars
}

// Una vuelta entera metro a metro, en la misma clase y en clases distintas:
// relativo continuo (también al cruzar meta), con el signo del camino corto y
// opuesto al intercambiar los papeles.
func TestRelativeAllAroundTheLap(t *testing.T) {
	for _, tc := range []struct {
		name      string
		mine, his float64
		gapM      float64
	}{
		{"misma clase, rival 500 m delante", 210, 210, 500},
		{"misma clase, rival 500 m detrás", 210, 210, -500},
		{"GT3 visto desde un Hypercar", 210, 247, 300},
		{"Hypercar visto desde un GT3", 247, 210, -300},
		{"casi media vuelta", 210, 247, 0.49 * lapM},
	} {
		c := core.New(1)
		previous := math.NaN()
		for m := 0.0; m < 2*lapM; m += 1 {
			mine := math.Mod(m, lapM)
			his := math.Mod(m+tc.gapM+lapM, lapM)
			a, b := lapCar(1, tc.mine, mine), lapCar(2, tc.his, his)
			got, ok := relativePhoto(t, c, 1, a, b)[1].RelativeS.Current()
			back, ok2 := relativePhoto(t, c, 2, a, b)[0].RelativeS.Current()
			if !ok || !ok2 {
				t.Fatalf("%s, %.0f m: sin relativo", tc.name, m)
			}
			// Con distinta escala, la suma cero es en fracción de vuelta.
			if sum := got/tc.mine + back/tc.his; math.Abs(math.Remainder(sum, 1)) > 1e-9 {
				t.Fatalf("%s, %.0f m: %+.3f s y al revés %+.3f s", tc.name, m, got, back)
			}
			if math.Abs(tc.gapM) < 0.4*lapM && math.Signbit(got) != math.Signbit(tc.gapM) {
				t.Fatalf("%s, %.0f m: signo de %+.3f s", tc.name, m, got)
			}
			// A media vuelta justa el camino corto cambia de lado: es el único salto.
			opposite := math.Abs(math.Abs(got)-tc.mine/2) < 0.1
			if !math.IsNaN(previous) && !opposite && math.Abs(got-previous) > 0.1 {
				t.Fatalf("%s, %.0f m: salto de %+.3f a %+.3f s", tc.name, m, previous, got)
			}
			previous = got
		}
	}
}

// Parados, en la vuelta 0, en boxes y con datos que faltan.
func TestRelativeStandingPitsAndGaps(t *testing.T) {
	c := core.New(1)
	a, b := lapCar(1, 210, 1000), lapCar(2, 247, 1400)
	a.Laps, b.Laps = domain.Reliable(uint32(0)), domain.Reliable(uint32(0))
	first := relativePhoto(t, c, 1, a, b)[1].RelativeS
	for range 100 {
		if got := relativePhoto(t, c, 1, a, b)[1].RelativeS; got != first {
			t.Fatalf("parados: %+v tras %+v", got, first)
		}
	}
	if player := relativePhoto(t, c, 1, a, b)[0].RelativeS; player != domain.Estimated(0.0) {
		t.Errorf("el jugador consigo mismo: %+v", player)
	}
	b.InPits = domain.Reliable(true)
	if got := relativePhoto(t, c, 1, a, b)[1].RelativeS; got != (domain.Quality[float64]{}) {
		t.Errorf("rival en boxes: %+v", got)
	}
	b.InPits, a.InPits = domain.Reliable(false), domain.Reliable(true)
	if got := relativePhoto(t, c, 1, a, b)[1].RelativeS; got != first {
		t.Errorf("jugador en boxes: %+v", got)
	}
	// Sin estimada del rival: fracción de vuelta por la estimada del jugador.
	b.EstimatedLapS = domain.Quality[float64]{}
	want := 400 / lapM * 210
	if got, ok := relativePhoto(t, c, 1, a, b)[1].RelativeS.Current(); !ok || math.Abs(got-want) > 1e-9 {
		t.Errorf("sin estimada del rival: %v, se esperaba %v", got, want)
	}
	// Sin ninguna estimada manda la mejor vuelta.
	a.EstimatedLapS = domain.Quality[float64]{}
	if got, ok := relativePhoto(t, c, 1, a, b)[1].RelativeS.Current(); !ok || math.Abs(got-400/lapM*231) > 1e-9 {
		t.Errorf("sin estimadas: %v", got)
	}
	a.BestLapS = domain.Quality[float64]{}
	if got := relativePhoto(t, c, 1, a, b)[1].RelativeS; got != (domain.Quality[float64]{}) {
		t.Errorf("sin referencia: %+v", got)
	}
}

// Carrera metro a metro entre dos coches con hasta dos vueltas de diferencia:
// las vueltas son las enteras que separan la carrera de lo que dice el
// relativo, y cambian de signo al intercambiar los papeles.
func TestRelativeLapsWholeRace(t *testing.T) {
	c := core.New(1)
	const mine = 10
	for _, lead := range []float64{-2, -1, 0, 1, 2} {
		for m := 0.0; m < lapM; m += 1 {
			for _, gap := range []float64{-600, -5, 5, 600} {
				progress := func(metres float64) domain.Car {
					car := lapCar(2, 210, math.Mod(metres, lapM))
					car.Laps = domain.Reliable(uint32(math.Floor(metres / lapM)))
					return car
				}
				at := mine*lapM + m
				a, b := progress(at), progress(at+lead*lapM+gap)
				a.ID = 1
				got := relativePhoto(t, c, 1, a, b)[1].RelativeLaps
				back := relativePhoto(t, c, 2, a, b)[0].RelativeLaps
				if want := int32(lead); got != domain.Estimated(want) || back != domain.Estimated(-want) {
					t.Fatalf("vuelta %+.0f, %+.0f m, a %.0f de meta: %+v y al revés %+v", lead, gap, m, got, back)
				}
			}
		}
	}
}
