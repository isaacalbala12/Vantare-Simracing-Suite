package livestrategy

import (
	"testing"

	"vantare/core/internal/domain"
)

// publishedOrder es lo que ve quien lee la foto.
func publishedOrder(a Advice) order {
	p := a.Published()
	return order{stop: p.Verdict == domain.VerdictStop, noWindow: p.Reason == domain.StrategyNoWindow,
		last: uint64(p.LastStopLap), fuel: p.FuelAddL, energy: p.EnergyAdd, stops: int(p.Stops)}
}

// unfiltered es el consejo tal cual: la ventana también mientras se confirma que
// llegas, como se publicaba antes.
func unfiltered(a Advice) order {
	return order{stop: a.Shown() == Stop, noWindow: a.Reason == reasonNoWindow,
		last: a.LastStopLap, fuel: a.Fuel.Add, energy: a.Energy.Add, stops: a.MinimumStops}
}

func orderRace(seed uint64, laps int, timed bool, spare, noise, open float64) r13Race {
	r := r13Race{seed: seed, laps: laps, dur: float64(laps) * 100, pace: 100, noise: noise, paceNoise: .01, wet: .88,
		stint: float64(laps) + spare, rivals: []r13Rival{{pace: 101}}, open: open, alone: true}
	if timed {
		r.laps, r.dur = 0, r.dur-30
	}
	return r
}

// Mientras el motor confirma que llegas no publica cuándo parar: con media vuelta
// de sobra, quien solo entra con la orden no entra (#3049).
func TestSinOrdenMientrasConfirma(t *testing.T) {
	const seeds = 10
	for _, timed := range []bool{false, true} {
		for _, laps := range []int{6, 12, 30, 60} {
			for _, spare := range []float64{.5, 1} {
				for _, noise := range []float64{.005, .01, .03} {
					stops := 0
					for seed := range uint64(seeds) {
						r := orderRace(seed+1, laps, timed, spare, noise, 0)
						r.order = publishedOrder
						stops += min(1, r13Run(r).stops)
					}
					if stops > 0 {
						t.Errorf("%d vueltas, por tiempo %v, sobran %.1f, ±%.1f %%: paran %d de %d",
							laps, timed, spare, 100*noise, stops, seeds)
					}
				}
			}
		}
	}
}

// Lo publicado con el veredicto en espera no lleva ventana, carga ni «para ya»,
// y sale como Confirming aunque el motivo interno sea reasonFewFinish.
func TestPublicadoMientrasConfirma(t *testing.T) {
	for _, reason := range []string{reasonConfirming, reasonFewFinish} {
		a := Advice{Action: Waiting, Held: Stop, Reason: reason, Alert: AlertNow, MarginLaps: -1, RaceLaps: 5,
			FirstStopLap: 3, LastStopLap: 4, MinimumStops: 1, SavingPerLap: .03, Fuel: Resource{Add: 20}, Energy: Resource{Add: .3}}
		got := a.Published()
		want := domain.Strategy{Verdict: domain.VerdictStop, Held: true, Reason: domain.StrategyConfirming,
			Alert: domain.StrategyAlertShort, MarginLaps: -1, RaceLaps: 5}
		if got != want {
			t.Errorf("%s: %+v", reason, got)
		}
	}
	// Sin veredicto, llegando o faltando vueltas de consumo, sigue como FewLaps.
	cases := []struct {
		name string
		a    Advice
		want domain.Strategy
	}{
		{"reasonFewFinish sin veredicto", Advice{Action: Waiting, Reason: reasonFewFinish},
			domain.Strategy{Reason: domain.StrategyFewLaps}},
		{"reasonFewFinish llegando", Advice{Action: Waiting, Held: Finish, Reason: reasonFewFinish, MarginLaps: 1, RaceLaps: 3},
			domain.Strategy{Verdict: domain.VerdictFinish, Held: true, Reason: domain.StrategyFewLaps, MarginLaps: 1, RaceLaps: 3}},
		{"reasonFewLaps sin veredicto", Advice{Action: Waiting, Reason: reasonFewLaps},
			domain.Strategy{Reason: domain.StrategyFewLaps}},
		{"reasonFewLaps no llegas", Advice{Action: Waiting, Held: Stop, Reason: reasonFewLaps, Alert: AlertNow, LastStopLap: 4, MinimumStops: 1},
			domain.Strategy{Verdict: domain.VerdictStop, Held: true, Reason: domain.StrategyFewLaps, Alert: domain.StrategyAlertNow, LastStopLap: 4, Stops: 1}},
	}
	for _, tc := range cases {
		if got := tc.a.Published(); got != tc.want {
			t.Errorf("%s: %+v (quería %+v)", tc.name, got, tc.want)
		}
	}
	// Con cualquier otra espera, la orden sigue.
	a := Advice{Action: Waiting, Held: Stop, Reason: reasonNeutral, Alert: AlertNow, LastStopLap: 4, MinimumStops: 1}
	if got := a.Published(); got.LastStopLap != 4 || got.Alert != domain.StrategyAlertNow {
		t.Errorf("coche de seguridad: %+v", got)
	}
}
