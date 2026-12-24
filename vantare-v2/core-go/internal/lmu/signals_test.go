package lmu

import (
	"encoding/binary"
	"math"
	"slices"
	"testing"
	"time"

	"vantare/core/internal/core"
	"vantare/core/internal/domain"
)

const (
	playerTelemetry = telemetryBase + 43*telemetryStride
	track1420       = "lmu-1.4.2.0-track-fixture.bin"
)

func real44(t testing.TB) []byte { return fixture(t, fixtureRoot+"lmu-fixture.bin") }

func put64(b []byte, at int, v float64) { binary.LittleEndian.PutUint64(b[at:], math.Float64bits(v)) }
func put32(b []byte, at int, v int32)   { binary.LittleEndian.PutUint32(b[at:], uint32(v)) }

func ms(v int) time.Duration { return time.Duration(v) * time.Millisecond }

func see(t testing.TB, tr *translator, b []byte, build string, at time.Duration) domain.Observation {
	t.Helper()
	o, err := tr.observe(b, build, at)
	if err != nil {
		t.Fatal(err)
	}
	return o
}

func once(t testing.TB, b []byte) domain.State {
	t.Helper()
	return see(t, &translator{}, b, "1.3.0.0", 0).State
}

func same[T comparable](t testing.TB, what string, got, want T) {
	t.Helper()
	if got != want {
		t.Errorf("%s: %+v, esperado %+v", what, got, want)
	}
}

func near(t testing.TB, what string, got domain.Quality[float64], want float64) {
	t.Helper()
	if got.Level != domain.QualityReliable || !(math.Abs(got.Value-want) < 1e-9) {
		t.Errorf("%s: %+v, esperado %v", what, got, want)
	}
}

func unavailable[T any](t testing.TB, what string, q domain.Quality[T]) {
	t.Helper()
	if has(q) {
		t.Errorf("%s: %+v, esperado sin dato", what, q)
	}
}

func scoringOfPlayer(t testing.TB, b []byte) int {
	t.Helper()
	for i := range 44 {
		if row := scoringBase + i*scoringStride; b[row+196] == 1 {
			return row
		}
	}
	t.Fatal("sin jugador")
	return 0
}

func TestImolaExplicitZerosOnlyForTheCurrentSession(t *testing.T) {
	var tr translator
	see(t, &tr, real44(t), "1.3.0.0", 0)
	var c cache
	if err := c.acceptSession(fixture(t, runtimeFixtures+"lmu-imola-2026-10-16/sessionInfo.json"), 0); err != nil {
		t.Fatal(err)
	}
	f := tr.frame
	f.track, f.weather = "Autodromo Enzo e Dino Ferrari", domain.Weather{}
	read := func(f frame, now, floor time.Duration, stale bool) domain.Weather {
		info, fresh := c.sessionFor(now, floor)
		if !fresh {
			info = nil
		}
		return observedWeather(&f, info, stale)
	}
	current := read(f, 0, 0, false)
	same(t, "viento", current.WindSpeedMps, domain.Reliable(0.0))
	same(t, "mojado", current.TrackWetness, domain.Reliable(0.0))
	unavailable(t, "dirección", current.WindDirectionRad)
	unavailable(t, "presión", current.PressurePa)
	stale := read(f, 0, 0, true)
	same(t, "viento caducado", stale.WindSpeedMps, domain.Stale(0.0))
	same(t, "mojado caducado", stale.TrackWetness, domain.Stale(0.0))
	same(t, "TTL", read(f, 3*time.Second, 0, false), domain.Weather{})
	same(t, "otra sesión", read(f, 0, 1, false), domain.Weather{})
	for name, edit := range map[string]func(*frame){
		"otro circuito": func(f *frame) { f.track = "Otro circuito" },
		"otro tipo":     func(f *frame) { f.kind = race },
		"sin coches":    func(f *frame) { f.count = 0 },
	} {
		other := f
		edit(&other)
		same(t, name, read(other, 0, 0, false), domain.Weather{})
	}
}

