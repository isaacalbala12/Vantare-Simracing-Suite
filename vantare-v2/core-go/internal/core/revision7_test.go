package core_test

// Revisión 7: imágenes reales de LMU alteradas en los casos que las grabaciones
// congeladas no cubren. Cada prueba falla con el código revisado.

import (
	"encoding/binary"
	"encoding/json"
	"io"
	"math"
	"testing"
	"time"

	"vantare/core/internal/core"
	"vantare/core/internal/domain"
	"vantare/core/internal/lmu"
)

const (
	rev7Scoring   = 2192
	rev7Row       = 584
	rev7Telemetry = 128468
	rev7TeleRow   = 1888
	rev7Player    = 42 // fila del jugador en lmu-1.4.2.0-track-fixture.bin
	rev7Length    = 13623.9677734375
)

// rev7Race es una imagen real que se altera entre fotos. Todos los eventos
// comparten el búfer; solo cambia el instante.
type rev7Race struct {
	t       *testing.T
	b       []byte
	replay  *lmu.Replay
	c       *core.Core
	at      time.Duration
	step    time.Duration
	clock   float64
	advance float64
}

func (r *rev7Race) f64(at int, v float64) {
	binary.LittleEndian.PutUint64(r.b[at:], math.Float64bits(v))
}
func (r *rev7Race) i32(at int, v int32) { binary.LittleEndian.PutUint32(r.b[at:], uint32(v)) }

func newRev7Race(t *testing.T, photos int, step time.Duration, extra ...lmu.ReplayEvent) *rev7Race {
	t.Helper()
	r := &rev7Race{t: t, b: read(t, testdata+"lmu-1.4.2.0-track-fixture.bin"), c: core.New(1), step: step, advance: step.Seconds(), clock: 5000}
	if row := rev7Scoring + rev7Player*rev7Row; r.b[row+196] != 1 {
		t.Fatal("el jugador no está donde se esperaba")
	}
	r.i32(1696, 10) // carrera
	r.f64(1708, 40000)
	events := extra
	for i := range photos {
		events = append(events, lmu.ReplayEvent{Kind: lmu.ReplayEventShm, At: time.Duration(i) * step, Frame: r.b})
	}
	r.replay = lmu.NewReplay("1.4.2.0", events)
	return r
}

// car pone un coche en pista. into es mTimeIntoLap: en las capturas reales de
// 47 y 43 coches depende solo de la posición y es la misma escala para todos.
func (r *rev7Race) car(index int, laps uint16, distance, into, best float64) {
	row := rev7Scoring + index*rev7Row
	binary.LittleEndian.PutUint16(r.b[row+100:], laps)
	r.f64(row+104, distance)
	r.f64(row+464, into)
	r.f64(row+144, best)
	r.b[row+198] = 0
}

// player escribe además la telemetría: reloj y combustible.
func (r *rev7Race) player(laps uint16, distance, into, best, fuel float64) {
	r.car(rev7Player, laps, distance, into, best)
	id := binary.LittleEndian.Uint32(r.b[rev7Scoring+rev7Player*rev7Row:])
	for i := range 104 {
		tele := rev7Telemetry + i*rev7TeleRow
		if binary.LittleEndian.Uint32(r.b[tele:]) == id {
			r.f64(tele+12, r.clock)
			r.f64(tele+524, fuel)
			r.f64(tele+608, 100)
			return
		}
	}
	r.t.Fatal("sin telemetría del jugador")
}

func (r *rev7Race) photo() *domain.Snapshot {
	r.t.Helper()
	r.f64(1700, r.clock)
	if err := r.c.Step(r.replay, r.at); err != nil {
		r.t.Fatal(err)
	}
	r.at += r.step
	r.clock += r.advance
	return latest(r.c)
}

func rev7Car(s *domain.Snapshot, index int) *domain.Car { return &s.State.Cars[index] }

