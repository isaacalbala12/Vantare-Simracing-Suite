package core

// Una prueba por regla del núcleo que, rota, no hacía fallar nada más.

import (
	"testing"
	"time"

	"vantare/core/internal/domain"
)

// warm deja trabajando combustible, energía, delta, stint y tendencia: vueltas
// de 100 m y la foto parada a media vuelta 2.
func warm(t *testing.T) (*Core, *domain.Observation) {
	t.Helper()
	c := New(1)
	var o *domain.Observation
	for i, p := range []struct {
		lap                              uint32
		level, energy, distance, elapsed float64
	}{
		{0, 100, 1, 99, 0.5}, {1, 100, 1, 1, 0}, {1, 99, 0.975, 50, 0.25}, {1, 98, 0.95, 99, 0.5},
		{2, 96, 0.9, 1, 0}, {2, 95, 0.87, 50, 0.15},
	} {
		o = lapPhoto(ms(100*i), p.lap, p.level, p.distance, p.elapsed)
		o.State.Player.Fuel.Energy = rel(p.energy)
		o.State.Cars[0].RelativeS = rel(5 - float64(p.lap))
		o.State.Session.ElapsedS = rel(0.1 * float64(i))
		observe(t, c, o)
	}
	return c, o
}

type memory struct{ fuel, energy, delta, stint, trend bool }

func memoryOf(c *Core) memory {
	s := &c.snapshot().State
	p := s.Player
	return memory{
		fuel:   current(p.Fuel.PerLapL),
		energy: current(p.Fuel.EnergyPerLap),
		delta:  current(p.DeltaBestS),
		stint:  current(p.Stint.Laps),
		trend:  current(s.Cars[0].RelativeTrendSPerLap),
	}
}

func later(t *testing.T, c *Core, o *domain.Observation) {
	t.Helper()
	o.Origin.ReceivedAt += ms(100)
	o.Origin.SourceTime += ms(100)
	observe(t, c, o)
}

func TestANewSessionForgetsEveryTracker(t *testing.T) {
	c, o := warm(t)
	later(t, c, o)
	eq(t, memoryOf(c), memory{true, true, true, true, true}, "misma sesión")
	o.State.Session.ID++
	later(t, c, o)
	eq(t, memoryOf(c), memory{}, "sesión nueva")
}

func TestWithoutPlayerOrCarTheOpenLapIsLost(t *testing.T) {
	for _, tc := range []struct {
		name      string
		interrupt func(*domain.Observation)
		lost      bool
	}{
		{"seguido", func(*domain.Observation) {}, false},
		{"sin jugador", func(o *domain.Observation) { o.State.Player = nil }, true},
		{"sin su coche", func(o *domain.Observation) { o.State.Cars = o.State.Cars[:1] }, true},
	} {
		c := New(1)
		feed := func(i int, lap uint32, level float64, change func(*domain.Observation)) {
			o := lapPhoto(ms(100*i), lap, level, 50, 1)
			o.State.Player.Fuel.Energy = rel(level / 100)
			change(o)
			observe(t, c, o)
		}
		same := func(*domain.Observation) {}
		feed(0, 0, 100, same)
		feed(1, 1, 100, same)
		feed(2, 1, 98, tc.interrupt)
		feed(3, 2, 96, same)
		fuel := c.snapshot().State.Player.Fuel
		eq(t, current(fuel.PerLapL), !tc.lost, tc.name+" combustible")
		eq(t, current(fuel.EnergyPerLap), !tc.lost, tc.name+" energía")
	}
}

func TestPausedPhotosDoNotFeedTrackers(t *testing.T) {
	c := New(1)
	observe(t, c, lapPhoto(0, 0, 100, 50, 1))
	observe(t, c, lapPhoto(ms(100), 1, 100, 0, 0))
	paused := lapPhoto(ms(200), 3, 10, 0, 0) // un salto que rompería la medida
	paused.State.SourceState = domain.SourceStatePaused
	observe(t, c, paused)
	observe(t, c, lapPhoto(ms(300), 2, 96, 0, 0))
	eq(t, c.snapshot().State.Player.Fuel.PerLapL, est(4.0), "la pausa no cuenta")
}

