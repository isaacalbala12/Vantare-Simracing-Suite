package livestrategy

import (
	"math"
	"testing"
	"time"

	"vantare/core/internal/domain"
	"vantare/core/internal/strategy"
)

const testLength = 900.0

// photo es el líder en la vuelta 4 de 10, a un tercio, con 9 vueltas de gasolina.
func photo() domain.Snapshot {
	f := domain.Fuel{LevelL: domain.Reliable(18.0), CapacityL: domain.Reliable(24.0)}
	for i := range 3 {
		f.History[i] = domain.FuelLap{Lap: uint32(i), Liters: 2, Ok: true}
	}
	return domain.Snapshot{Epoch: 1, State: domain.State{
		SourceState: domain.SourceStateLive,
		Session: domain.Session{Kind: domain.Reliable(domain.SessionKind{Tag: domain.SessionKindRace}), GamePhase: domain.PhaseGreen,
			TrackLengthM: domain.Reliable(testLength), LapsTotal: domain.Reliable(uint32(10)), LapsRemaining: domain.Estimated(uint32(7))},
		Player: &domain.Player{Car: 1, Fuel: f},
		Cars:   []domain.Car{testCar(1, 1, 3, 1.0/3, 90)},
	}}
}

func testCar(id domain.CarID, position, laps uint32, done, pace float64) domain.Car {
	return domain.Car{ID: id, Class: &domain.Class{Name: "LMP2"}, Position: domain.Reliable(position), Laps: domain.Reliable(laps), InPits: domain.Reliable(false),
		LapDistanceM: domain.Reliable(done * testLength), LastLapS: domain.Reliable(pace), BestLapS: domain.Reliable(pace)}
}

func timed(p *domain.Snapshot, clock float64) {
	p.State.Session.LapsTotal = domain.Quality[uint32]{}
	p.State.Session.RemainingS = domain.Reliable(clock)
}

func raceLaps(r *raceEnd, me *lapTrack, p *domain.Snapshot, now time.Duration) (int, string) {
	car := p.State.PlayerCar()
	if me.car != car.ID {
		me.car = car.ID
	}
	at, _ := me.observe(car, p.State.Session.TrackLengthM, now)
	return r.laps(&p.State, now, me, at)
}

func TestVueltasPorTiempoDelLider(t *testing.T) {
	for _, tc := range []struct {
		clock float64
		laps  int
	}{{59, 1}, {61, 2}, {149, 2}, {151, 3}} {
		p := photo()
		timed(&p, tc.clock)
		if got, reason := raceLaps(&raceEnd{}, &lapTrack{}, &p, 0); got != tc.laps || reason != "" {
			t.Fatalf("reloj %v: %d %q", tc.clock, got, reason)
		}
	}
	// Un reloj a cero que nunca se vio correr no es el final de la carrera.
	p := photo()
	timed(&p, 0)
	if _, reason := raceLaps(&raceEnd{}, &lapTrack{}, &p, 0); reason == "" {
		t.Fatal("reloj a cero sin haber corrido")
	}
}