func TestGarageIsExplicitNotPitState(t *testing.T) {
	raw := real44(t)
	same(t, "cero legado", once(t, raw).DrivingSituation, domain.DrivingSituationUnknown)
	row := scoringOfPlayer(t, raw)
	b := slices.Clone(raw)
	put64(b, playerTelemetry+12, 1)
	put32(b, 1696, 10)
	b[row+198] = 1
	clear(b[playerTelemetry+184 : playerTelemetry+208])
	for _, pit := range []byte{0, 3} {
		b[row+457] = pit
		for garage, want := range []domain.DrivingSituation{domain.DrivingSituationOnTrack, domain.DrivingSituationGarage, domain.DrivingSituationUnknown} {
			b[row+507] = byte(garage)
			var tr translator
			first := see(t, &tr, b, "1.3.0.0", 0)
			same(t, "situación", first.State.DrivingSituation, want)
			same(t, "carrera", first.State.Session.Kind, domain.Reliable(domain.SessionKind{Tag: domain.SessionKindRace}))
			same(t, "parado", first.State.Player.Telemetry.SpeedMps, domain.Reliable(0.0))
			c := core.New(1562)
			second := see(t, &tr, b, "1.3.0.0", ms(250))
			if err := c.Observe(&first); err != nil {
				t.Fatal(err)
			}
			if err := c.Observe(&second); err != nil {
				t.Fatal(err)
			}
			situation := latestPhoto(c).State.DrivingSituation
			if garage != 2 {
				same(t, "núcleo", situation, want)
			}
			same(t, "fuera de pista", situation.OffTrack(), garage == 1)
			c.Close()
			same(t, "caducado", see(t, &tr, b, "1.3.0.0", ms(500)).State.DrivingSituation, domain.DrivingSituationUnknown)
		}
	}
}

func TestScoringGapsOnlyDescribeRaceOrder(t *testing.T) {
	for _, number := range []int32{1, 5, 9, 0, 10} {
		b := real44(t)
		put32(b, 1696, number)
		var tr translator
		for _, now := range []time.Duration{0, ms(500)} {
			car := see(t, &tr, b, "1.3.0.0", now).State.Cars[0]
			if number != 10 {
				unavailable(t, "líder", car.GapLeader)
				unavailable(t, "delante", car.GapAhead)
				continue
			}
			want := domain.FromSource(domain.GapTime(82.5753402709961), true, now > 0)
			same(t, "gap de carrera", car.GapLeader, want)
		}
	}
}

func TestVelocityRotatesIntoPoseAxesAndPenaltiesArePending(t *testing.T) {
	same(t, "cero nativo", once(t, real44(t)).Cars[0].PendingPenalties, domain.Reliable(uint32(0)))
	b := real44(t)
	// Rotación de 90°: local +x -> mundo -z, local +z -> mundo +x.
	for i, v := range []float64{0, 0, 1, 0, 1, 0, -1, 0, 0} {
		put64(b, scoringBase+336+i*8, v)
	}
	for i, v := range []float64{2, 3, 40} {
		put64(b, scoringBase+288+i*8, v)
	}
	binary.LittleEndian.PutUint16(b[scoringBase+194:], 3)
	var tr translator
	first := see(t, &tr, b, "1.3.0.0", 0).State
	same(t, "velocidad", first.Cars[0].VelocityMps, domain.Reliable([2]float64{40, -2}))
	same(t, "sanciones", first.Cars[0].PendingPenalties, domain.Reliable(uint32(3)))
	player := (scoringOfPlayer(t, b) - scoringBase) / scoringStride
	same(t, "jugador", first.PlayerCar().PendingPenalties, first.Cars[player].PendingPenalties)
	old := see(t, &tr, b, "1.3.0.0", ms(500)).State.Cars[0]
	same(t, "velocidad caducada", old.VelocityMps, domain.Stale([2]float64{40, -2}))
	same(t, "sanciones caducadas", old.PendingPenalties, domain.Stale(uint32(3)))
	put64(b, scoringBase+288, math.NaN())
	unavailable(t, "velocidad NaN", once(t, b).Cars[0].VelocityMps)
	put64(b, scoringBase+288, 2)
	put64(b, scoringBase+336, 2) // matriz no ortonormal
	unavailable(t, "matriz rota", once(t, b).Cars[0].VelocityMps)
	binary.LittleEndian.PutUint16(b[scoringBase+194:], math.MaxUint16)
	if o := once(t, b); len(o.Cars) != 43 || o.Session.MissingPosition == 0 {
		t.Errorf("sanciones negativas: %d coches", len(o.Cars))
	}
}

