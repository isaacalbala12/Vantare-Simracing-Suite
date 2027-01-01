package livestrategy

import (
	"fmt"
	"math"
	"testing"
)

// accRun dice qué le pasó a una semilla.
type accRun struct {
	stop, said, early, now, dry bool
	left                        float64 // en meta, en vueltas, tras cargar lo pedido
	loaded                      bool
}

func runACC(r r13Race) (x accRun) {
	base := 90 / r.stint
	// La primera vuelta propia se cierra en la segunda meta tras abrir.
	firstLap := int(math.Ceil(r.open*float64(r.laps))) + 1
	before, add := -1.0, 0.0
	r.see = func(_ float64, done int, _, level float64, a Advice) {
		if a.Shown() == Stop {
			x.said = true
			x.now = x.now || a.Alert == AlertNow
			x.early = x.early || done < firstLap
			if a.LastStopLap > 0 {
				add = a.Fuel.Add
			}
		}
		if before >= 0 && add > 0 && math.Abs(level-before-add) < .05*base {
			x.loaded = true
		}
		before = level
	}
	s := r13Run(r)
	x.stop, x.dry, x.left = s.stops > 0, s.dry+s.dryBlind-s.dryClosed > 0, s.left
	x.loaded = x.loaded && s.stops == 1
	return x
}

// En ACC el juego da un consumo por vuelta (fuelXLap) desde el principio. No es
// una vuelta propia: no manda parar más que el mismo motor en LMU, sin él, y
// nadie se queda más tirado que sin consejo (#3049).
func TestACCConsumoDelJuego(t *testing.T) {
	const seeds = 30
	// Lo que el juego yerra, y lo guardado: nada o las vueltas de otras sesiones.
	for _, v := range []struct{ game, stored float64 }{{1, 0}, {1.15, 0}, {.85, 0}, {1, 1}} {
		t.Logf("juego x%.2f, guardado x%.2f: paradas(LMU)/«no llegas» antes de vuelta propia/«para ya»/secos(callado)", v.game, v.stored)
		least, worst, loads, lacking, lackingLMU := math.Inf(1), math.Inf(-1), 0, 0, 0
		for _, laps := range []int{4, 5, 6, 12, 30} {
			for _, open := range []struct {
				name string
				at   float64
			}{{"al principio", 0}, {"a media vuelta", .5 / float64(laps)}, {"a mitad de carrera", .503}} {
				line := ""
				for _, spare := range []float64{.3, .5, 1, -.5, -1, -2} {
					var stops, lmu, early, now, dry, silent int
					lmuShort := 0
					count := func(n *int, ok bool) {
						if ok {
							*n++
						}
					}
					for seed := range uint64(seeds) {
						r := r13Race{seed: seed + 1, laps: laps, dur: float64(laps) * 100, pace: 100, noise: .03, paceNoise: .01, wet: .88,
							stint: float64(laps) + spare, rivals: []r13Rival{{pace: 101}}, open: open.at, alone: true}
						if v.stored > 0 {
							r.stored = storedFor(r, v.stored)
						}
						l := runACC(r)
						count(&lmu, l.stop)
						count(&lmuShort, l.loaded && l.dry)
						r.acc, r.game = true, v.game
						x := runACC(r)
						count(&stops, x.stop)
						count(&early, x.early)
						count(&now, x.now)
						count(&dry, x.dry)
						r.mute = true
						count(&silent, runACC(r).dry)
						if x.loaded {
							if x.dry {
								lacking++
							} else {
								least, worst, loads = min(least, x.left), max(worst, x.left), loads+1
							}
						}
					}
					lackingLMU += lmuShort
					line += fmt.Sprintf(" %+.1f %2d(%2d)/%2d/%2d/%2d(%2d) |", spare, stops, lmu, early, now, dry, silent)
					where := fmt.Sprintf("juego x%.2f, guardado x%.2f, %d vueltas, %s, sobran %.1f", v.game, v.stored, laps, open.name, spare)
					if spare >= 1 && stops > 0 || spare == .5 && (laps <= 5 && stops > 0 || stops > lmu) {
						t.Errorf("%s: %d paradas de más, LMU %d", where, stops, lmu)
					}
					if dry > silent {
						t.Errorf("%s: %d tirados, callado %d", where, dry, silent)
					}
					if spare > 0 && v.game <= 1 && v.stored <= 1 && early > 0 {
						t.Errorf("%s: «no llegas» sin vuelta propia en %d", where, early)
					}
				}
				t.Logf("%2d v, %-18s |%s", laps, open.name, line)
			}
		}
		t.Logf("sobrante en meta tras %d cargas pedidas: de %.2f a %.2f vueltas; cortas %d (LMU %d)", loads, least, worst, lacking, lackingLMU)
		if lacking > lackingLMU {
			t.Errorf("juego x%.2f, guardado x%.2f: %d cargas pedidas se quedan cortas, LMU %d", v.game, v.stored, lacking, lackingLMU)
		}
	}
}