func TestVueltasDelDoblado(t *testing.T) {
	r, me := raceEnd{}, lapTrack{}
	p := photo()
	p.State.Player.Car = 2
	p.State.Cars = []domain.Car{testCar(1, 1, 20, .5, 90), testCar(2, 2, 15, .5, 120)}
	timed(&p, 600)
	// El líder acaba como tarde en 600 + 94,5 + 90 s por si para: 6,54 vueltas mías.
	if got, reason := raceLaps(&r, &me, &p, 0); got != 8 || reason != "" {
		t.Fatalf("%d %q", got, reason)
	}
	// Quien va en la vuelta del líder no da más que él.
	same := p
	same.State.Cars = []domain.Car{testCar(1, 1, 20, .5, 90), testCar(2, 2, 20, .4, 90)}
	if got, _ := raceLaps(&raceEnd{}, &lapTrack{}, &same, 0); got != 8 {
		t.Fatalf("misma vuelta: %d", got)
	}
	// Salvo que vaya más rápido y lo releve antes del final.
	same.State.Cars[0].BestLapS, same.State.Cars[0].LastLapS = domain.Reliable(100.0), domain.Reliable(100.0)
	timed(&same, 880)
	if got, _ := raceLaps(&raceEnd{}, &lapTrack{}, &same, 0); got != 11 {
		t.Fatalf("relevo: %d", got)
	}
	// Sin líder a la vista sigue lo calculado; a reloj cero no crece.
	p.State.Cars[0].Position = domain.Quality[uint32]{}
	if got, reason := raceLaps(&r, &me, &p, time.Second/10); got != 8 || reason != "" {
		t.Fatalf("sin líder: %d %q", got, reason)
	}
	p.State.Cars[0] = testCar(1, 1, 30, .5, 90)
	p.State.Cars[1].Laps.Value = 22 // por ritmo aún cabrían dos
	timed(&p, 0)
	if got, _ := raceLaps(&r, &me, &p, time.Second/5); got != 1 {
		t.Fatalf("a reloj cero: %d", got)
	}
}

// Con el reloj a cero, al doblado le cabe otra vuelta hasta que cruce el líder.
func TestVueltaDeMasHastaQueCruceElLider(t *testing.T) {
	r, me, p := raceEnd{}, lapTrack{}, photo()
	p.State.Player.Car = 2
	p.State.Cars = []domain.Car{testCar(1, 1, 20, .5, 90), testCar(2, 2, 15, .5, 100)}
	for i, tc := range []struct {
		clock        float64
		laps, leader uint32
		done, leadAt float64
		seen         bool
		extra        float64
	}{
		{10, 15, 20, .3, .5, true, 0}, // tres vueltas, contando esta
		{0, 15, 20, .7, .5, true, 0},
		{0, 16, 20, .3, .5, true, 0},
		{0, 16, 20, .7, .5, true, 1},  // el líder sigue parado: ya le caben tres más
		{0, 16, 20, .7, .5, false, 1}, // sin verlo, por si acaso
		{0, 16, 21, .75, .2, true, 0}, // ha cruzado: esta es la última
		{0, 16, 21, .8, .5, false, 0}, // y ya no importa dónde esté
	} {
		timed(&p, tc.clock)
		p.State.Cars[0] = testCar(1, 1, tc.leader, tc.leadAt, 90)
		if !tc.seen {
			p.State.Cars[0].Position = domain.Quality[uint32]{}
		}
		p.State.Cars[1] = testCar(2, 2, tc.laps, tc.done, 100)
		raceLaps(&r, &me, &p, time.Duration(i)*14*time.Second)
		if max(0, r.extra) != tc.extra {
			t.Fatalf("paso %d: %+v", i, r)
		}
	}
}

func TestPosicionJuntoAMeta(t *testing.T) {
	length := domain.Reliable(testLength)
	track := lapTrack{car: 1}
	at := time.Duration(0)
	see := func(laps uint32, done float64) (position, bool) {
		at += time.Second
		c := testCar(1, 1, laps, done, 90)
		return track.observe(&c, length, at)
	}
	if _, ok := see(5, .95); ok {
		t.Fatal("visto por primera vez junto a meta, el contador no vale")
	}
	for _, tc := range []struct {
		laps uint32
		done float64
		want uint32
	}{{5, .80, 5}, {6, .90, 5}, {6, .98, 5}, {5, 1.01, 6}, {5, .03, 6}, {6, .10, 6}, {6, .20, 6}, {7, -.02 + 1, 0}} {
		if tc.want == 0 { // salto imposible: del 20 % al 98 %
			if got, ok := see(tc.laps, tc.done); ok {
				t.Fatalf("tras un salto: %+v", got)
			}
			continue
		}
		if got, ok := see(tc.laps, tc.done); !ok || got.laps != tc.want {
			t.Fatalf("contador %d al %.2f: %+v %v, se esperaba %d", tc.laps, tc.done, got, ok, tc.want)
		}
	}
}

