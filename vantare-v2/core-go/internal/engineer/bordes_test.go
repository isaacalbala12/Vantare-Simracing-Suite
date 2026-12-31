package engineer

// Los bordes de «libre», de la verde y del coche lento: cada condición, con el
// caso que la necesita.

import (
	"slices"
	"testing"
	"time"

	"vantare/core/internal/domain"
)

// «Libre» a 5,5 m no, y con alguien que llega a 1,5 s, tampoco; quien viene a
// 20 m/s se mira 3 s antes.
func TestClearMarginsAndArrivals(t *testing.T) {
	for name, c := range map[string]func(at float64) []vecino{
		"se queda 5,5 m atrás": func(at float64) []vecino {
			a := vecino{id: 2, y: 3}
			if at > 3 {
				a.x = -5.5
			}
			return []vecino{a}
		},
		// Al tocar decirlo (3,5 s), llega en 1,5 s.
		"otro llega a 8 m/s en 1,5 s": func(at float64) []vecino {
			a, b := vecino{id: 2, y: 3}, vecino{id: 3, x: -200, y: 3}
			if at > 3 {
				a.x, b.x, b.v = -30, -22+8*(at-3), 8
			}
			return []vecino{a, b}
		},
		"otro llega a 20 m/s en 3 s": func(at float64) []vecino {
			a, b := vecino{id: 2, y: 3}, vecino{id: 3, x: -200, y: 3}
			if at > 3 {
				a.x, b.x, b.v = -30, -76+20*(at-3), 20
			}
			return []vecino{a, b}
		},
	} {
		// Ningún «libre» antes de que el que llega haya pasado (segundo 6,5).
		got, starts := carril(t, 1100*ms, 8*time.Second, c)
		for i, intent := range got {
			if intent.clears() && starts[i] < 6.5 {
				t.Error(name, got, starts)
			}
		}
	}
}

// Un aviso de lado que acaba cuando ya no se miraba no deja un «libre»
// pendiente, ni al arrancar.
func TestACallHeardAfterLookingAwayLeavesNothingPending(t *testing.T) {
	r, voice := voiced(t, LocaleEs)
	r.voice = sized{voice, 1100 * ms}
	k := &lane{t: t, r: r, voice: voice, s: moving()}
	park := func(x, speed float64, d time.Duration) {
		for end := k.at + d; k.at < end; k.at += 50 * ms {
			k.s.Sequence++
			k.s.State.Player.Telemetry.SpeedMps = domain.Reliable(speed)
			k.s.State.Cars[1].Pose = domain.Reliable(domain.Pose{XM: x, YM: 3})
			ingest(t, r, k.s, Applied{}, k.at, &k.out)
		}
	}
	park(0, 40, 300*ms)
	park(-30, 5, 300*ms)
	park(-30, 40, 3*time.Second)
	if libre(voice.intents) {
		t.Error(voice.intents)
	}
}

// Un «libre» que caducó no vuelve por un coche que pasa después sin anunciarse.
func TestAnExpiredClearStaysExpired(t *testing.T) {
	got, _ := carril(t, 4*time.Second, 16*time.Second, func(at float64) []vecino {
		a, b := vecino{id: 2, y: 3}, vecino{id: 3, x: -200, y: 3, v: 20}
		if at > 0.5 {
			a.x = -30
		}
		if at > 10 {
			b.x = -30 + 20*(at-10)
		}
		return []vecino{a, b}
	})
	if libre(got) {
		t.Error(got)
	}
}

// La verde no sale en neutralización, ni por una amarilla que ya se había
// pasado, ni si llega la roja mientras esperaba turno.
func TestGreenEdges(t *testing.T) {
	b := newFlagLane(t)
	b.run(5*time.Second, sector(1))
	b.s.State.Session.GamePhase = domain.PhaseFullCourseYellow
	b.run(12 * time.Second)
	b.want(YellowSector2)
	// Pasada y quitada poco después: ni la de sector ni la general.
	b = newFlagLane(t)
	b.run(5*time.Second, sector(1))
	b.s.State.Cars[0].CurrentSector = domain.Reliable(uint8(2))
	b.run(2*time.Second, sector(1))
	b.run(12 * time.Second)
	b.want(YellowSector2)
	b = newFlagLane(t)
	b.s.State.Cars[0].CurrentSector = domain.Stale(uint8(0))
	b.run(2*time.Second, yellow(session), sector(2))
	b.s.State.Cars[0].CurrentSector = domain.Reliable(uint8(0))
	b.run(2*time.Second, yellow(session), sector(2))
	b.run(12 * time.Second)
	b.want(Yellow)
	// La verde espera detrás de un coche al lado y llega la roja.
	b = newFlagLane(t)
	b.run(2*time.Second, yellow(session))
	b.run(2500 * ms)
	b.r.voice = sized{b.voice, 4 * time.Second}
	b.s.State.Cars = append(b.s.State.Cars, domain.Car{ID: 9, Pose: domain.Reliable(domain.Pose{YM: 3}),
		VelocityMps: domain.Reliable([2]float64{40, 0}), InPits: domain.Reliable(false)})
	b.run(time.Second)
	b.run(8*time.Second, bandera(domain.FlagKindRed, session))
	if slices.Contains(b.voice.intents, Green) || !slices.Contains(b.voice.intents, CarLeft) {
		t.Error(b.voice.intents)
	}
}