func TestSteeringRangeAndExpiry(t *testing.T) {
	for _, test := range []struct {
		raw  float64
		want domain.Quality[float64]
	}{
		{-1, domain.Reliable(-1.0)}, {-0.5, domain.Reliable(-0.5)}, {0, domain.Reliable(0.0)}, {0.5, domain.Reliable(0.5)},
		{1, domain.Reliable(1.0)}, {-1.01, domain.Quality[float64]{}}, {1.01, domain.Quality[float64]{}},
		{math.NaN(), domain.Quality[float64]{}}, {math.Inf(1), domain.Quality[float64]{}},
	} {
		b := real44(t)
		put64(b, playerTelemetry+404, test.raw)
		put64(b, playerTelemetry+436, 0.75) // el volante filtrado no se publica
		state := once(t, b)
		same(t, "volante", state.Player.Telemetry.Steering, test.want)
		same(t, "entradas", state.Capabilities.DriverInputs, domain.CapabilityFresh)
	}
	tr := translator{kind: domain.SourceKindLive}
	b := real44(t)
	put64(b, playerTelemetry+12, 5)
	put64(b, playerTelemetry+404, -0.5)
	put64(b, 1700, 10)
	same(t, "fresco", see(t, &tr, b, "1.3.0.0", 0).State.Player.Telemetry.Steering, domain.Reliable(-0.5))
	put64(b, 1700, 11)
	same(t, "telemetría parada", see(t, &tr, b, "1.3.0.0", ms(500)).State.Player.Telemetry.Steering, domain.Stale(-0.5))
}

func TestCelsiusAndRemainingRubber(t *testing.T) {
	state := once(t, real44(t))
	near(t, "aire", state.Session.Weather.AirTemperatureK, 289.15)
	near(t, "asfalto", state.Session.Weather.TrackTemperatureK, 296.4492143948655)
	damage := state.Player.Damage
	near(t, "goma", damage.TyreWear[0], 0.9996036887168884)
	for _, tyre := range damage.TyreWear[1:] {
		unavailable(t, "goma saneada", tyre)
	}
	unavailable(t, "aero", damage.Aero)
	unavailable(t, "carrocería", damage.Body)
	unavailable(t, "suspensión", damage.Suspension)
	same(t, "clima", state.Capabilities.Weather, domain.CapabilityFresh)
	same(t, "daño", state.Capabilities.Damage, domain.CapabilityFresh)

	newer := see(t, &translator{}, fixture(t, fixtureRoot+track1420), "1.4.2.0", 0).State
	same(t, "gomas nuevas", newer.Player.Damage.TyreWear, [4]domain.Quality[float64]{
		domain.Reliable(1.0), domain.Reliable(1.0), domain.Reliable(1.0), domain.Reliable(1.0)})
	same(t, "solo lluvia", newer.Session.Weather, domain.Weather{Rain: domain.Reliable(0.0)})
}

func TestWeatherAndDamageExpireWithTheirBlocks(t *testing.T) {
	var tr translator
	track := fixture(t, fixtureRoot+track1420)
	see(t, &tr, track, "1.4.2.0", 0)
	state := see(t, &tr, track, "1.4.2.0", ms(500)).State
	same(t, "gomas", state.Player.Damage.TyreWear[3], domain.Stale(1.0))
	same(t, "clima", state.Capabilities.Weather, domain.CapabilityWithData)
	same(t, "daño", state.Capabilities.Damage, domain.CapabilityWithData)

	tr = translator{}
	b := real44(t)
	see(t, &tr, b, "1.3.0.0", 0)
	put64(b, 1700, 113.2)
	same(t, "primer avance", see(t, &tr, b, "1.3.0.0", ms(600)).State.Session.Weather.AirTemperatureK, domain.Stale(289.15))
	put64(b, 1700, 113.4)
	state = see(t, &tr, b, "1.3.0.0", ms(800)).State
	near(t, "aire", state.Session.Weather.AirTemperatureK, 289.15)
	same(t, "goma parada", state.Player.Damage.TyreWear[0].Level, domain.QualityStale)
	same(t, "clima", state.Capabilities.Weather, domain.CapabilityFresh)
	same(t, "daño", state.Capabilities.Damage, domain.CapabilityWithData)
}