func TestConsejoSinDatos(t *testing.T) {
	class := func(name string, energy domain.Quality[float64]) func(*domain.Snapshot) {
		return func(p *domain.Snapshot) { p.State.Cars[0].Class.Name, p.State.Player.Fuel.Energy = name, energy }
	}
	for _, tc := range []struct {
		name   string
		now    time.Duration
		edit   func(*domain.Snapshot)
		reason string
	}{
		{"foto", domain.StallLimit, func(*domain.Snapshot) {}, "sin datos recientes"},
		{"energía de un GT3", 0, class("LMGT3", domain.Quality[float64]{}), "falta nivel de energía virtual"},
		{"energía que no baja", 0, class("GT3", domain.Reliable(1.0)), "falta consumo de energía virtual"},
		{"clase que no se conoce", 0, class("Class-001", domain.Reliable(1.0)), "no se sabe si este coche usa energía virtual"},
		{"sin clase", 0, func(p *domain.Snapshot) { p.State.Cars[0].Class = nil }, "no se sabe si este coche usa energía virtual"},
		{"combustible", 0, func(p *domain.Snapshot) { p.State.Player.Fuel.LevelL = domain.Stale(18.0) }, "falta nivel o capacidad de combustible"},
		{"más nivel que depósito", 0, func(p *domain.Snapshot) { p.State.Player.Fuel.LevelL.Value = 25 }, "falta nivel o capacidad de combustible"},
		{"una vuelta", 0, func(p *domain.Snapshot) {
			p.State.Player.Fuel.History = [10]domain.FuelLap{{Lap: 1, Liters: 2, Ok: true}}
			p.State.Player.Fuel.LevelL.Value = 24
		}, "faltan vueltas limpias para confirmar que llegas"},
		{"dos vueltas y margen justo", 0, func(p *domain.Snapshot) {
			p.State.Player.Fuel.History[2].Ok = false
			p.State.Player.Fuel.LevelL.Value = 16.5
		}, "faltan vueltas limpias para confirmar que llegas"},
		{"boxes", 0, func(p *domain.Snapshot) { p.State.Cars[0].InPits = domain.Reliable(true) }, "parada en curso: esperando la salida de boxes"},
		{"formación", 0, func(p *domain.Snapshot) { p.State.Session.GamePhase = 3 }, "carrera fuera de fase verde"},
		{"garaje", 0, func(p *domain.Snapshot) { p.State.DrivingSituation = domain.DrivingSituationGarage }, "piloto fuera de pista"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := photo()
			tc.edit(&p)
			if a := New(Config{}).Update(&p, tc.now); a.Action != Waiting || a.Held != "" || a.Current(tc.now) || a.Reason != tc.reason {
				t.Fatalf("%+v", a)
			}
		})
	}
}

