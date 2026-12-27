package core_test

import (
	"math"
	"testing"

	"vantare/core/internal/core"
	"vantare/core/internal/domain"
)

// lapDrive publica un coche sin mLapStartET a 5 Hz, con la distancia que le
// corresponde en cada instante a una velocidad que varía.
type lapDrive struct {
	t       *testing.T
	c       *core.Core
	session domain.SessionID
	id      domain.CarID
	clock   float64
	metres  float64 // desde la salida
	last    float64 // tiempo oficial de la vuelta anterior
	paused  bool
	counter float64 // vueltas que el contador no suma
}

const lapLen = 4000.0

func (d *lapDrive) photo() domain.Quality[float64] {
	d.t.Helper()
	car := domain.Car{ID: d.id, Laps: domain.Reliable(uint32(max(0, math.Floor(d.metres/lapLen)-d.counter))),
		LapDistanceM: domain.Reliable(math.Mod(d.metres, lapLen)), InPits: domain.Reliable(false)}
	if d.last > 0 {
		car.LastLapS = domain.Reliable(d.last)
	}
	o := &domain.Observation{State: domain.State{SourceState: domain.SourceStateLive, Cars: []domain.Car{car},
		Session: domain.Session{ID: d.session, ElapsedS: domain.Reliable(d.clock), TrackLengthM: domain.Reliable(lapLen)}}}
	if d.paused {
		o.State.SourceState = domain.SourceStatePaused
	}
	if err := d.c.Observe(o); err != nil {
		d.t.Fatal(err)
	}
	return latest(d.c).State.Cars[0].LapElapsedS
}

// run avanza seconds a la velocidad dada y devuelve el último tiempo.
func (d *lapDrive) run(seconds, speed float64) (got domain.Quality[float64]) {
	for range int(math.Round(seconds / 0.2)) {
		d.clock += 0.2
		d.metres += speed * 0.2
		got = d.photo()
	}
	return got
}

func newLapDrive(t *testing.T, metres float64) *lapDrive {
	d := &lapDrive{t: t, c: core.New(1), session: 1, id: 1, clock: 100, metres: metres}
	d.photo()
	return d
}

func wantElapsed(t *testing.T, got domain.Quality[float64], want float64, what string) {
	t.Helper()
	if got.Level != domain.QualityEstimated || math.Abs(got.Value-want) > 0.2 {
		t.Fatalf("%s: %+v, se esperaba estimado %.2f", what, got, want)
	}
}

func wantGap(t *testing.T, got domain.Quality[float64], what string) {
	t.Helper()
	if got != (domain.Quality[float64]{}) {
		t.Fatalf("%s: %+v, se esperaba hueco", what, got)
	}
}

func TestLapClockFromTheLineCrossing(t *testing.T) {
	// Entra a media vuelta, a 1013 m: nada hasta cruzar meta.
	d := newLapDrive(t, 1013)
	wantGap(t, d.run(30, 70), "a media vuelta")
	toLine := (lapLen - math.Mod(d.metres, lapLen)) / 70
	crossing := d.clock + toLine
	got := d.run(math.Ceil(toLine/0.2)*0.2+10, 70)
	if math.Abs(got.Value-(d.clock-crossing)) > 1e-6 {
		t.Fatalf("a velocidad constante la interpolación es exacta: %+v, verdad %v", got, d.clock-crossing)
	}
	// Parado: el reloj sigue.
	wantElapsed(t, d.run(60, 0), d.clock-crossing, "parado")
	// Pausa: el reloj no avanza y el tiempo tampoco; al volver, sigue.
	d.paused = true
	d.photo()
	d.paused = false
	wantElapsed(t, d.run(1, 70), d.clock-crossing, "tras la pausa")
	// El reloj salta hacia delante sin cambiar de vuelta: es el mismo tiempo.
	d.clock += 20
	wantElapsed(t, d.run(1, 70), d.clock-crossing, "salto del reloj en la vuelta")
	// Salta justo sobre un cruce: no se puede fechar.
	d.run((lapLen-math.Mod(d.metres, lapLen))/70-0.4, 70)
	d.clock += 20
	d.metres += 100
	wantGap(t, d.photo(), "cruce sin ver")
	d.run(60, 70)
	// El reloj retrocede sin sesión nueva.
	d.clock -= 3
	wantGap(t, d.run(1, 70), "reloj hacia atrás")
	d.run(60, 70)
	// Sesión nueva: nada de lo visto vale.
	d.session = 2
	wantGap(t, d.run(1, 70), "reinicio")
	d.run(60, 70)
	// Volver al garaje: salto imposible dentro de la vuelta.
	d.metres += 1500
	wantGap(t, d.photo(), "teletransporte")
	// El contador salta dos vueltas (repetición).
	d.run(60, 70)
	d.metres += 2 * lapLen
	wantGap(t, d.photo(), "contador que salta")
}