// El jugador está a 200 m de meta y un rival la acaba de pasar: 547 m por
// delante, unos 8 s. mTimeIntoLap da la vuelta con mEstimatedLapTime (210,41 s
// en la captura), pero la resta se envuelve con la mejor vuelta del jugador.
func TestRevision7RelativeAcrossTheFinishLine(t *testing.T) {
	r := newRev7Race(t, 1, 200*time.Millisecond)
	const estimate, best = 210.41, 240.68 // 211,57 y 240,68 en la captura de 47 coches
	r.player(5, rev7Length-200, estimate-3.1, best, 50)
	r.car(2, 6, 347, 5.23, best) // fila real: 347 m, 5,23 s
	s := r.photo()
	got, ok := rev7Car(s, 2).RelativeS.Current()
	if want := 5.23 + 3.1; !ok || math.Abs(got-want) > 1 {
		t.Fatalf("rival a 547 m por delante: relativo %+.1f s (ok=%v), se esperaba %+.1f s", got, ok, want)
	}
}

// Rival a punto de ser doblado, 100 m por delante, y líder a punto de doblar al
// jugador, 100 m por detrás: ninguno de los dos pelea la posición.
func TestRevision7LapTrafficIsNotOnTheSameLap(t *testing.T) {
	r := newRev7Race(t, 1, 200*time.Millisecond)
	r.player(10, 5000, 80, 240, 50)
	r.car(2, 9, 5100, 81.6, 240)
	r.car(3, 11, 4900, 78.4, 240)
	s := r.photo()
	for _, tc := range []struct {
		index int
		want  int32
		what  string
	}{{2, -1, "coche con una vuelta menos justo delante"}, {3, 1, "coche con una vuelta más justo detrás"}} {
		if got := rev7Car(s, tc.index).RelativeLaps; got != domain.Estimated(tc.want) {
			t.Errorf("%s: vueltas %+v, se esperaba %+d", tc.what, got, tc.want)
		}
	}
}

// Entrar (o recuperar la telemetría) al 60 % de la vuelta: el gasto desde ahí se
// divide entre toda la distancia recorrida desde meta.
func TestRevision7ProjectionWhenJoiningMidLap(t *testing.T) {
	r := newRev7Race(t, 200, 200*time.Millisecond)
	const perLap = 6.0
	var projection domain.Quality[float64]
	for i := range 100 {
		fraction := 0.60 + 0.001*float64(i)
		r.player(5, fraction*rev7Length, fraction*210, 240, 50-perLap*(fraction-0.60))
		projection = r.photo().State.Player.Fuel.LapProjectionL
	}
	if v, ok := projection.Current(); ok && math.Abs(v-perLap) > 1 {
		t.Fatalf("consumo previsto %.2f L/vuelta con un gasto real de %.1f", v, perLap)
	}
}

// Dos vueltas tras el coche de seguridad entran en la media de tres sin marca:
// al volver a verde la autonomía sale inflada.
func TestRevision7FuelAverageIgnoresTheSafetyCar(t *testing.T) {
	r := newRev7Race(t, 1000, 200*time.Millisecond)
	fuel := 100.0
	var s *domain.Snapshot
	for lap := range uint16(9) {
		perLap := 6.0
		if lap == 6 || lap == 7 {
			perLap = 2.0
		}
		for i := range 20 {
			fraction := float64(i) / 20
			r.player(lap, fraction*rev7Length, fraction*210, 240, fuel-perLap*fraction)
			s = r.photo()
		}
		fuel -= perLap
	}
	level, _ := s.State.Player.Fuel.LevelL.Current()
	left, ok := s.State.Player.Fuel.LapsLeft.Current()
	if real := level / 6; !ok || left > real*1.15 {
		t.Fatalf("quedan %.1f L a 6 L/vuelta = %.1f vueltas; se enseñan %.1f", level, real, left)
	}
}

// 47 coches parados un minuto (grabación real): el reloj de sesión avanza y el
// «tiempo de la vuelta en curso», publicado como fiable, no.
func TestRevision7LapElapsedIsATime(t *testing.T) {
	replay := open(t, testdata+"rust-port/lmu47-high-rate-60s.tar.gz")
	defer replay.Close()
	c := core.New(1)
	var first *domain.Snapshot
	for {
		at, more := replay.NextRecordedAt()
		if !more {
			break
		}
		if err := c.Step(replay, at); err != nil && err != io.EOF {
			t.Fatal(err)
		}
		if s := latest(c); first == nil && s.State.Player != nil {
			first = s
		}
	}
	last := latest(c)
	session := last.State.Session.ElapsedS.Value - first.State.Session.ElapsedS.Value
	a, b := first.State.PlayerCar().LapElapsedS, last.State.PlayerCar().LapElapsedS
	if b.Level == domain.QualityReliable && math.Abs((b.Value-a.Value)-session) > 1 {
		t.Fatalf("pasan %.0f s en la misma vuelta y el tiempo de vuelta sigue en %.3f s, como fiable", session, b.Value)
	}
}