// Si falta la energía, se calla mientras la gasolina alcance; si no, lo dice sin
// parpadear y sin dar una ventana. Un consejo reciente con energía manda si ya
// decía que no.
func TestSoloGasolina(t *testing.T) {
	p, e := photo(), New(Config{})
	p.State.Cars[0].Class.Name = "GT3"
	see := func(level float64) Advice {
		p.State.Player.Fuel.LevelL.Value = level
		return e.Update(&p, 0)
	}
	for i, tc := range []struct {
		level float64
		want  Action
	}{{18, Waiting}, {10, Stop}, {14.9, Stop}, {18, Waiting}} { // con 14,9 L sobran dos décimas
		if a := see(tc.level); a.Action != tc.want || a.Held != "" || a.Reason != reasonNoEnergy || a.MarginLaps > 0 || a.LastStopLap > 0 {
			t.Fatalf("paso %d: %+v", i, a)
		}
	}
	yellow(&p)
	if a := see(12); a.Action != Waiting { // tras el coche de seguridad aún podría llegar
		t.Fatalf("%+v", a)
	}
	p.State.Session.GamePhase = domain.PhaseGreen
	p.State.Player.Fuel.Energy, p.State.Player.Fuel.EnergyPerLap = domain.Reliable(.9), domain.Estimated(.1)
	if a := see(18); a.Action != Waiting || a.Shown() == Finish && a.Reason == "" {
		t.Fatalf("%+v", a)
	}
	p.State.Player.Fuel.Energy = domain.Reliable(.3)
	if a := see(18); a.Action != Stop || a.LastStopLap == 0 {
		t.Fatalf("%+v", a)
	}
	p.State.Player.Fuel.Energy = domain.Stale(.3)
	if a := see(10); a.Held != Stop || a.LastStopLap == 0 {
		t.Fatalf("%+v", a)
	}
}

// LMU no da el estado de la sesión, solo su fase: así llega la foto de verdad.
func TestConsejoVigente(t *testing.T) {
	p := photo()
	e := New(Config{})
	a := e.Update(&p, 0)
	if a.Action != Finish || a.Confidence != Probable || a.Version != Version || !a.Current(0) || a.Current(domain.StallLimit) || a.RaceLaps != 7 {
		t.Fatalf("%+v", a)
	}
	two := photo()
	two.State.Player.Fuel.History[2].Ok = false
	if a = New(Config{}).Update(&two, 0); a.Action != Finish || a.Confidence != Indicative {
		t.Fatalf("con dos vueltas y de sobra: %+v", a)
	}
	p.State.Player.Fuel.LevelL.Value = 10
	if a = e.Update(&p, time.Millisecond); a.Action != Stop {
		t.Fatalf("el peligro se publica en la foto actual: %+v", a)
	}
}

func TestConfirmacionAsimetrica(t *testing.T) {
	p := photo()
	e := New(Config{})
	total := uint32(20)
	p.State.Session.LapsTotal.Value = total
	at := time.Duration(0)
	see := func(lap uint32, level float64) Advice {
		at += time.Minute
		p.State.Cars[0].Laps.Value, p.State.Player.Fuel.LevelL.Value, p.Origin.ReceivedAt = lap, level, at
		return e.Update(&p, at)
	}
	if a := see(10, 10); a.Action != Stop {
		t.Fatalf("%+v", a)
	}
	for lap := uint32(11); lap <= 14; lap++ {
		a := see(lap, 24)
		if (a.Action == Finish) != (lap == 14) || a.Shown() == "" || (lap < 14 && a.Held != Stop) {
			t.Fatalf("vuelta %d: %+v", lap, a)
		}
	}
	if a := see(15, 5); a.Action != Stop {
		t.Fatalf("%+v", a)
	}
	for lap := uint32(16); lap <= 19; lap++ { // llega, pero por los pelos
		if a := see(lap, 2*float64(total-lap)+float64(.6)); a.Held != Stop || a.MarginLaps > 0 {
			t.Fatalf("vuelta %d: %+v", lap, a)
		}
	}
	e = New(Config{})
	see(15, 5)
	see(16, 24)
	see(17, 1) // recae: vuelve a contar desde cero
	if a := see(19, 24); a.Action != Waiting {
		t.Fatalf("%+v", a)
	}
}

// Ganar margen cuenta desde cero si a mitad se pierde, aunque no llegue a faltar.
func TestConfirmacionInterrumpida(t *testing.T) {
	p, e := photo(), New(Config{})
	see := func(lap uint32, spare float64) Advice {
		p.State.Cars[0].Laps.Value = lap
		p.State.Player.Fuel.LevelL.Value = 2 * (float64(20-lap) + spare)
		return e.Update(&p, 0)
	}
	p.State.Session.LapsTotal.Value, p.State.Player.Fuel.CapacityL.Value = 20, 50
	see(8, -2)
	for lap, spare := range []float64{1, 1, .35, 1, 1, 1, 1} { // con 0,35 quedan menos de 0,3 sobre la reserva
		if a := see(uint32(9+lap), spare); (a.Action == Finish) != (lap == 6) || a.Shown() == "" {
			t.Fatalf("vuelta %d: %+v", 9+lap, a)
		}
	}
}