func TestTelemetrySignalsFollowTheirClockAndRecover(t *testing.T) {
	for _, timed := range []bool{false, true} {
		b := real44(t)
		put64(b, playerTelemetry+696, 0.25)
		if timed {
			put64(b, playerTelemetry+12, 112.6)
		}
		var tr translator
		initial := *see(t, &tr, b, "1.3.0.0", 0).State.Player
		for _, now := range []int{200, 400} {
			put64(b, 1700, 112.6+float64(now)/1000)
			see(t, &tr, b, "1.3.0.0", ms(now))
		}
		for _, step := range []struct {
			now            int
			advance, stale bool
		}{{600, false, true}, {800, true, true}, {1000, true, false}, {1400, true, false}} {
			put64(b, 1700, 112.6+float64(step.now)/1000)
			if step.advance {
				if timed {
					put64(b, playerTelemetry+12, 112.6+float64(step.now)/1000)
				} else {
					put64(b, playerTelemetry+404, float64(step.now)/10000)
				}
			}
			o := see(t, &tr, b, "1.3.0.0", ms(step.now))
			state, p := o.State, o.State.Player
			expect := func(q domain.Quality[float64]) domain.Quality[float64] { return q.StaleIf(step.stale) }
			was := initial.Telemetry
			same(t, "acelerador", p.Telemetry.Throttle, expect(was.Throttle))
			same(t, "freno", p.Telemetry.Brake, expect(was.Brake))
			same(t, "embrague", p.Telemetry.Clutch, expect(was.Clutch))
			same(t, "marcha", p.Telemetry.Gear, was.Gear.StaleIf(step.stale))
			same(t, "velocidad", p.Telemetry.SpeedMps, expect(was.SpeedMps))
			same(t, "régimen", p.Telemetry.EngineSpeedRadS, expect(was.EngineSpeedRadS))
			same(t, "litros", p.Fuel.LevelL, expect(initial.Fuel.LevelL))
			same(t, "capacidad", p.Fuel.CapacityL, expect(initial.Fuel.CapacityL))
			same(t, "delta", p.DeltaBestS, expect(initial.DeltaBestS))
			level, capability := domain.QualityReliable, domain.CapabilityFresh
			if step.stale {
				level, capability = domain.QualityStale, domain.CapabilityWithData
			}
			same(t, "volante", p.Telemetry.Steering.Level, level)
			c := state.Capabilities
			same(t, "capacidades", [4]domain.Capability{c.DriverInputs, c.Powertrain, c.Fuel, c.Delta},
				[4]domain.Capability{capability, capability, capability, capability})
			same(t, "posiciones", c.Positions, domain.CapabilityFresh)

			o.Origin.SourceTime, o.Origin.HasSourceTime = ms(step.now), true
			published := core.New(1)
			if err := published.Observe(&o); err != nil {
				t.Fatal(err)
			}
			snapshot := latestPhoto(published)
			same(t, "núcleo acelerador", snapshot.State.Player.Telemetry.Throttle, expect(was.Throttle))
			same(t, "núcleo litros", snapshot.State.Player.Fuel.LevelL, expect(initial.Fuel.LevelL))
			same(t, "núcleo motor", snapshot.State.Capabilities.Powertrain, capability)
			published.Close()
		}
	}
}

func TestScoringFreezeDoesNotExpireARunningTelemetryClock(t *testing.T) {
	b := real44(t)
	put64(b, playerTelemetry+12, 112.6)
	var tr translator
	initial := *see(t, &tr, b, "1.3.0.0", 0).State.Player
	for _, now := range []int{200, 400} {
		put64(b, playerTelemetry+12, 112.6+float64(now)/1000)
		see(t, &tr, b, "1.3.0.0", ms(now))
	}
	put64(b, playerTelemetry+12, 113.2)
	state := see(t, &tr, b, "1.3.0.0", ms(600)).State
	same(t, "clima", state.Session.Weather.AirTemperatureK.Level, domain.QualityStale)
	near(t, "goma", state.Player.Damage.TyreWear[0], 0.9996036887168884)
	same(t, "capacidad clima", state.Capabilities.Weather, domain.CapabilityWithData)
	same(t, "capacidad daño", state.Capabilities.Damage, domain.CapabilityFresh)
	same(t, "telemetría", state.Player.Telemetry, initial.Telemetry)
	same(t, "combustible", state.Player.Fuel, initial.Fuel)
	c := state.Capabilities
	same(t, "capacidades", [3]domain.Capability{c.DriverInputs, c.Powertrain, c.Fuel},
		[3]domain.Capability{domain.CapabilityFresh, domain.CapabilityFresh, domain.CapabilityFresh})
}