// Error máximo: acelerando fuerte sobre la meta y con muestras a 5 Hz.
func TestLapClockErrorStaysInsideTheSampleInterval(t *testing.T) {
	worst := 0.0
	for offset := range 100 {
		d := newLapDrive(t, lapLen-200-float64(offset)/5)
		speed, crossing := 40.0, 0.0
		for range 40 {
			before, v := d.metres, speed
			d.clock += 0.2
			d.metres += v*0.2 + 0.5*30*0.04
			speed += 30 * 0.2
			if before < lapLen && d.metres >= lapLen {
				dt := (math.Sqrt(v*v+2*30*(lapLen-before)) - v) / 30
				crossing = d.clock - 0.2 + dt
			}
			if got := d.photo(); got.Level == domain.QualityEstimated {
				worst = max(worst, math.Abs(got.Value-(d.clock-crossing)))
			}
		}
		if crossing == 0 {
			t.Fatal("sin cruce")
		}
	}
	if worst == 0 || worst > 0.2 {
		t.Fatalf("error máximo %v s", worst)
	}
}

// El tiempo oficial de la vuelta anterior corrige el inicio dentro del
// intervalo del cruce, y se ignora si cae fuera.
func TestLapClockAgreesWithTheOfficialLapTime(t *testing.T) {
	for _, tc := range []struct{ error, shift float64 }{{0.03, 0.03}, {5, 0}} {
		d := newLapDrive(t, lapLen-101)
		first := d.clock + 101.0/80
		d.run(2, 80)
		lap := lapLen / 80
		second := first + lap
		d.run(lap, 80)
		before := d.run(1, 80).Value
		d.last = lap - tc.error // llega un poco después del cruce
		got := d.run(1, 80)
		if want := before + 1 + tc.shift; math.Abs(got.Value-want) > 1e-6 {
			t.Errorf("oficial desviado %v: %v, se esperaba %v (cruce real %v)", tc.error, got.Value, want, second)
		}
	}
}

// Con inicio de vuelta de la fuente, manda el suyo.
func TestLapClockNeverOverridesTheSource(t *testing.T) {
	d := newLapDrive(t, lapLen-101)
	d.run(5, 80)
	o := &domain.Observation{State: domain.State{SourceState: domain.SourceStateLive,
		Cars:    []domain.Car{{ID: 1, Laps: domain.Reliable(uint32(1)), LapDistanceM: domain.Reliable(320.0), LapElapsedS: domain.Reliable(9.5)}},
		Session: domain.Session{ID: 1, ElapsedS: domain.Reliable(d.clock + 0.2), TrackLengthM: domain.Reliable(lapLen)}}}
	if err := d.c.Observe(o); err != nil {
		t.Fatal(err)
	}
	if got := latest(d.c).State.Cars[0].LapElapsedS; got != domain.Reliable(9.5) {
		t.Fatalf("%+v", got)
	}
}

// El contador sube en una foto con el mismo reloj que la anterior: hueco en esa
// foto y se fecha en el siguiente refresco.
func TestLapClockCounterAheadOfTheClock(t *testing.T) {
	d := newLapDrive(t, lapLen-40)
	d.run(0.4, 80) // a 8 m de meta
	before := d.clock
	d.metres += 10
	wantGap(t, d.photo(), "mismo reloj")
	d.clock += 0.2
	d.metres += 16
	got := d.photo()
	wantElapsed(t, got, d.clock-(before+0.1), "siguiente refresco")
	wantElapsed(t, d.run(10, 80), d.clock-(before+0.1), "resto de la vuelta")
}

// El oficial llega varios refrescos después y retrasa el inicio todo lo que el
// intervalo del cruce permite: el tiempo en pantalla no retrocede más que él.
func TestLapClockLateOfficialTimeDoesNotJumpBack(t *testing.T) {
	const interval = 0.8
	d := newLapDrive(t, lapLen-160)
	d.run(1.6, 80) // a 32 m de meta
	d.clock, d.metres = d.clock+interval, d.metres+80*interval
	d.photo()
	cross := d.clock - interval/2
	d.run(lapLen/80-interval, 80)
	d.run((lapLen-math.Mod(d.metres, lapLen))/80-0.4, 80)
	d.clock, d.metres = d.clock+interval, d.metres+80*interval
	d.photo()
	previous := d.run(2, 80).Value // diez refrescos ya publicados
	d.last = d.clock - 2 - interval + 0.01 - cross
	for range 5 {
		got := d.run(0.2, 80).Value
		if got < previous-interval {
			t.Fatalf("de %v a %v", previous, got)
		}
		previous = got
	}
}
