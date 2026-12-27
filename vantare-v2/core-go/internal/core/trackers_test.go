package core

import (
	"testing"

	"vantare/core/internal/domain"
)

func lapCar(lap uint32, distance, elapsed float64, inPit bool) *domain.Car {
	return &domain.Car{ID: 1, Laps: rel(lap), LapDistanceM: rel(distance), LapElapsedS: rel(elapsed), InPits: rel(inPit)}
}

// step usa un jugador nuevo en cada foto, como el adaptador.
func step(d *deltaTracker, c *domain.Car, length float64) f64 {
	p := domain.Player{}
	d.derive(&p, c, rel(length))
	return p.DeltaBestS
}

func run(d *deltaTracker, length float64, cars ...*domain.Car) (last f64) {
	for _, c := range cars {
		last = step(d, c, length)
	}
	return last
}

func reference(d *deltaTracker) {
	run(d, 100, lapCar(0, 100, 0.5, false), lapCar(1, 0, 0, false), lapCar(1, 100, 0.5, false), lapCar(2, 0, 0, false))
}

func TestDeltaOnlyFullLapsBecomeAReference(t *testing.T) {
	d := &deltaTracker{}
	run(d, 100, lapCar(1, 50, 0.25, false), lapCar(1, 100, 0.5, false), lapCar(2, 0, 0, false))
	eq(t, len(d.reference), 0, "parcial")

	d = &deltaTracker{}
	run(d, 100, lapCar(0, 100, 0.5, false), lapCar(1, 0, 0, false), lapCar(1, 50, 0.5, false), lapCar(2, 0, 0, false))
	eq(t, len(d.reference), 0, "contador sin cobertura")
	run(d, 100, lapCar(2, 100, 1, false), lapCar(3, 0, 0, false), lapCar(3, 100, 1, false), lapCar(4, 0, 0, false))
	eq(t, d.referenceS, 1.0, "completa")

	for _, previous := range []bool{false, true} {
		d = &deltaTracker{}
		lap := uint32(1)
		step(d, lapCar(0, 990, 120, false), 1000)
		if previous {
			run(d, 1000, lapCar(1, 0, 0, false), lapCar(1, 990, 120, false))
			lap = 2
		}
		for _, p := range [][2]float64{{0, 0}, {100, 10}, {99, 11}, {99.5, 12}, {100.5, 13}, {990, 99}} {
			step(d, lapCar(lap, p[0], p[1], false), 1000)
		}
		step(d, lapCar(lap+1, 0, 0, false), 1000)
		if previous {
			eq(t, d.referenceS, 120.0, "referencia previa intacta")
		} else {
			eq(t, len(d.reference), 0, "con retroceso no acredita")
		}
	}

	d = &deltaTracker{}
	run(d, 1000, lapCar(0, 990, 99, false), lapCar(1, 0, 0, false), lapCar(1, 500, 50, false),
		lapCar(1, 0, 0, false), lapCar(1, 1, 0.1, false), lapCar(1, 990, 99, false), lapCar(2, 0, 0, false))
	eq(t, len(d.reference), 0, "reset sin cruzar meta")
}

func TestDeltaTruncatedLapNeverWins(t *testing.T) {
	d := &deltaTracker{}
	run(d, 20000, lapCar(0, 20000, 4000, false), lapCar(1, 0, 0, false), lapCar(1, 20000, 4000, false), lapCar(2, 0, 0, false))
	eq(t, d.referenceS, 4000.0, "completa")
	for i := 1; i <= maxLapSamples; i++ {
		step(d, lapCar(2, float64(i), float64(i)*0.2, false), 20000)
	}
	run(d, 20000, lapCar(2, 20000, 3999, false), lapCar(3, 0, 0, false))
	eq(t, d.referenceS, 4000.0, "conservada")
}