func TestFrozenTelemetryClockRecoversWithItsOwnData(t *testing.T) {
	b := real44(t)
	put64(b, playerTelemetry+12, 112.6)
	var tr translator
	see(t, &tr, b, "1.3.0.0", 0)
	if !tr.needsRefresh(ms(500)) {
		t.Fatal("no pide refresco al caducar")
	}
	for _, step := range []struct {
		now  int
		tel  float64
		want domain.Capability
	}{
		{600, 112.6, domain.CapabilityWithData}, {800, 112.8, domain.CapabilityWithData}, {1200, 113.2, domain.CapabilityFresh},
		{1600, 113.6, domain.CapabilityFresh}, {2000, 114.0, domain.CapabilityFresh}, {2400, 114.4, domain.CapabilityFresh},
		{2800, 114.8, domain.CapabilityFresh},
	} {
		put64(b, 1700, 112.6+float64(step.now)/1000)
		put64(b, playerTelemetry+12, step.tel)
		put64(b, playerTelemetry+1000, 0.9) // contenido distinto no rehabilita un reloj parado
		same(t, "daño", see(t, &tr, b, "1.3.0.0", ms(step.now)).State.Capabilities.Damage, step.want)
	}
}

func TestInvalidWeatherNeverCreatesKelvinOrDirection(t *testing.T) {
	for _, bad := range []float64{math.NaN(), math.Inf(1), -100, 100} {
		b := real44(t)
		put64(b, 1860, bad)
		put64(b, 1876, bad)
		w := once(t, b).Session.Weather
		unavailable(t, "aire", w.AirTemperatureK)
		near(t, "asfalto", w.TrackTemperatureK, 296.4492143948655)
		unavailable(t, "dirección", w.WindDirectionRad)
		if !finite(bad) {
			unavailable(t, "viento", w.WindSpeedMps)
		}
	}
	b := real44(t)
	put64(b, 1860, 0)
	near(t, "0 °C", once(t, b).Session.Weather.AirTemperatureK, 273.15)
}

func TestOptionalSignalsValidateIndependently(t *testing.T) {
	b := real44(t)
	put64(b, 1852, 0.25)
	put64(b, 1876, 3)
	put64(b, 1884, 0)
	put64(b, 1892, 4)
	put64(b, 1964, 0.4)
	put64(b, playerTelemetry+12, 112.6)
	put64(b, playerTelemetry+1260, 0)
	state := once(t, b)
	near(t, "lluvia", state.Session.Weather.Rain, 0.25)
	near(t, "viento", state.Session.Weather.WindSpeedMps, 5)
	near(t, "mojado", state.Session.Weather.TrackWetness, 0.4)
	near(t, "goma agotada", state.Player.Damage.TyreWear[1], 0)
	unavailable(t, "dirección", state.Session.Weather.WindDirectionRad)
	unavailable(t, "presión", state.Session.Weather.PressurePa)
	for _, invalid := range []float64{math.NaN(), math.Inf(1), -1, 1.01} {
		put64(b, 1852, invalid)
		put64(b, 1964, invalid)
		put64(b, playerTelemetry+1260, invalid)
		state := once(t, b)
		unavailable(t, "lluvia", state.Session.Weather.Rain)
		unavailable(t, "mojado", state.Session.Weather.TrackWetness)
		unavailable(t, "goma", state.Player.Damage.TyreWear[1])
		near(t, "otra goma", state.Player.Damage.TyreWear[0], 0.9996036887168884)
		near(t, "aire", state.Session.Weather.AirTemperatureK, 289.15)
	}
}

