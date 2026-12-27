package livestrategy

import (
	"testing"
	"time"

	"vantare/core/internal/domain"
)

func yellow(p *domain.Snapshot) { p.State.Session.GamePhase = domain.PhaseFullCourseYellow }

func TestAmarillaConservaElConsejo(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*domain.Snapshot)
	}{
		{"fase", yellow},
		{"bandera general", func(p *domain.Snapshot) {
			p.State.Flags = domain.Reliable([]domain.Flag{{Kind: domain.FlagKind{Tag: domain.FlagKindYellow}}})
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := photo()
			e := New(Config{})
			if a := e.Update(&p, 0); a.Action != Finish {
				t.Fatalf("%+v", a)
			}
			tc.edit(&p)
			// Dos vueltas después, y gastando menos: el nivel y las vueltas son
			// los de ahora; el consumo, el medido en verde.
			at := 3 * time.Minute
			p.Origin.ReceivedAt = at
			p.State.Cars[0].Laps.Value, p.State.Player.Fuel.LevelL.Value = 5, 16
			a := e.Update(&p, at)
			if a.Action != Waiting || a.Held != Finish || a.Age != at || a.Current(at) || a.RaceLaps != 5 || a.Fuel.PerLap != 2 ||
				a.Fuel.LapsLeft < 8 || a.Alert != AlertFinish || a.Reason != "coche de seguridad o amarilla general: ritmo en espera" {
				t.Fatalf("%+v", a)
			}
		})
	}
}

// Lo que se ahorra tras el coche de seguridad puede arreglar un «no llegas»
// justo, pero no uno al que le faltan muchas vueltas.
func TestAmarillaDiceLoSeguro(t *testing.T) {
	for _, tc := range []struct {
		total uint32
		sure  bool
	}{{12, false}, {60, true}} {
		p := photo()
		e := New(Config{})
		p.State.Session.LapsTotal.Value, p.State.Session.LapsRemaining.Value = tc.total, tc.total-3
		p.State.Player.Fuel.LevelL.Value = 14
		if a := e.Update(&p, 0); a.Action != Stop {
			t.Fatalf("%+v", a)
		}
		yellow(&p)
		a := e.Update(&p, time.Millisecond)
		if a.Shown() != Stop || (a.Action == Stop) != tc.sure || a.LastStopLap == 0 {
			t.Fatalf("a %d vueltas: %+v", tc.total, a)
		}
	}
}

// Bajo amarilla se empeora en el acto y nunca se mejora.
func TestAmarillaNoAfirmaQueLlegas(t *testing.T) {
	p := photo()
	e := New(Config{})
	e.Update(&p, 0)
	yellow(&p)
	p.State.Player.Fuel.LevelL.Value = 13.5
	if a := e.Update(&p, time.Millisecond); a.Held != Stop || a.Alert != AlertShort {
		t.Fatalf("%+v", a)
	}
	p.State.Player.Fuel.LevelL.Value = 24
	if a := e.Update(&p, 2*time.Millisecond); a.Held != Stop {
		t.Fatalf("%+v", a)
	}
}

func TestHuecoCortoYDatosCaducados(t *testing.T) {
	p := photo()
	e := New(Config{})
	e.Update(&p, 0)
	for _, tc := range []struct {
		at   time.Duration
		held Action
	}{{domain.StallLimit, Finish}, {10 * time.Second, Finish}, {holdLimit + time.Second, ""}, {holdLimit + 2*time.Second, ""}} {
		if a := e.Update(&p, tc.at); a.Held != tc.held || a.Action != Waiting || (tc.held != "" && a.Age != tc.at) || a.Reason != "sin datos recientes" {
			t.Fatalf("a %v: %+v", tc.at, a)
		}
	}
	// Un dato suelto que falta tampoco borra el consejo.
	e.Update(&p, 0)
	p.State.Player.Fuel.LevelL = domain.Stale(18.0)
	if a := e.Update(&p, 0); a.Held != Finish || a.Reason != "falta nivel o capacidad de combustible" {
		t.Fatalf("%+v", a)
	}
	// Boxes sí: la parada lo cambia todo.
	p.State.Cars[0].InPits = domain.Reliable(true)
	if a := e.Update(&p, 0); a.Shown() != "" {
		t.Fatalf("%+v", a)
	}
}

// Un cero de golpe se comprueba; si dura, es verdad.
func TestNivelCeroQueDura(t *testing.T) {
	p, e := photo(), New(Config{})
	e.Update(&p, 0)
	p.State.Player.Fuel.LevelL.Value = 0
	for _, tc := range []struct {
		at   time.Duration
		want Action
	}{{time.Second, Finish}, {holdLimit, Finish}, {holdLimit + time.Second, Stop}} {
		p.Origin.ReceivedAt = tc.at
		if a := e.Update(&p, tc.at); a.Shown() != tc.want {
			t.Fatalf("a %v: %+v", tc.at, a)
		}
	}
}

func TestLluvia(t *testing.T) {
	p := photo()
	e := New(Config{})
	p.State.Session.LapsTotal.Value = 40
	p.State.Player.Fuel.History = [10]domain.FuelLap{}
	p.State.Player.Fuel.CapacityL.Value = 100
	level, at := 95.0, time.Duration(0)
	// Una vuelta en cuatro fotos, con el gasto y la lluvia pedidos.
	drive := func(lap uint32, use, rain float64) (a Advice) {
		p.State.Session.Weather.Rain = domain.Reliable(rain)
		p.State.Cars[0].Laps.Value = lap
		for _, done := range []float64{.02, .3, .6, .95} {
			at += 20 * time.Second / 2
			p.Origin.ReceivedAt = at
			p.State.Cars[0].LapDistanceM.Value = done * testLength
			p.State.Player.Fuel.LevelL.Value = level - done*use
			a = e.Update(&p, at)
		}
		level -= use
		return a
	}
	for lap := uint32(0); lap < 6; lap++ {
		drive(lap, 2, 0)
	}
	if a := drive(6, 2, .02); a.Action != Finish || a.Fuel.PerLap > 2.01 {
		t.Fatalf("%+v", a)
	}
	for lap := uint32(7); lap <= 11; lap++ {
		a := drive(lap, 1.6, .25)
		if held := lap < 11; held != (a.Action == Waiting) || a.Shown() != Finish || (held && a.Fuel.PerLap < 1.9) || (!held && a.Fuel.PerLap > 1.7) {
			t.Fatalf("vuelta %d: %+v", lap, a)
		}
	}
	// La vuelta tras el coche de seguridad no entra en la media.
	yellow(&p)
	drive(12, .8, .25)
	p.State.Session.GamePhase = domain.PhaseGreen
	if a := drive(13, 1.6, .25); a.Fuel.PerLap < 1.55 || a.Fuel.Dispersion > .1 {
		t.Fatalf("%+v", a)
	}
	if a := drive(14, 1.6, .07); a.Action != Finish {
		t.Fatalf("entre los dos umbrales no cambia: %+v", a)
	}
	// Si gasta más, el número sube sin esperar a tener tres vueltas.
	drive(15, 2.4, 0)
	drive(16, 2.4, 0)
	if a := drive(17, 2.4, 0); a.Action != Waiting || a.Fuel.PerLap < 2.2 {
		t.Fatalf("%+v", a)
	}
}