// Otra época del núcleo es otra carrera: no se hereda el «no llegas».
func TestOtraEpocaEmpiezaDeCero(t *testing.T) {
	p, e := photo(), New(Config{})
	p.State.Player.Fuel.LevelL.Value = 8
	if a := e.Update(&p, 0); a.Action != Stop {
		t.Fatalf("%+v", a)
	}
	p.State.Player.Fuel.LevelL.Value = 18
	if a := e.Update(&p, 0); a.Action != Waiting || a.Held != Stop {
		t.Fatalf("%+v", a)
	}
	p.Epoch++
	if a := e.Update(&p, 0); a.Action != Finish {
		t.Fatalf("%+v", a)
	}
}

func TestVentanaReservaYAhorro(t *testing.T) {
	at := position{laps: 30}
	f := tank{level: 14.3, capacity: 26, rate: 2, count: 10, used: -1, at: at}
	v := tank{level: .62, capacity: 1, rate: .1, count: 10, used: -1, at: at, reserve: Reserve{Laps: 1}}
	a := plan(13, 30, f, v, &window{})
	// 7 vueltas hasta parar en la 36: 0,7 + 1 de reserva + margen y colchón.
	if a.Action != Stop || a.FirstStopLap != 35 || a.LastStopLap != 36 || a.MinimumStops != 1 || a.Alert != AlertShort ||
		math.Abs(a.Energy.Add-.805) > 1e-8 || a.SavingPerLap != 0 ||
		a.Reason != "limita la energía virtual" {
		t.Fatalf("%+v", a)
	}
	a = plan(28, 30, f, v, &window{})
	if a.MinimumStops != 3 || a.LastStopLap != 36 || math.Abs(a.Energy.Add-.98) > 1e-8 {
		t.Fatalf("%+v", a)
	}
	if a := plan(6, 30, tank{level: .5, capacity: 10, rate: 2, count: 10, used: -1, at: at}, tank{}, &window{}); a.LastStopLap != 0 || a.MinimumStops != -1 {
		t.Fatalf("%+v", a)
	}
	// Sin energía, la ventana no avanza con el coche; y un depósito para 13
	// vueltas justas no promete 13.
	full := tank{level: 14.3, capacity: 26, rate: 2, count: 10, used: -1, at: at}
	a = plan(13, 30, full, tank{}, &window{})
	full.level, full.at.laps = 10.3, 32
	if b := plan(11, 32, full, tank{}, &window{}); a.FirstStopLap != 31 || b.FirstStopLap != 31 || full.reach(50, 1).full != 12 {
		t.Fatalf("%+v, antes %+v", b, a)
	}
	// Le llega para acabar, pero no para la reserva: parar en la última no vale.
	if a := plan(6, 30, tank{level: 13, capacity: 26, rate: 2, count: 10, used: -1, at: at, reserve: Reserve{Laps: 1}}, tank{}, &window{}); a.Action != Stop || a.LastStopLap != 35 {
		t.Fatalf("%+v", a)
	}
	// Al tope de lo que alguien ahorra de verdad, el ahorro se dice; más, no.
	for level, want := range map[float64]float64{18.9: .07, 18.0: .11, 17.7: 0} {
		if a := plan(10, 30, tank{level: level, capacity: 26, rate: 2, count: 10, used: -1, at: at}, tank{}, &window{}); a.Action != Stop || math.Abs(a.SavingPerLap-want) > .01 || (want == 0) != (a.SavingPerLap == 0) || a.SavingPerLap > maxSaving {
			t.Fatalf("con %.1f L: %+v", level, a)
		}
	}
	for laps, alert := range map[float64]Alert{1.5: AlertNow, 2.5: AlertSoon, 3.5: AlertShort} {
		if a := plan(12, 30, tank{level: laps * 2, capacity: 26, rate: 2, count: 10, used: -1, at: at}, tank{}, &window{}); a.Alert != alert {
			t.Fatalf("%.1f vueltas: %+v", laps, a)
		}
	}
	hub := strategy.ReserveStatus{Fuel: strategy.ResourceReserveStatus{Active: true, Kind: "laps", RequestedLaps: 1.5},
		VirtualEnergy: strategy.ResourceReserveStatus{Active: true, Kind: "amount", RequiredAmount: 12}}
	if c := (Config{}).WithHubReserve(hub); c.Fuel.Laps != 1.5 || c.Energy.Amount != .12 {
		t.Fatalf("%+v", c)
	}
}