func TestSanitizeAtTheCoreBoundary(t *testing.T) {
	gone := f64{}
	for _, tc := range []struct {
		name  string
		field func(*domain.State) *f64
		value float64
	}{
		{"última vuelta NaN", func(s *domain.State) *f64 { return &s.Cars[0].LastLapS }, nan},
		{"nivel NaN", func(s *domain.State) *f64 { return &s.Player.Fuel.LevelL }, nan},
		{"velocidad -1", func(s *domain.State) *f64 { return &s.Player.Telemetry.SpeedMps }, -1},
		{"acelerador NaN", func(s *domain.State) *f64 { return &s.Player.Telemetry.Throttle }, nan},
		{"delta nativo NaN", func(s *domain.State) *f64 { return &s.Player.DeltaBestS }, nan},
		{"pista infinita", func(s *domain.State) *f64 { return &s.Session.TrackLengthM }, inf},
	} {
		o := observation(0, 0, 0.5)
		*tc.field(&o.State) = rel(tc.value)
		c := New(1)
		observe(t, c, o)
		eq(t, *tc.field(&c.snapshot().State), gone, tc.name)
	}
}

func TestDeltaLineCrossingAndClock(t *testing.T) {
	// Un salto de contador desde media vuelta no abre una vuelta válida.
	d := &deltaTracker{}
	run(d, 1000, lapCar(0, 500, 50, false), lapCar(1, 0, 0, false), lapCar(1, 500, 50, false),
		lapCar(1, 990, 99, false), lapCar(2, 0, 0, false))
	eq(t, len(d.reference), 0, "sin cruce observado")

	// En una pista corta, caer menos de 100 m es un retroceso, no la meta.
	d = &deltaTracker{}
	run(d, 100, lapCar(0, 99, 9, false), lapCar(1, 0, 0, false), lapCar(1, 100, 10, false),
		lapCar(1, 1, 0.1, false), lapCar(2, 2, 0.2, false))
	eq(t, len(d.reference), 0, "retroceso")

	// Cobertura: la última muestra tiene que llegar al 98 %.
	d = &deltaTracker{}
	run(d, 100, lapCar(0, 100, 9, false), lapCar(1, 0, 0, false), lapCar(1, 60, 6, false),
		lapCar(1, 99, 6.05, false), lapCar(2, 0, 0, false))
	eq(t, len(d.reference), 0, "cobertura")

	// Un reloj de vuelta que retrocede se ignora entero.
	d = &deltaTracker{}
	run(d, 100, lapCar(0, 100, 20, false), lapCar(1, 0, 0, false), lapCar(1, 30, 10, false),
		lapCar(1, 60, 5, false), lapCar(1, 40, 11, false), lapCar(1, 100, 20, false), lapCar(2, 0, 0, false))
	eq(t, d.referenceS, 20.0, "reloj atrás")
}

func TestDeltaSamplingAndReplacement(t *testing.T) {
	// Muestras cada 0,1 s: la curva se conserva.
	d := &deltaTracker{}
	got := run(d, 100, lapCar(0, 100, 1, false), lapCar(1, 0, 0, false), lapCar(1, 10, 0.2, false),
		lapCar(1, 100, 1, false), lapCar(2, 0, 0, false), lapCar(2, 10, 0.2, false))
	near(t, got, 0, "muestreo")

	// Parado en 50 m: cuenta la última lectura de esa distancia.
	d = &deltaTracker{}
	got = run(d, 100, lapCar(0, 100, 4, false), lapCar(1, 0, 0, false), lapCar(1, 50, 1, false),
		lapCar(1, 50, 3, false), lapCar(1, 100, 4, false), lapCar(2, 0, 0, false), lapCar(2, 50, 3, false))
	near(t, got, 0, "misma distancia")
}

func TestDeltaReferencesUseOwnClassAndNativeValuesWin(t *testing.T) {
	me := domain.Car{
		ID: 1, Class: &domain.Class{ID: 1}, BestLapS: rel(100.0), LapElapsedS: rel(50.0),
		BestSectorsS: []f64{rel(30.0), rel(30.0), rel(30.0)},
	}
	leader := func(class domain.ClassID, best float64) domain.Car {
		return domain.Car{Class: &domain.Class{ID: class}, ClassPosition: rel(uint32(1)), BestLapS: rel(best)}
	}
	cars := []domain.Car{leader(2, 80), leader(1, 90), me}
	p := domain.Player{DeltaBestS: est(0.0)}
	deltaReferences(&p, &me, cars)
	near(t, p.DeltaLeaderS, 50*(1-0.9), "líder de mi clase")
	p = domain.Player{DeltaBestS: est(0.0), DeltaOptimalS: rel(7.0), DeltaLeaderS: rel(8.0)}
	deltaReferences(&p, &me, cars)
	eq(t, p.DeltaOptimalS, rel(7.0), "óptima nativa")
	eq(t, p.DeltaLeaderS, rel(8.0), "líder nativo")
	me.BestSectorsS = []f64{rel(30.0), {}, rel(30.0)}
	p = domain.Player{DeltaBestS: est(0.0)}
	deltaReferences(&p, &me, cars)
	eq(t, p.DeltaOptimalS, f64{}, "falta un sector")
}

