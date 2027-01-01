package livestrategy

import (
	"math"
	"testing"
	"time"

	"vantare/core/internal/domain"
)

// accAdvice es el consejo tras rodar 0,6 vueltas en ACC gastando spend litros
// por vuelta, sin ninguna vuelta propia cerrada. Quedan unos 6 L para 7 vueltas:
// no se llega.
func accAdvice(stored Stored, perLap domain.Quality[float64], spend float64) (a Advice) {
	e := New(Config{})
	e.SetStored(stored)
	for i := range 7 {
		driven := float64(i) * .1
		p := photo()
		now := time.Duration(i) * 9 * time.Second // vueltas de 90 s
		p.Origin.Source.Simulator, p.Origin.ReceivedAt = "acc", now
		p.State.Player.Fuel = domain.Fuel{LevelL: domain.Reliable(8 - spend*driven), CapacityL: domain.Reliable(24.0), PerLapL: perLap}
		p.State.Cars[0].LapDistanceM = domain.Reliable((.3 + driven) * testLength)
		a = e.Update(&p, now)
	}
	return a
}

func about(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

// Con consumo guardado y un fuelXLap distinto, manda el guardado (#3049).
func TestACCElGuardadoMandaSobreElDelJuego(t *testing.T) {
	for _, game := range []float64{2, 4} {
		if a := accAdvice(Stored{Fuel: 3, FuelTypical: 3}, domain.Reliable(game), 3); !about(a.Fuel.PerLap, 3*storedMargin) {
			t.Error(game, a.Fuel.PerLap, a.Action, a.Reason)
		}
	}
}

// Un fuelXLap que falta o no es fiable no se usa.
func TestACCSinConsumoFiableNoHayConsumo(t *testing.T) {
	if a := accAdvice(Stored{}, domain.Reliable(2.0), 1.8); !about(a.Fuel.PerLap, 2*storedMargin) {
		t.Fatal("el fiable sí se usa", a.Fuel.PerLap, a.Action, a.Reason)
	}
	for name, perLap := range map[string]domain.Quality[float64]{
		"ausente":  {},
		"caducado": domain.Stale(2.0),
	} {
		if a := accAdvice(Stored{}, perLap, 1.8); a.Fuel.PerLap != 0 || a.Reason != reasonFewLaps {
			t.Error(name, a.Fuel.PerLap, a.Action, a.Reason)
		}
	}
}