// Con la vuelta sin medir desde meta se cuenta por la distancia, con margen; y
// quien va gastando de más no gana vueltas por ello.
func TestGastoDeLaVueltaEnCurso(t *testing.T) {
	for _, tc := range []struct{ used, done, want float64 }{{-1, .5, 1.1}, {.6, .3, 1.4}, {1.9, .5, .8}, {2.2, .97, 0}} {
		f := tank{rate: 2, used: tc.used, at: position{done: tc.done, measured: true}}
		if got := f.first(1); math.Abs(got-tc.want) > 1e-9 {
			t.Errorf("gastado %.1f al %.2f: quedan %.2f, se esperaba %.2f", tc.used, tc.done, got, tc.want)
		}
	}
}

func TestDudaDelConsumo(t *testing.T) {
	var s samples
	for i := range 12 {
		s.add(2 + .1*float64(i%2)) // ±2,4 %
	}
	mean, sigma := s.typical()
	if math.Abs(mean-2.05) > 1e-9 || math.Abs(sigma-.05) > 1e-9 {
		t.Fatal(mean, sigma)
	}
	for range 5 { // cambia de ritmo: no se diluye en la media larga
		s.add(2.6)
	}
	if mean, _ = s.typical(); mean < 2.35 {
		t.Fatal(mean)
	}
	f := tank{level: 21, capacity: 40, rate: 2, sigma: .06, count: 10, used: -1}
	if r := f.reach(100, 1); r.current != 9 || f.needed(10, 1) <= 20 {
		t.Fatalf("la duda tiene que quitar una vuelta: %+v", r)
	}
}

func TestMedidorDeVueltas(t *testing.T) {
	var m lapMeter
	see := func(laps uint32, done, level float64, pits bool) {
		m.observe(position{laps: laps, done: done, measured: true}, level, true, pits, .005)
	}
	see(10, .5, .9, false)
	see(11, .1, .8, false) // la primera, sin ver su principio
	see(11, .5, .75, false)
	see(11, .9, .92, true) // carga
	see(12, .1, .9, false)
	if m.count != 0 {
		t.Fatal(m)
	}
	see(12, .95, .815, false)
	see(13, .05, .805, false) // el cruce, repartido: 0,81
	see(13, .95, .715, false)
	see(14, .05, .705, false)
	if m.count != 2 || math.Abs(m.history[0]-.1) > 1e-8 || math.Abs(m.used()-.005) > 1e-8 {
		t.Fatal(m)
	}
	see(14, .5, .66, true) // pasa por boxes sin cargar
	see(14, .95, .61, false)
	see(15, .05, .6, false)
	see(15, .5, .70, false) // o el nivel sube fuera de ellos
	see(15, .95, .51, false)
	see(16, .05, .5, false)
	see(16, .8, .43, false) // o el cruce cae en un hueco largo
	see(17, .2, .39, false)
	if m.count != 2 {
		t.Fatal(m)
	}
	m.interrupt()
	see(18, .1, .3, false)
	if m.count != 2 || m.used() != -1 {
		t.Fatal(m)
	}
}