func TestDeltaInterpolationNativeAndSuspension(t *testing.T) {
	d := &deltaTracker{}
	step(d, lapCar(0, 100, 0.5, false), 100)
	for _, c := range []*domain.Car{lapCar(1, 0, 0, false), lapCar(1, 100, 0.5, false)} {
		eq(t, step(d, c, 100), f64{}, "sin referencia")
	}
	eq(t, step(d, lapCar(2, 0, 0, false), 100), est(0.0), "salida")
	near(t, step(d, lapCar(2, 50, 0.15, false), 100), -0.1, "interpolado")

	for _, tc := range []struct{ in, want f64 }{{rel(-0.3), rel(-0.3)}, {old(1.0), est(-0.1)}} {
		d = &deltaTracker{}
		reference(d)
		p := domain.Player{DeltaBestS: tc.in}
		d.derive(&p, lapCar(2, 50, 0.15, false), rel(100.0))
		eq(t, p.DeltaBestS, tc.want, "nativo")
	}

	d = &deltaTracker{}
	reference(d)
	eq(t, step(d, lapCar(2, 50, 0.15, true), 100), f64{}, "boxes")
	near(t, step(d, lapCar(2, 60, 0.2, false), 100), -0.1, "la referencia sigue")
	bare := lapCar(2, 50, 0.15, false)
	bare.LapElapsedS = f64{}
	eq(t, step(d, bare, 100), f64{}, "sin señales")
	eq(t, len(d.reference) > 0, true, "conservada")
	d = &deltaTracker{}
	reference(d)
	eq(t, step(d, lapCar(1, 50, 0.2, false), 100), f64{}, "vuelta atrás")
	eq(t, len(d.reference), 0, "vuelta atrás borra")
}

func TestDeltaBestLapWinsAndWrapBeforeTheCounter(t *testing.T) {
	d := &deltaTracker{}
	got := run(d, 100, lapCar(0, 100, 0.5, false), lapCar(1, 0, 0, false), lapCar(1, 100, 1, false),
		lapCar(2, 0, 0, false), lapCar(2, 100, 0.8, false), lapCar(3, 0, 0, false),
		lapCar(3, 100, 1.3, false), lapCar(4, 0, 0, false), lapCar(4, 50, 0.4, false))
	near(t, got, 0, "contra la de 0,8 s")

	d = &deltaTracker{}
	got = run(d, 500, lapCar(0, 500, 0.5, false), lapCar(1, 0, 0, false), lapCar(1, 500, 0.5, false),
		lapCar(1, 5, 0.05, false), lapCar(1, 50, 0.15, false), lapCar(2, 100, 0.2, false), lapCar(2, 250, 0.3, false))
	near(t, got, 0.05, "cruce antes del contador")
	eq(t, len(d.reference), 2, "muestras")
}

func TestDeltaReferences(t *testing.T) {
	me := domain.Car{
		ID: 50, Class: &domain.Class{ID: 1}, ClassPosition: est(uint32(3)), BestLapS: rel(208.0),
		BestSectorsS: []f64{rel(69.0), rel(72.5), est(66.0)}, LapElapsedS: rel(104.0), InPits: rel(false),
	}
	cars := []domain.Car{{ID: 6, Class: &domain.Class{ID: 1}, ClassPosition: est(uint32(1)), BestLapS: rel(206.0)}, me}
	at := func(reference float64) float64 { return 104*(1-reference/208) - 0.2*reference/208 }
	p := domain.Player{Car: 50, DeltaBestS: est(-0.2)}
	deltaReferences(&p, &me, cars)
	near(t, p.DeltaOptimalS, at(207.5), "óptima")
	near(t, p.DeltaLeaderS, at(206), "líder")
	finished := me
	finished.LapElapsedS = rel(207.7)
	p = domain.Player{DeltaBestS: est(-0.3)}
	deltaReferences(&p, &finished, cars)
	near(t, p.DeltaLeaderS, 207.7-206, "en meta")
	pits := me
	pits.InPits = rel(true)
	p = domain.Player{DeltaBestS: est(-0.2)}
	deltaReferences(&p, &pits, cars)
	eq(t, p.DeltaOptimalS, f64{}, "boxes")
}