func TestMenuAndZeroedDamageFixturesStayDataless(t *testing.T) {
	for file, build := range map[string]string{
		"lmu-menu-fixture": "1.3.0.0", "lmu-1.4-menu-fixture": "1.4.0.0", "lmu-1.4.1.3-menu-fixture": "1.4.1.3",
		"lmu-1.4.2.0-menu-fixture": "1.4.2.0", "lmu-1.4-track-fixture": "1.4.0.0", "lmu-1.4-pre-pit-track-fixture": "1.4.0.0",
		"lmu-1.4-pit-fixture": "1.4.0.0", "lmu-1.4-outlap-fixture": "1.4.0.0", "lmu-1.4-garage-fixture": "1.4.0.0",
		"lmu-1.4.1.3-track-fixture": "1.4.1.3",
	} {
		state := see(t, &translator{}, fixture(t, fixtureRoot+file+".bin"), build, 0).State
		same(t, file+" daño", state.Capabilities.Damage, domain.CapabilitySupported)
		unavailable(t, file+" aire", state.Session.Weather.AirTemperatureK)
		if state.Player != nil {
			same(t, file+" gomas", state.Player.Damage.TyreWear, [4]domain.Quality[float64]{})
		}
	}
}

func TestPitSignalsRequirePresenceAndTheirOwnClock(t *testing.T) {
	raw := real44(t)
	legacy := once(t, raw).Player
	unavailable(t, "limitador legado", legacy.PitLimiterActive)
	unavailable(t, "parada legada", legacy.PitStopStopped)
	row := scoringOfPlayer(t, raw)
	b := slices.Clone(raw)
	for limiter, want := range []domain.Quality[bool]{domain.Reliable(false), domain.Reliable(true), {}} {
		put64(b, playerTelemetry+12, 1)
		b[playerTelemetry+604], b[playerTelemetry+656], b[row+457] = byte(limiter), 1, 3
		p := once(t, b).Player
		same(t, "limitador", p.PitLimiterActive, want)
		same(t, "parado", p.PitStopStopped, domain.Reliable(true))
	}
	for _, phase := range []byte{0, 1, 2, 4, 5, 255} {
		b[row+457] = phase
		same(t, "fase", once(t, b).Player.PitStopStopped, domain.FromSource(false, phase <= 4, false))
	}
	b[row+457], b[playerTelemetry+604] = 3, 1
	var tr translator
	see(t, &tr, b, "1.3.0.0", 0)
	et := f64(b, 1700)
	for _, now := range []int{200, 400} {
		put64(b, 1700, et+float64(now)/1000)
		see(t, &tr, b, "1.3.0.0", ms(now))
	}
	put64(b, 1700, et+1)
	p := see(t, &tr, b, "1.3.0.0", ms(500)).State.Player
	same(t, "limitador congelado", p.PitLimiterActive, domain.Stale(true))
	same(t, "parada vigente", p.PitStopStopped, domain.Reliable(true))
}

func TestNativeEstimateAndCumulativeSectorTwo(t *testing.T) {
	first := once(t, real44(t)).Cars[0].EstimatedLapS
	if first.Level != domain.QualityEstimated || first.Value <= 0 {
		t.Errorf("estimación: %+v", first)
	}
	b := real44(t)
	for at, v := range map[int]float64{152: 30, 160: 65, 168: 100, 472: 99} {
		put64(b, scoringBase+at, v)
	}
	var tr translator
	car := see(t, &tr, b, "1.3.0.0", 0).State.Cars[0]
	if !slices.Equal(car.LastSectorsS, []domain.Quality[float64]{domain.Reliable(30.0), domain.Reliable(35.0), domain.Reliable(35.0)}) {
		t.Errorf("sectores: %+v", car.LastSectorsS)
	}
	same(t, "estimada", car.EstimatedLapS, domain.Estimated(99.0))
	stale := see(t, &tr, b, "1.3.0.0", ms(500)).State.Cars[0]
	same(t, "estimada caducada", stale.EstimatedLapS, domain.Stale(99.0))
	same(t, "S2 caducado", stale.LastSectorsS[1], domain.Stale(35.0))
	for _, s12 := range []float64{0, -1, 20, 100, math.NaN()} {
		put64(b, scoringBase+160, s12)
		if got := once(t, b).Cars[0].LastSectorsS; !slices.Equal(got, make([]domain.Quality[float64], 3)) {
			t.Errorf("S12 %v: %+v", s12, got)
		}
	}
	for _, estimate := range []float64{0, -1} {
		put64(b, scoringBase+472, estimate)
		unavailable(t, "estimación", once(t, b).Cars[0].EstimatedLapS)
	}
}

func latestPhoto(c *core.Core) *domain.Snapshot {
	var photo domain.Photo
	c.Latest(&photo)
	return &photo.Snapshot
}