func TestLoQuePercibeElPiloto(t *testing.T) {
	stop := Advice{Action: Stop, Alert: AlertShort, FirstStopLap: 10, LastStopLap: 20, MarginLaps: -3}
	var w Watcher
	for i, tc := range []struct {
		edit func(*Advice)
		want Change
	}{
		{func(*Advice) {}, ChangeVisible},
		{func(a *Advice) { a.MarginLaps, a.Fuel.Add, a.RaceLaps, a.LastStopLap = -2, 4, 12, 21 }, 0},
		{func(a *Advice) { a.LastStopLap = 22 }, ChangeWindow}, // suma desde lo último que supo
		{func(a *Advice) { a.Alert = AlertSoon }, ChangeAlert},
		{func(a *Advice) { a.Alert = AlertNow }, ChangeNow},
		{func(a *Advice) { a.Action, a.Held = Waiting, Stop }, 0},
		{func(a *Advice) { a.Action, a.Held = Finish, "" }, ChangeAction},
		{func(a *Advice) { a.Action = Waiting }, ChangeVisible},
	} {
		tc.edit(&stop)
		if got := w.See(stop); got != tc.want {
			t.Fatalf("paso %d: %b, se esperaba %b", i, got, tc.want)
		}
	}
}

func BenchmarkUpdate(b *testing.B) {
	p := photo()
	p.State.Player.Fuel.LevelL.Value = 8
	e := New(Config{})
	b.ReportAllocs()
	for range b.N {
		e.Update(&p, 0)
	}
}

func TestRitmoCreible(t *testing.T) {
	q := domain.Reliable[float64]
	for _, tc := range []struct {
		name               string
		best, last, native domain.Quality[float64]
		fast, slow         float64
	}{
		{"normal", q(100), q(103), q(101), 100, 106.05},
		{"vuelta con boxes", q(100), q(160), q(101), 100, 106.05},
		{"vuelta de garaje", domain.Quality[float64]{}, q(25), q(100), 100, 105},
		{"solo una vuelta lenta", domain.Quality[float64]{}, q(150), q(100), 100, 105},
		{"previsión absurda", q(100), q(100), q(60), 100, 105},
		{"sin vueltas", domain.Quality[float64]{}, domain.Quality[float64]{}, q(100), 100, 105},
	} {
		var track lapTrack
		track.pace(&domain.Car{BestLapS: tc.best, LastLapS: tc.last, EstimatedLapS: tc.native})
		if math.Abs(track.fast-tc.fast) > 1e-9 || math.Abs(track.slow-tc.slow) > 1e-9 {
			t.Errorf("%s: %.2f y %.2f, se esperaba %.2f y %.2f", tc.name, track.fast, track.slow, tc.fast, tc.slow)
		}
		track.pace(&domain.Car{})
		if track.fast != tc.fast {
			t.Errorf("%s: se olvida al dejar de llegar", tc.name)
		}
	}
	c := testCar(1, 1, 3, .5, 90)
	c.TrackTimeS, c.EstimatedLapS = q(54), q(90)
	track := lapTrack{car: 1}
	if at, _ := track.observe(&c, q(testLength), 0); at.phase != .6 || at.done != .5 {
		t.Errorf("a media vuelta, seis décimas de su tiempo: %+v", at)
	}
}