func TestDeriveBoundaries(t *testing.T) {
	s := domain.State{Player: &domain.Player{Car: 1}, Cars: []domain.Car{
		{ID: 1, Laps: rel(uint32(1)), LapDistanceM: rel(10.0), TrackTimeS: rel(5.0), BestLapS: rel(100.0), LastLapS: rel(30.0)},
		{ID: 2, Laps: rel(uint32(1)), LapDistanceM: rel(1000.0), TrackTimeS: rel(65.0)},
	}}
	s.Session.TrackLengthM = rel(1000.0)
	derive(&s)
	eq(t, s.Cars[1].RelativeLaps, domain.Quality[int32]{}, "distancia igual a la longitud")
	eq(t, s.Cars[1].RelativeS, est(-1.0), "sin estimada, fracción de vuelta por la mejor, no por la última")
}

func TestFuelBoundaries(t *testing.T) {
	// Repostar 1 L invalida la vuelta.
	f := &fuelTracker{}
	fuelStep(f, 50, 0, false)
	fuelStep(f, 50, 1, false)
	fuelStep(f, 51, 1, false)
	eq(t, fuelStep(f, 48, 2, false).PerLapL, f64{}, "repostaje pequeño")

	// Un nivel por encima de la capacidad no es una medida.
	f = &fuelTracker{}
	over := func(level float64, lap uint32) f64 {
		p := domain.Player{Fuel: domain.Fuel{LevelL: rel(level), CapacityL: rel(90.0)}}
		f.derive(&p, &domain.Car{Laps: rel(lap), InPits: rel(false)}, false)
		return p.Fuel.PerLapL
	}
	over(80, 0)
	over(80, 1)
	over(95, 1)
	eq(t, over(76, 2), f64{}, "sobre la capacidad")

	// Una vuelta sin consumo no entra en la media.
	f = &fuelTracker{}
	fuelStep(f, 50, 0, false)
	fuelStep(f, 50, 1, false)
	eq(t, fuelStep(f, 50, 2, false).PerLapL, f64{}, "consumo cero")

	// La energía por vuelta nativa gana.
	f = &fuelTracker{}
	energy := func(e float64, lap uint32, native f64) f64 {
		p := domain.Player{Fuel: domain.Fuel{Energy: rel(e), EnergyPerLap: native}}
		f.deriveEnergy(&p, &domain.Car{Laps: rel(lap), InPits: rel(false)}, false)
		return p.Fuel.EnergyPerLap
	}
	energy(1, 0, f64{})
	energy(1, 1, f64{})
	eq(t, energy(0.9, 2, rel(0.5)), rel(0.5), "energía nativa")
}

func TestStintBoundaries(t *testing.T) {
	s := &stintTracker{}
	feed := func(laps uint32, pits domain.Quality[bool], level, distance, elapsed float64) domain.Player {
		p := domain.Player{Fuel: domain.Fuel{LevelL: rel(level)}}
		session := domain.Session{ElapsedS: rel(elapsed), TrackLengthM: rel(1000.0)}
		s.derive(&p, &domain.Car{Laps: rel(laps), InPits: pits, LapDistanceM: rel(distance)}, &session, option{float64(laps) + distance/1000, true}, 0)
		return p
	}
	in, out := rel(true), rel(false)
	feed(3, in, 50, 0, 100)
	feed(3, domain.Quality[bool]{}, 50, 0, 110) // una foto sin el dato de boxes
	eq(t, feed(3, out, 50, 0, 120).Stint.Laps, est(uint32(0)), "la salida se sigue viendo")
	eq(t, feed(3, out, 49, 50, 90).Stint.ElapsedS, est(0.0), "nunca negativo")
	eq(t, current(feed(3, out, 48.9, 50, 130).Fuel.LapProjectionL), false, "menos del 10 % de vuelta")
	feed(3, out, 60, 200, 140) // repostaje: la vuelta se reabre
	near(t, feed(3, out, 59, 500, 150).Fuel.LapProjectionL, 1/0.3, "desde el repostaje: 1 L en los 300 m medidos")
	feed(3, in, 59, 0, 160)
	eq(t, feed(3, in, 59, 0, 170).PitService.RefuelAddedL, f64{}, "parado no es repostar")
}