func fuelStep(f *fuelTracker, level float64, lap uint32, pits bool) domain.Fuel {
	p := domain.Player{Fuel: domain.Fuel{LevelL: rel(level)}}
	f.derive(&p, &domain.Car{Laps: rel(lap), InPits: rel(pits)}, false)
	return p.Fuel
}

func TestFuel(t *testing.T) {
	f := &fuelTracker{}
	fuelStep(f, 100, 0, false)
	eq(t, fuelStep(f, 100, 1, false).PerLapL, f64{}, "sin vueltas cerradas")
	got := fuelStep(f, 96, 2, false)
	eq(t, got.PerLapL, est(4.0), "una vuelta")
	eq(t, got.LapsLeft, est(24.0), "restantes")
	fuelStep(f, 92, 3, false)
	got = fuelStep(f, 89, 4, false)
	near(t, got.PerLapL, 11.0/3, "media de 3")
	near(t, got.LapsLeft, 89/(11.0/3), "restantes")

	f = &fuelTracker{}
	fuelStep(f, 100, 1, false)
	eq(t, fuelStep(f, 98, 2, false).PerLapL, f64{}, "primera parcial")
	eq(t, fuelStep(f, 94, 3, false).PerLapL, est(4.0), "completa")

	f = &fuelTracker{} // repostaje
	fuelStep(f, 100, 0, false)
	fuelStep(f, 100, 1, false)
	fuelStep(f, 96, 2, false)
	fuelStep(f, 100, 2, false)
	fuelStep(f, 95, 3, false)
	eq(t, fuelStep(f, 80, 4, false).PerLapL, est(9.5), "sin la repostada")

	f = &fuelTracker{} // boxes
	fuelStep(f, 100, 0, false)
	fuelStep(f, 100, 1, false)
	fuelStep(f, 99, 1, true)
	eq(t, fuelStep(f, 95, 2, false).PerLapL, f64{}, "boxes")
	eq(t, fuelStep(f, 91, 3, false).PerLapL, est(4.0), "siguiente")

	f = &fuelTracker{} // nativos y salto
	fuelStep(f, 100, 0, false)
	fuelStep(f, 100, 1, false)
	p := domain.Player{Fuel: domain.Fuel{LevelL: rel(96.0), PerLapL: rel(2.5), LapsLeft: rel(40.0)}}
	f.derive(&p, &domain.Car{Laps: rel(uint32(2)), InPits: rel(false)}, false)
	eq(t, p.Fuel.PerLapL, rel(2.5), "nativo")
	eq(t, p.Fuel.LapsLeft, rel(40.0), "nativo")
	f = &fuelTracker{}
	fuelStep(f, 100, 1, false)
	eq(t, fuelStep(f, 90, 4, false).PerLapL, f64{}, "salto de vueltas")
}

func TestFuelHistory(t *testing.T) {
	f := &fuelTracker{}
	level := 200.0
	fuelStep(f, level, 0, false)
	fuelStep(f, level, 1, false)
	var got domain.Fuel
	for lap := uint32(1); lap <= 12; lap++ {
		level -= float64(lap)
		got = fuelStep(f, level, lap+1, false)
	}
	var want [10]domain.FuelLap
	for i := range want {
		want[i] = domain.FuelLap{Lap: uint32(i + 3), Liters: float64(i + 3), Ok: true}
	}
	eq(t, got.History, want, "diez últimas")
	eq(t, got.PerLapL, est(11.0), "media de tres")
	f.invalidate()
	eq(t, fuelStep(f, level, 20, false).History, want, "invalidar conserva")
	f.reset()
	eq(t, fuelStep(f, 200, 0, false).History, [10]domain.FuelLap{}, "reset descarta")
}