// Lo malo entra en el acto; lo bueno, sostenido y con lo peor visto entretanto.
func TestMejoraSostenida(t *testing.T) {
	var s steady
	for i, tc := range []struct {
		value int64
		lap   uint32
		want  int64
	}{{10, 1, 10}, {12, 1, 12}, {9, 1, 12}, {11, 2, 12}, {8, 3, 12}, {8, 4, 11}, {8, 4, 11}, {11, 5, 11}, {8, 6, 11}, {8, 8, 11}, {8, 9, 8}, {9, 9, 9}} {
		if got := s.set(tc.value, tc.lap, 3, higher); got != tc.want {
			t.Fatalf("paso %d: %d, se esperaba %d", i, got, tc.want)
		}
	}
	// Las vueltas de carrera no bajan dentro de la misma vuelta.
	r, me, p := raceEnd{}, lapTrack{}, photo()
	for _, tc := range []struct {
		clock float64
		laps  uint32
		want  int
	}{{610, 3, 8}, {500, 3, 8}, {500, 4, 6}} {
		timed(&p, tc.clock)
		p.State.Cars[0].Laps.Value = tc.laps
		if got, _ := raceLaps(&r, &me, &p, 0); got != tc.want {
			t.Fatalf("reloj %.0f en la %d: %d, se esperaba %d", tc.clock, tc.laps, got, tc.want)
		}
	}
	// La última vuelta de la ventana y las paradas, tampoco.
	at := position{laps: 30}
	f := tank{level: 14.3, capacity: 26, rate: 2, count: 10, used: -1, at: at}
	w := window{}
	for _, tc := range []struct {
		race        int
		level       float64
		w           *window
		last, stops int
	}{{27, 14.3, &w, 37, 2}, {19, 14.3, &w, 37, 2}, {19, 14.3, &window{}, 37, 1}, {27, 18.4, &w, 37, 2}, {27, 18.4, &window{}, 39, 2}} {
		f.level = tc.level
		if a := plan(tc.race, 30, f, tank{}, tc.w); a.LastStopLap != uint64(tc.last) || a.MinimumStops != tc.stops {
			t.Fatalf("%+v: %+v", tc, a)
		}
	}
}

func TestVueltasQueQuedanComoPoco(t *testing.T) {
	r, me, p := raceEnd{}, lapTrack{slow: 100}, photo()
	if got := r.least(&p.State, 10, &me, 2); got != 4 { // un doblado da menos que el líder
		t.Fatal(got)
	}
	r.timed = true
	timed(&p, 1000)
	if got := r.least(&p.State, 10, &me, 2); got != 5 {
		t.Fatal(got)
	}
}

// La primera vuelta de la ventana no baila; por tiempo, corregir un «no
// llegas» pide más de una vuelta, la que aún puede moverse el final.
func TestVentanaQuietaYMargenPorTiempo(t *testing.T) {
	p, e := photo(), New(Config{})
	p.State.Session.LapsTotal.Value = 14
	p.State.Player.Fuel.LevelL.Value, p.State.Player.Fuel.CapacityL.Value = 10, 26
	a := e.Update(&p, 0)
	p.State.Session.LapsTotal.Value = 16
	if b := e.Update(&p, 0); a.FirstStopLap <= 1 || b.FirstStopLap != a.FirstStopLap {
		t.Fatalf("%+v, antes %+v", b, a)
	}
	p.State.Session.LapsTotal.Value = 18
	if b := e.Update(&p, 0); b.FirstStopLap <= a.FirstStopLap+3 {
		t.Fatalf("%+v, antes %+v", b, a)
	}

	e = New(Config{})
	for lap := uint32(3); lap < 9; lap++ {
		timed(&p, 90*float64(12-lap)) // acaba siempre al completar la 13
		p.State.Cars[0].Laps.Value = lap
		p.State.Player.Fuel.LevelL.Value = 2*float64(13-lap) + 1.4 // y sobran 0,7
		if lap == 3 {
			p.State.Player.Fuel.LevelL.Value = 10
		}
		if a = e.Update(&p, 0); a.Shown() != Stop || (lap > 5 && (a.Action != Waiting || a.MarginLaps > 0)) {
			t.Fatalf("vuelta %d: %+v", lap, a)
		}
	}
}