// trendFeed pasa relativos con el jugador (coche 1) cruzando meta cada vez que
// cambia de vuelta.
func trendFeed() func(lap uint32, cars ...domain.Car) []domain.Car {
	g := &progress{player: 1, cars: map[domain.CarID]*track{}}
	for id := range domain.CarID(8) {
		g.cars[id+1] = &track{}
	}
	return func(lap uint32, cars ...domain.Car) []domain.Car {
		me := g.cars[1]
		me.crossed, me.high = int(lap) != me.high, int(lap)
		all := append([]domain.Car{{ID: 1}}, cars...)
		g.trends(all, 1)
		return all
	}
}

func TestTrendNativeWinsAndAMissingRivalIsForgotten(t *testing.T) {
	photo := trendFeed()
	feed := func(lap uint32, gap f64, native f64) domain.Car {
		return photo(lap, domain.Car{ID: 2, RelativeS: gap, RelativeTrendSPerLap: native})[1]
	}
	feed(1, rel(5.0), f64{})
	eq(t, feed(2, rel(4.0), rel(9.0)).RelativeTrendSPerLap, rel(9.0), "nativa")
	feed(3, f64{}, f64{}) // el rival no está en esta meta
	eq(t, feed(4, rel(2.0), f64{}).RelativeTrendSPerLap, f64{}, "sin medida anterior")
}

func TestSituationClockAndSpeed(t *testing.T) {
	at := func(tr *situation, when int, evidence domain.DrivingSituation, speed f64) domain.DrivingSituation {
		s := &domain.Snapshot{State: domain.State{
			SourceState: domain.SourceStateLive, DrivingSituation: evidence,
			Player: &domain.Player{Car: 1, Telemetry: domain.Telemetry{SpeedMps: speed}},
			Cars:   []domain.Car{{ID: 1, InPits: rel(true)}},
		}}
		s.Origin.ReceivedAt = ms(when)
		tr.update(s)
		return s.State.DrivingSituation
	}
	const unknown, track, garage = domain.DrivingSituationUnknown, domain.DrivingSituationOnTrack, domain.DrivingSituationGarage
	for name, next := range map[string]int{"reloj atrás": 100, "hueco": 800} {
		tr := &situation{}
		at(tr, 0, garage, f64{})
		eq(t, at(tr, 250, garage, f64{}), garage, name+" confirmado")
		eq(t, at(tr, next, garage, f64{}), unknown, name+" reinicia")
	}
	eq(t, at(&situation{}, 0, unknown, rel(0.6)), track, "rodando")
	eq(t, at(&situation{}, 0, unknown, rel(0.5)), unknown, "umbral")
}

func TestFreshnessReasonsAndSources(t *testing.T) {
	c := New(1)
	o := observation(0, 0, 0.5)
	o.State.SourceState = domain.SourceStateStale
	observe(t, c, o)
	eq(t, c.FreshnessReason(), domain.ReasonAdapterStaleWithAdvance.Text(), "con avance")
	o.Origin.ReceivedAt = ms(100)
	observe(t, c, o)
	eq(t, c.FreshnessReason(), domain.ReasonAdapterStale.Text(), "sin avance")

	c = New(1)
	paused := observation(0, 0, 0.5)
	paused.State.SourceState = domain.SourceStatePaused
	observe(t, c, paused)
	c.Tick(ms(500))
	eq(t, c.FreshnessReason(), domain.ReasonPauseSilence.Text(), "silencio en pausa")

	// Perder el reloj de la fuente cuenta como avance aunque la última marca fuese 0.
	c = New(1)
	observe(t, c, observation(0, 0, 0.5))
	lost := observation(time.Second, 0, 0.5)
	lost.Origin.HasSourceTime = false
	observe(t, c, lost)
	eq(t, c.snapshot().State.SourceState, domain.SourceStateLive, "sin reloj de fuente")
}

func TestObserveSatisfiesAPendingDemand(t *testing.T) {
	c := New(1)
	observe(t, c, observation(0, 0, 0.5))
	c.SetDemandMask(1)
	observe(t, c, observation(ms(10), ms(10), 0.5))
	if err := c.Step(&script{}, ms(20)); err != nil {
		t.Fatal(err)
	}
	eq(t, c.snapshot().Sequence, 2, "sin revisión de más")
}