// El endpoint de clasificación deja de responder y el de sesión sigue avisando de
// amarilla general: la bandera vieja del coche arrastra a la nueva.
func TestRevision7StaleCarFlagDoesNotHideAFreshYellow(t *testing.T) {
	const standings, session = "/rest/watch/standings", "/rest/watch/sessionInfo"
	r := newRev7Race(t, 1, 200*time.Millisecond)
	row := r.b[rev7Scoring+rev7Player*rev7Row:]
	name := string(row[36 : 36+indexZero(row[36:100])])
	slot := int32(binary.LittleEndian.Uint32(row))
	events := []lmu.ReplayEvent{{Kind: lmu.ReplayEventEndpoint, Path: standings,
		Body: rev7JSON(t, []map[string]any{{"slotID": slot, "vehicleName": name, "carNumber": "7", "flag": "GREEN"}})}}
	for i := range 20 {
		at := time.Duration(i) * 200 * time.Millisecond
		events = append(events,
			lmu.ReplayEvent{Kind: lmu.ReplayEventEndpoint, Path: session, At: at, Started: at, Body: []byte(`{"session":"RACE1","yellowFlagState":4}`)},
			lmu.ReplayEvent{Kind: lmu.ReplayEventShm, At: at, Frame: r.b})
	}
	r.replay = lmu.NewReplay("1.4.2.0", events)
	for i := range 20 {
		r.clock += 0.2
		r.f64(1700, r.clock)
		r.player(3, 5000, 80, 240, 50)
		at := time.Duration(i) * 200 * time.Millisecond
		for range 3 {
			if next, more := r.replay.NextRecordedAt(); more && next <= at {
				if err := r.c.Step(r.replay, at); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	flags := latest(r.c).State.Flags
	yellow := false
	list, _ := flags.Current()
	for _, f := range list {
		yellow = yellow || f.Kind.Tag == domain.FlagKindYellow && f.Scope.Tag == domain.FlagScopeSession
	}
	if !yellow {
		t.Fatalf("amarilla general recién leída y no se da por actual: %+v", flags)
	}
}

// Tras una carrera de 24 h se reinicia la sesión en el mismo circuito: el reloj
// vuelve a 5 s y las vueltas a 0, pero sigue siendo la misma sesión.
func TestRevision7RestartAfterTwentyFourHours(t *testing.T) {
	r := newRev7Race(t, 4, 200*time.Millisecond)
	r.clock = 24*3600 + 90
	r.player(380, 5000, 80, 240, 50)
	before := r.photo().State.Session.ID
	r.clock = 5
	r.player(0, 100, 1.7, -1, 90)
	s := r.photo()
	if s.State.Session.ID == before {
		t.Fatalf("reloj de 86490 s a 5 s y vuelta 380 a 0: sigue la sesión %d", before)
	}
}

func indexZero(b []byte) int {
	for i, c := range b {
		if c == 0 {
			return i
		}
	}
	return len(b)
}

func rev7JSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// Al final de una vuelta igual a la mejor propia (240,68 s) y con la mejor del
// líder de clase en 236,68 s, el jugador pierde 4,0 s con él. El cálculo toma
// mTimeIntoLap (hasta 211,57 s en esa captura) como tiempo transcurrido.
func TestRevision7DeltaToTheClassLeader(t *testing.T) {
	r := newRev7Race(t, 1, 200*time.Millisecond)
	const estimate, best, leader = 211.57, 240.68, 236.68
	for i := range rev7Player + 1 {
		class := "LMP2"
		if i == 2 || i == rev7Player {
			class = "Hyper"
		}
		row := rev7Scoring + i*rev7Row
		copy(r.b[row+200:row+232], class+"\x00")
	}
	r.car(2, 5, 5000, 77.6, leader)
	r.player(5, rev7Length-1, estimate, best, 50)
	delta := r.photo().State.Player.DeltaLeaderS
	if v, ok := delta.Current(); ok && math.Abs(v-(best-leader)) > 0.3 {
		t.Fatalf("delta con el líder de clase %+.2f s, se esperaba %+.2f", v, best-leader)
	}
}