// Ni recién salido de boxes, ni por un instante, ni fuera de la trazada.
func TestSlowCarEdges(t *testing.T) {
	ahead := func(f func(now float64) enPista, dura time.Duration) []Intent {
		return rodar(t, nil, func(now, _ float64, lap int) []enPista {
			if lap < 1 {
				return nil
			}
			return []enPista{f(now)}
		}, dura)
	}
	// La vuelta 1 empieza a los 66,7 s; a 500 m del parado, a los 92.
	if got := ahead(func(now float64) enPista { return enPista{d: 2000, pits: now < 92} }, 101*time.Second); len(got) != 0 {
		t.Error("recién salido de boxes", got)
	}
	if got := ahead(func(now float64) enPista {
		if now > 95 && now < 95.5 {
			return enPista{d: 2000}
		}
		return enPista{d: 2000 + 60*(now-95), v: 60}
	}, 100*time.Second); len(got) != 0 {
		t.Error("medio segundo lento", got)
	}
	if got := ahead(func(float64) enPista { return enPista{d: 2000, across: 10} }, 110*time.Second); len(got) != 0 {
		t.Error("a 10 m de la trazada", got)
	}
}

// Una vuelta suelta al 64 % no baja la referencia de golpe: al que va al 42 %
// de lo tuyo se le sigue avisando.
func TestOneSlowLapDoesNotLowerTheReference(t *testing.T) {
	got := rodar(t, func(_ float64, lap int) float64 {
		if lap == 1 {
			return 38
		}
		return 60
	}, func(now, mine float64, lap int) []enPista {
		if lap < 2 || mine < 1000 {
			return nil
		}
		// Más allá de donde el jugador ha repasado: ahí manda la vuelta lenta.
		return []enPista{{d: 3000, v: 25}}
	}, 240*time.Second)
	if !slices.Contains(got, SlowCar) {
		t.Error(got)
	}
}

// Salida, formación, boxes y curva lenta: ningún aviso.
func TestNoSlowCarInNormalSlowScenes(t *testing.T) {
	grid := func(now, _ float64, _ int) []enPista { return []enPista{{d: 100}, {d: 108}, {d: 200}} }
	// Salida: primera vuelta, con la parrilla parada delante.
	if got := rodar(t, nil, grid, 60*time.Second); len(got) != 0 {
		t.Error("salida", got)
	}
	formation := func(s *domain.Snapshot) {
		if s.State.Cars[0].Laps.Value > 0 {
			s.State.Session.Timing.StartPhase = domain.Reliable(domain.StartPhaseFormation)
		}
	}
	slow := func(_, _ float64, lap int) []enPista {
		if lap < 1 {
			return nil
		}
		return []enPista{{d: 2000, v: 15}, {d: 3000}}
	}
	if got := rodar(t, nil, slow, 150*time.Second, formation); len(got) != 0 {
		t.Error("formación", got)
	}
	// Los de boxes, parados en su sitio.
	if got := rodar(t, nil, func(_, _ float64, lap int) []enPista {
		if lap < 1 {
			return nil
		}
		return []enPista{{d: 2000, pits: true, across: 4}, {d: 2100, v: 16, pits: true, across: 4}}
	}, 150*time.Second); len(got) != 0 {
		t.Error("boxes", got)
	}
	// Una horquilla a 22 m/s: quien la toma a 18 no va lento.
	hairpin := func(mine float64) bool { return mine > 1800 && mine < 2200 }
	if got := rodar(t, func(mine float64, _ int) float64 {
		if hairpin(mine) {
			return 22
		}
		return 60
	}, func(now, _ float64, lap int) []enPista {
		if lap < 1 {
			return nil
		}
		return []enPista{{d: 6000 + 100 + 300*float64(int(now)%2), v: 60}, {d: 6000, v: 18}}
	}, 180*time.Second); len(got) != 0 {
		t.Error("curva lenta", got)
	}
}