func TestEnergy(t *testing.T) {
	f := &fuelTracker{}
	p := domain.Player{Fuel: domain.Fuel{LevelL: rel(50.0)}}
	feed := func(lap uint32, energy float64, pits bool) {
		p.Fuel.Energy, p.Fuel.EnergyPerLap = rel(energy), f64{}
		f.deriveEnergy(&p, &domain.Car{Laps: rel(lap), InPits: rel(pits)}, false)
	}
	feed(1, 1, false)
	feed(2, 0.9, false)
	feed(2, 0.85, false)
	feed(3, 0.8, false)
	near(t, p.Fuel.EnergyPerLap, 0.1, "vueltas completas")
	eq(t, p.Fuel.LevelL, rel(50.0), "no mezcla litros")
	p.Fuel.Energy, p.Fuel.EnergyPerLap = old(0.8), f64{}
	f.deriveEnergy(&p, &domain.Car{Laps: rel(uint32(3)), InPits: rel(false)}, false)
	eq(t, p.Fuel.EnergyPerLap, f64{}, "nivel caducado")
	f.reset()
	feed(1, 0.8, false)
	feed(2, 0.7, false)
	feed(2, 0.9, true)
	feed(3, 0.8, false)
	eq(t, p.Fuel.EnergyPerLap, f64{}, "repostaje")
}

func TestStint(t *testing.T) {
	s := &stintTracker{}
	feed := func(p domain.Player, laps uint32, pits bool, distance, elapsed float64) domain.Player {
		session := domain.Session{ElapsedS: rel(elapsed), TrackLengthM: rel(10000.0)}
		s.derive(&p, &domain.Car{Laps: rel(laps), InPits: rel(pits), LapDistanceM: rel(distance)}, &session, option{float64(laps) + distance/10000, true}, 0)
		return p
	}
	level := func(l float64) domain.Player { return domain.Player{Fuel: domain.Fuel{LevelL: rel(l)}} }
	eq(t, feed(level(50), 10, false, 100, 2000).Stint.Laps, domain.Quality[uint32]{}, "sin salida de boxes")
	var added f64
	for _, l := range []float64{50, 65, 80} {
		added = feed(level(l), 10, true, 9900, 2100).PitService.RefuelAddedL
	}
	eq(t, added, est(30.0), "cargados")
	eq(t, feed(level(80), 10, false, 50, 2130).Stint.Laps, est(uint32(0)), "stint nuevo")
	p := feed(level(79), 11, false, 100, 2300)
	eq(t, p.Stint.Laps, est(uint32(1)), "vueltas")
	eq(t, p.Stint.ElapsedS, est(170.0), "tiempo")
	p = feed(level(78), 11, false, 2500, 2350)
	near(t, p.Fuel.LapProjectionL, 1/0.24, "previsto: 1 L en los 2400 m medidos")
	eq(t, p.PitService.RefuelAddedL, f64{}, "fuera de boxes")

	s = &stintTracker{}
	native := level(90)
	native.Stint.Laps = rel(uint32(7))
	p = feed(native, 0, false, 10, 5)
	eq(t, p.Stint.Laps, rel(uint32(7)), "nativo")
	eq(t, p.Stint.ElapsedS, est(0.0), "la sesión abre el stint")
}