func TestFrozenPlayerRetention(t *testing.T) {
	photo := func(at int, throttle f64, level domain.Capability, session domain.SessionID) *domain.Observation {
		o := observation(ms(at), ms(at), 0)
		o.State.Session.ID = session
		o.State.Player.Telemetry.Throttle = throttle
		caps := &o.State.Capabilities
		caps.DriverInputs, caps.Powertrain, caps.Fuel, caps.Delta, caps.Damage = level, level, level, level, level
		return o
	}
	pause := func(c *Core, o *domain.Observation) *domain.State {
		o.State.SourceState = domain.SourceStatePaused
		observe(t, c, o)
		return &c.snapshot().State
	}
	five := func(s *domain.State) [5]domain.Capability {
		caps := s.Capabilities
		return [5]domain.Capability{caps.DriverInputs, caps.Powertrain, caps.Fuel, caps.Delta, caps.Damage}
	}
	all := func(v domain.Capability) [5]domain.Capability { return [5]domain.Capability{v, v, v, v, v} }

	c := New(1)
	observe(t, c, photo(0, rel(0.5), domain.CapabilityFresh, 1))
	observe(t, c, photo(100, old(0.9), domain.CapabilityWithData, 1))
	s := pause(c, photo(200, rel(0.1), domain.CapabilitySupported, 1))
	eq(t, s.Player.Telemetry.Throttle, rel(0.5), "jugador")
	eq(t, five(s), all(domain.CapabilityFresh), "capacidades")

	// El jugador de otra sesión no se hereda.
	c = New(1)
	observe(t, c, photo(0, rel(0.5), domain.CapabilityFresh, 1))
	observe(t, c, photo(100, old(0.9), domain.CapabilityWithData, 2))
	s = pause(c, photo(200, rel(0.1), domain.CapabilitySupported, 2))
	eq(t, s.Player.Telemetry.Throttle, old(0.9), "otra sesión")
}

func TestThePhotoBeforeThePauseSurvivesOtherPublications(t *testing.T) {
	c := New(1)
	observe(t, c, observation(0, 0, 0.5))
	for i, state := range []domain.SourceState{domain.SourceStateStale, domain.SourceStateWaiting, domain.SourceStateStale, domain.SourceStateWaiting} {
		o := observation(ms(10*(i+1)), ms(10*(i+1)), 0.9)
		o.State.SourceState = state
		observe(t, c, o)
	}
	pause := observation(ms(100), ms(100), 0.1)
	pause.State.SourceState = domain.SourceStatePaused
	observe(t, c, pause)
	eq(t, c.snapshot().State.Player.Telemetry.Throttle, rel(0.5), "última viva")
}

func TestLatestWaitsForTheSwap(t *testing.T) {
	c := New(1)
	r := c.Subscribe()
	c.mu.Lock()
	done := make(chan struct{})
	go func() {
		defer close(done)
		var photo domain.Photo
		r.Latest(&photo)
	}()
	select {
	case <-done:
		t.Error("lee mientras se cambia la publicada")
	case <-time.After(ms(50)):
	}
	c.mu.Unlock()
	<-done
}

// Cerrar el lector o el núcleo suelta a quien espera en Wake, en cualquier
// orden y repetido.
func TestCloseReleasesWaiters(t *testing.T) {
	for name, stop := range map[string]func(*Core, *Reader){
		"lector":          func(_ *Core, r *Reader) { r.Close(); r.Close() },
		"núcleo":          func(c *Core, _ *Reader) { c.Close(); c.Close() },
		"lector y núcleo": func(c *Core, r *Reader) { r.Close(); c.Close() },
		"núcleo y lector": func(c *Core, r *Reader) { c.Close(); r.Close() },
	} {
		c := New(1)
		r := c.Subscribe()
		<-r.Wake()
		done := make(chan struct{})
		go func() {
			defer close(done)
			for range r.Wake() {
			}
		}()
		stop(c, r)
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: la goroutine sigue bloqueada", name)
		}
		observe(t, c, observation(0, 0, 0.5)) // publicar después no entra en pánico
	}
	c := New(1)
	c.Close()
	r := c.Subscribe()
	<-r.Wake()
	if _, open := <-r.Wake(); open {
		t.Fatal("suscripción tras cerrar")
	}
}
