//go:build r14fallos

package planreserve

import (
	"strings"
	"testing"
)

// Un plan que no vale no debería dejar sin reserva a los demás.
func TestR14FalloUnPlanMaloLosQuitaTodos(t *testing.T) {
	good := Plan{Track: "Spa", Class: "GT3", FuelLaps: 1}
	for name, bad := range map[string][]Plan{
		"reserva de 1001 vueltas": {{Track: "Monza", Class: "GT3", FuelLaps: 1001}},
		"nombres larguísimos":     {{Track: strings.Repeat("x", Limit), Class: "GT3"}},
	} {
		plans, err := Parse(Marshal(append([]Plan{good}, bad...)))
		if _, ok := Find(plans, "Circuit de Spa-Francorchamps", "GT3"); !ok {
			t.Errorf("%s: el plan bueno de Spa también desaparece (%v)", name, err)
		}
	}
}

// Circuitos de LMU (inventario de sesiones reales) con su nombre corto de siempre.
func TestR14FalloCircuitosSinNombreCorto(t *testing.T) {
	for short, lmu := range map[string]string{"Daytona": "Daytona International Speedway Road Course", "Bahrain Outer": "Bahrain Outer Circuit",
		"Silverstone (ELMS)": "Silverstone Grand Prix Circuit - ELMS", "Le Mans Mulsanne": "Circuit de la Sarthe Mulsanne"} {
		if !SameTrack(short, lmu) {
			t.Errorf("%q no casa con %q: sin reserva y solo lo dice el registro", short, lmu)
		}
	}
}