func TestTrend(t *testing.T) {
	var photo func(uint32, ...domain.Car) []domain.Car
	feed := func(lap uint32, gaps ...float64) []domain.Car {
		var cars []domain.Car
		for i, g := range gaps {
			cars = append(cars, domain.Car{ID: domain.CarID(i + 2), RelativeS: rel(g)})
		}
		return photo(lap, cars...)
	}
	photo = trendFeed()
	feed(5, 3, -2)
	eq(t, feed(5, 2.5, -2.2)[1].RelativeTrendSPerLap, f64{}, "misma vuelta")
	next := feed(6, 2.4, -2.5)
	near(t, next[1].RelativeTrendSPerLap, -0.6, "se acerca")
	near(t, next[2].RelativeTrendSPerLap, 0.5, "se aleja por detrás")
	eq(t, feed(6, 2, -2.4)[1].RelativeTrendSPerLap, next[1].RelativeTrendSPerLap, "se mantiene")
	passed := feed(6, -0.5, -2.4)
	eq(t, passed[1].RelativeTrendSPerLap, f64{}, "adelantado: se borra en el acto")
	eq(t, feed(6, 0.5, -2.4)[1].RelativeTrendSPerLap, f64{}, "y no vuelve")
	eq(t, feed(7, 0.6, -2.4)[1].RelativeTrendSPerLap, f64{}, "sin referencia entera")
	near(t, feed(8, 0.8, -2.4)[1].RelativeTrendSPerLap, 0.2, "otra vez")
	for _, lap := range []uint32{3, 7} {
		photo = trendFeed()
		feed(5, 10)
		eq(t, feed(lap, 4)[1].RelativeTrendSPerLap, f64{}, "salto")
		eq(t, feed(lap+1, 3)[1].RelativeTrendSPerLap, est(-1.0), "siguiente")
	}
}

func TestSituation(t *testing.T) {
	photo := func(at int, pit domain.Quality[bool], speed f64) *domain.Snapshot {
		s := &domain.Snapshot{State: domain.State{
			SourceState: domain.SourceStateLive,
			Player:      &domain.Player{Car: 1, Telemetry: domain.Telemetry{SpeedMps: speed}},
			Cars:        []domain.Car{{ID: 1, InPits: pit}},
		}}
		s.Origin.ReceivedAt = ms(at)
		return s
	}
	const unknown, track, garage, paused, replay = domain.DrivingSituationUnknown, domain.DrivingSituationOnTrack,
		domain.DrivingSituationGarage, domain.DrivingSituationPaused, domain.DrivingSituationReplay
	tr := &situation{}
	for _, tc := range []struct {
		at             int
		evidence, want domain.DrivingSituation
	}{
		{0, garage, unknown}, {249, garage, unknown}, {250, garage, garage}, {251, track, track},
		{252, garage, track}, {501, garage, track}, {502, garage, garage},
	} {
		s := photo(tc.at, rel(true), rel(0.0))
		s.State.DrivingSituation = tc.evidence
		tr.update(s)
		eq(t, s.State.DrivingSituation, tc.want, "garaje")
	}
	for _, pit := range []domain.Quality[bool]{{}, old(true), est(true)} {
		s := photo(503, pit, rel(0.0))
		tr.update(s)
		eq(t, s.State.DrivingSituation, unknown, "sin evidencia")
	}
	tr = &situation{}
	for _, at := range []int{0, 250, 500} {
		s := photo(at, rel(true), rel(0.0))
		s.State.Player.PitStopStopped = rel(true)
		tr.update(s)
		eq(t, s.State.DrivingSituation, unknown, "parada no es garaje")
	}
	tr = &situation{}
	for _, tc := range []struct {
		at     int
		source domain.SourceState
		want   domain.DrivingSituation
	}{{0, domain.SourceStatePaused, unknown}, {250, domain.SourceStatePaused, paused}, {251, domain.SourceStateStale, unknown}} {
		s := photo(tc.at, domain.Quality[bool]{}, f64{})
		s.State.SourceState = tc.source
		tr.update(s)
		eq(t, s.State.DrivingSituation, tc.want, "pausa")
	}
	s := photo(300, rel(false), rel(20.0))
	s.Origin.Source.Kind = domain.SourceKindReplay
	tr.update(s)
	eq(t, s.State.DrivingSituation, track, "grabación no es replay del juego")
	for _, at := range []int{400, 650} {
		s.Origin.ReceivedAt, s.State.DrivingSituation = ms(at), replay
		tr.update(s)
	}
	eq(t, s.State.DrivingSituation, replay, "replay")
	tr.reset()
	s.Origin.ReceivedAt = 0
	tr.update(s)
	eq(t, s.State.DrivingSituation, unknown, "reset")
}
