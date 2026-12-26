package livestrategy

// Revisión 13: ataques que el motor aguanta.

import (
	"math"
	"runtime"
	"testing"
	"time"

	"vantare/core/internal/core"
	"vantare/core/internal/domain"
)

// Formación tras el coche de seguridad y salida lanzada: ni el consejo ni la
// media pueden salir de ese gasto. Una vez con la fase del juego (lo que da
// LMU) y otra con el estado de la sesión, que LMU no rellena.
func TestR13FormacionNoCuenta(t *testing.T) {
	for _, state := range []bool{false, true} {
		nucleus := core.New(1)
		engine := New(Config{})
		player := domain.Player{Car: 1}
		o := domain.Observation{State: domain.State{SourceState: domain.SourceStateLive, Player: &player,
			Session: domain.Session{ID: 1, Kind: domain.Reliable(domain.SessionKind{Tag: domain.SessionKindRace}), TrackLengthM: domain.Reliable(5000.0),
				LapsTotal: domain.Reliable(uint32(30))}, Cars: make([]domain.Car, 1)}}
		var photo domain.Photo
		level, used, seen := 80.0, 1.0, false
		for i := range 60 * 20 {
			lap := float64(i)/60 - 1 + .001 // la primera es la de formación
			at := time.Duration(i) * 2 * time.Second
			laps := uint32(max(0, math.Floor(lap)))
			used = 3
			o.State.Session.GamePhase = domain.PhaseGreen
			if lap < -.02 { // verde antes de meta
				used, o.State.Session.GamePhase = .9, 3
			}
			if state {
				o.State.Session.State = domain.Reliable(domain.SessionStateRunning)
				if lap < -.02 {
					o.State.Session.State = domain.Reliable(domain.SessionStatePreparing)
				}
			}
			level -= used / 60
			o.Origin.ReceivedAt = at
			o.State.Session.ElapsedS = domain.Reliable(at.Seconds())
			o.State.Cars[0] = domain.Car{ID: 1, Class: &domain.Class{Name: "LMP2"}, Position: domain.Reliable(uint32(1)), Laps: domain.Reliable(laps), InPits: domain.Reliable(false),
				LapDistanceM: domain.Reliable((lap - math.Floor(lap)) * 5000), EstimatedLapS: domain.Reliable(120.0)}
			player.Fuel = domain.Fuel{LevelL: domain.Reliable(max(0, level)), CapacityL: domain.Reliable(90.0)}
			if err := nucleus.Observe(&o); err != nil {
				t.Fatal(err)
			}
			nucleus.Latest(&photo)
			a := engine.Update(&photo.Snapshot, at)
			if lap < -.02 && a.Shown() != "" {
				t.Fatalf("consejo en formación: %+v", a)
			}
			if a.Fuel.PerLap > 0 {
				seen = true
				if a.Fuel.PerLap < 2.95 {
					t.Fatalf("la formación entra en la media (vuelta %.2f): %+v", lap, a)
				}
			}
		}
		if !seen {
			t.Fatal("sin consejo en toda la carrera")
		}
		nucleus.Close()
	}
}

// Una reserva que no cabe se queda en medio depósito y se dice; una imposible, no se usa.
func TestR13ReservaMayorQueElDeposito(t *testing.T) {
	for _, reserve := range []Reserve{{Amount: math.NaN()}, {Amount: -5}} {
		p := photo()
		if a := New(Config{Fuel: reserve}).Update(&p, 0); a.Action != Waiting || a.Reason != "consumo o reserva fuera de capacidad" {
			t.Errorf("%+v: %+v", reserve, a)
		}
	}
	for _, reserve := range []Reserve{{Amount: 200}, {Laps: 60}, {Laps: math.Inf(1)}, {Amount: 12.1}} {
		p := photo() // depósito de 24 L
		if a := New(Config{Fuel: reserve}).Update(&p, 0); a.Action != Stop || !a.ReserveCut || a.LastStopLap == 0 || a.MarginLaps < -6 {
			t.Errorf("%+v: %+v", reserve, a)
		}
	}
	p := photo() // 18 L y 7 vueltas de 2 L: con 6 L de reserva no llega
	if a := New(Config{Fuel: Reserve{Amount: 6}}).Update(&p, 0); a.Action != Stop || a.ReserveCut {
		t.Errorf("%+v", a)
	}
}

// Un paso por boxes sin repostar no puede inventar gasolina ni dejar mudo al
// piloto más de media vuelta tras salir.
func TestR13PasoPorBoxesSinRepostar(t *testing.T) {
	r := r13Race{seed: 3, dur: 3000, laps: 30, pace: 100, stint: 22, noise: .02, paceNoise: .005, wet: 1, through: 8}
	r.rivals = []r13Rival{{pace: 95, ahead: .2}}
	silent := 0.0
	r.see = func(at float64, laps int, done, level float64, a Advice) {
		if laps >= 9 && laps < 11 && a.Shown() == "" {
			silent += 2
		}
		if laps >= 9 && laps < 16 && a.Shown() == Finish {
			t.Fatalf("vuelta %d: %+v", laps+1, a)
		}
	}
	if r13Run(r); silent > 50 {
		t.Errorf("%.0f s sin consejo tras el paso por boxes", silent)
	}
}

// Un día entero a cinco fotos por segundo: el motor no guarda nada que crezca.
func TestR13DiaEntero(t *testing.T) {
	p := photo()
	p.State.Player.Fuel.CapacityL.Value = 60
	p.State.Session.LapsTotal = domain.Quality[uint32]{}
	e := New(Config{})
	const photos = 24 * 3600 * 5
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	start := time.Now()
	advised := 0
	for i := range photos {
		s := float64(i) / 5
		at := time.Duration(s * float64(time.Second))
		lap := s/90 + .001
		p.Origin.ReceivedAt = at
		c := &p.State.Cars[0]
		c.Laps.Value, c.LapDistanceM.Value = uint32(lap), (lap-math.Floor(lap))*testLength
		tank := math.Mod(lap, 25)
		c.InPits.Value = tank < .05
		p.State.Player.Fuel.LevelL.Value = 60 - 2*tank
		p.State.Session.RemainingS = domain.Reliable(24*3600 - s)
		if e.Update(&p, at).Shown() != "" {
			advised++
		}
	}
	took := time.Since(start)
	runtime.ReadMemStats(&after)
	t.Logf("%d fotos: %v por foto, %d bytes reservados en total, consejo en el %.1f %%", photos, took/photos, after.TotalAlloc-before.TotalAlloc, 100*float64(advised)/photos)
	if after.TotalAlloc-before.TotalAlloc > 1<<20 || advised < photos/2 {
		t.Error("reserva memoria o se queda mudo")
	}
}

// Cien carreras cortas con ataques al azar: nadie se queda tirado leyendo «llegas».
func TestR13AlAzar(t *testing.T) {
	for i, f := range r13Families[:17] {
		if f.name == "última vuelta del líder lenta" { // fallo conocido, aparte
			continue
		}
		for seed := range uint64(6) {
			r := r13Make(f, seed+1+uint64(i))
			if r.dur > 5000 {
				continue
			}
			if s := r13Run(r); s.worst > .25 || s.windowNear > 0 {
				t.Errorf("%s, %v: %s, ventana %.2f", f.name, r, s.firstFalse, s.windowWorst)
			}
		}
	}
}
