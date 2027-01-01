package livestrategy

// Los fallos que demostró la revisión 13, ya arreglados.

import (
	"math"
	"strings"
	"testing"
	"time"

	"vantare/core/internal/domain"
)

func r13Find(name string) r13Family {
	for _, f := range r13Families {
		if f.name == name {
			return f
		}
	}
	panic(name)
}

// Lo que se aconseja cargar vale también en la primera vuelta de la ventana.
func TestR13CargaEnLaPrimeraVuelta(t *testing.T) {
	r := r13Make(r13Find("limpia"), 2)
	last := r13Run(r).stops
	r.sooner = 1
	if s := r13Run(r); s.stops > last+1 {
		t.Errorf("%v: %d paradas en vez de %d", r, s.stops, last)
	}
}

// Parar en FirstStopLap y llenar no debería costar otra parada.
func TestR13PrimeraVueltaPrometeUnaParadaMenos(t *testing.T) {
	r := r13Make(r13Find("limpia"), 8)
	r.sooner = 1
	if s := r13Run(r); s.broken > 0 {
		t.Errorf("%v: %s", r, s.brokenAt)
	}
}

// El líder pierde mucho en la vuelta en que se agota el reloj y al piloto le
// cabe otra: nadie pasa de largo la última entrada a boxes leyendo un «llegas»
// falso.
func TestR13UltimaVueltaDelLiderLenta(t *testing.T) {
	for _, slow := range []float64{105, 200, 300} {
		before := 0
		for seed := range uint64(100) {
			r := r13Make(r13Find("última vuelta del líder lenta"), seed+1)
			r.rivals[0].endSlow = slow
			s := r13Run(r)
			if s.falseEnd > 0 {
				t.Errorf("%v: %s", r, s.firstFalse)
			}
			if s.falseRuns > 0 {
				before++
			}
		}
		t.Logf("líder +%.0f s: %d de 100 lo leyeron antes, con entrada a boxes por delante", slow, before)
	}
}

// «No llegas», con margen positivo, cero paradas y carga cero.
func TestR13NumerosContraElConsejo(t *testing.T) {
	r := r13Make(r13Find("limpia"), 5)
	n := 0
	r.see = func(at float64, laps int, done, level float64, a Advice) {
		if a.Shown() == Stop && a.LastStopLap > 0 && (a.MarginLaps > 0 || a.MinimumStops == 0) {
			if n++; n == 1 {
				t.Errorf("%v, vuelta %d: %+v", r, laps+1, a)
			}
		}
	}
	r13Run(r)
}

// Una sola foto con el nivel a cero, de camino a acabar de sobra.
func TestR13NivelCeroUnaFoto(t *testing.T) {
	r := r13Race{seed: 1, dur: 2000, laps: 20, pace: 100, stint: 30, noise: .02, paceNoise: .005, wet: 1, zeroLevel: []float64{1040}}
	r.rivals = []r13Rival{{pace: 95, ahead: .2}}
	wrong := 0
	var first Advice
	r.see = func(at float64, laps int, done, level float64, a Advice) {
		if at >= 1040 && a.Shown() != Finish {
			if wrong++; wrong == 1 {
				first = a
			}
		}
	}
	if r13Run(r); wrong > 1 {
		t.Errorf("%d s sin «llegas» por una foto mala; al verla: %+v", 2*wrong, first)
	}
}

// El reloj da 0 diez minutos, a mitad de carrera.
func TestR13RelojACeroAntesDeTiempo(t *testing.T) {
	r := r13Race{seed: 1, dur: 3000, pace: 100, stint: 22, noise: .02, paceNoise: .005, wet: 1, clockDead: [2]float64{1000, 1600}}
	r.rivals = []r13Rival{{pace: 95, ahead: .2}}
	if s := r13Run(r); s.falseRuns > 0 {
		t.Error(s.firstFalse)
	}
}

// Lo que no usa energía virtual decide solo con el combustible, llegue lo que
// llegue de ella; un GT3 con el dato quieto o ausente nunca oye que llega,
// pero sí que no, cuando ni la gasolina alcanza.
func TestEnergiaQuieta(t *testing.T) {
	for _, energy := range []domain.Quality[float64]{{}, domain.Reliable(1.0), domain.Reliable(0.0)} {
		for _, class := range []string{"LMP2", "LMGT3"} {
			p := photo()
			p.State.Player.Fuel.CapacityL.Value = 100
			p.State.Player.Fuel.Energy = energy
			p.State.Cars[0].Class.Name = class
			e := New(Config{})
			var a Advice
			for i := range 60 * 4 { // 15 vueltas con gasolina para diez
				at := time.Duration(i) * 5 * time.Second
				p.Origin.ReceivedAt = at
				lap := float64(i)/16 + .01
				p.State.Cars[0].Laps.Value = uint32(lap)
				p.State.Cars[0].LapDistanceM.Value = math.Mod(lap, 1) * testLength
				p.State.Session.LapsTotal.Value = 40
				p.State.Player.Fuel.LevelL.Value = max(0, 30-float64(i)/16*3)
				a = e.Update(&p, at)
			}
			blind := class == "LMGT3"
			if a.Action != Stop || strings.Contains(a.Reason, "energía virtual") != blind || (blind && (a.Confidence != Indicative || a.LastStopLap > 0 || a.Fuel.Add > 0)) {
				t.Errorf("%s, energía %+v: %+v", class, energy, a)
			}
		}
	}
}

// Si el líder cruza meta en el mismo paso de 0,5 s que el piloto y antes que
// él, la carrera termina en esa meta sin regalarle una vuelta extra.
func TestR13BanderaEnElMismoPaso(t *testing.T) {
	r := r13Race{
		seed: 1, laps: 4, dur: 400, pace: 100, stint: 4.2, wet: 1,
		rivals: []r13Rival{{pace: 100, ahead: .001}},
		mute:   true, alone: true,
	}
	s := r13Run(r)
	if s.dry+s.dryBlind > 0 {
		t.Fatalf("vuelta extra tras la bandera: dry=%d dryBlind=%d left=%.2f", s.dry, s.dryBlind, s.left)
	}
	if math.Abs(s.left-.2) > .01 {
		t.Fatalf("esperaba 0.2 vueltas al cruzar meta, queda %.3f", s.left)
	}
}
