package lmu

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"testing"
	"time"

	"vantare/core/internal/domain"
)

const build13 = "1.3.0.0"

func withTime(t testing.TB, seconds float64) []byte {
	b := real44(t)
	put64(b, 1700, seconds)
	return b
}

func setText(b []byte, at, size int, text string) {
	clear(b[at : at+size])
	copy(b[at:], text)
}

func carIDs(o domain.Observation) []domain.CarID {
	ids := make([]domain.CarID, len(o.State.Cars))
	for i, car := range o.State.Cars {
		ids[i] = car.ID
	}
	return ids
}

func disjoint(a, b []domain.CarID) bool {
	return !slices.ContainsFunc(a, func(id domain.CarID) bool { return slices.Contains(b, id) })
}

func session(t testing.TB, tr *translator, body string, at time.Duration) {
	t.Helper()
	if err := tr.rest.acceptSession([]byte(body), at); err != nil {
		t.Fatal(err)
	}
}

func TestIdentityBudgetKeepsActiveDriversAndClasses(t *testing.T) {
	var tr translator
	first := see(t, &tr, real44(t), build13, 0)
	for i := len(tr.drivers); i < identityBudget; i++ {
		tr.drivers[fmt.Sprint("retired-", i)] = domain.DriverID(i)
	}
	for i := len(tr.classes); i < identityBudget; i++ {
		tr.classes[fmt.Sprint("retired-", i)] = &domain.Class{ID: domain.ClassID(i)}
	}
	b := withTime(t, first.Origin.SourceTime.Seconds()+1)
	setText(b, scoringBase+scoringStride+4, 32, "new-driver")
	setText(b, scoringBase+scoringStride+200, 32, "new-class")
	cars, before := see(t, &tr, b, build13, ms(16)).State.Cars, first.State.Cars
	same(t, "piloto conservado", cars[0].Driver.ID, before[0].Driver.ID)
	same(t, "clase conservada", cars[0].Class.ID, before[0].Class.ID)
	for i, car := range cars {
		if i != 1 && (car.Driver.ID == cars[1].Driver.ID || car.Class.ID == cars[1].Class.ID) {
			t.Fatalf("identidad repetida con el coche %d", i)
		}
	}
	if len(tr.drivers) > identityBudget || len(tr.classes) > identityBudget {
		t.Errorf("mapas sin cota: %d, %d", len(tr.drivers), len(tr.classes))
	}
}

func TestExhaustedCountersRejectWithoutWrapping(t *testing.T) {
	for name, exhaust := range map[string]func(*translator){
		"coches":  func(tr *translator) { tr.nextCar = math.MaxUint32 },
		"pilotos": func(tr *translator) { tr.nextDriver = math.MaxUint32 },
		"clases":  func(tr *translator) { tr.nextClass = math.MaxUint32 },
	} {
		var tr translator
		first := see(t, &tr, real44(t), build13, 0)
		exhaust(&tr)
		if _, err := tr.observe(withTime(t, first.Origin.SourceTime.Seconds()+1), build13, ms(16)); err != errGrid {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestTrackChangeWhileStaleWaitsForTwoAdvances(t *testing.T) {
	var tr translator
	b := withTime(t, 1000)
	first := see(t, &tr, b, build13, 0)
	same(t, "caducado", see(t, &tr, b, build13, ms(500)).State.SourceState, domain.SourceStateStale)
	setText(b, 1632, 64, "Otro")
	for _, step := range []struct {
		at    int
		clock float64
		fresh bool
	}{{600, 1000, false}, {650, 1000.1, false}, {700, 1000.2, true}} {
		put64(b, 1700, step.clock)
		next := see(t, &tr, b, build13, ms(step.at))
		same(t, "circuito", next.State.Session.TrackName, domain.FromSource("Otro", true, !step.fresh))
		same(t, "sesión nueva", next.State.Session.ID != first.State.Session.ID, step.fresh)
		same(t, "coches nuevos", disjoint(carIDs(next), carIDs(first)), step.fresh)
	}
}

func TestOtherTrackRestCannotConfirmThePreviousPause(t *testing.T) {
	tr := translator{kind: domain.SourceKindLive}
	b := withTime(t, 1000)
	first := see(t, &tr, b, build13, 0)
	setText(b, 1632, 64, "Otro")
	session(t, &tr, `{"session":"PRACTICE1","trackName":"Otro"}`, ms(500))
	next := see(t, &tr, b, build13, ms(500))
	same(t, "sesión", next.State.Session.ID, first.State.Session.ID)
	same(t, "estado", next.State.SourceState, domain.SourceStateStale)
	same(t, "circuito", next.State.Session.TrackName, domain.Stale("Otro"))
	for _, step := range []struct {
		at    int
		clock float64
		want  domain.SourceState
	}{{550, 1000.1, domain.SourceStateStale}, {600, 1000.2, domain.SourceStateLive}} {
		put64(b, 1700, step.clock)
		next := see(t, &tr, b, build13, ms(step.at))
		same(t, "sesión nueva", next.State.Session.ID != first.State.Session.ID, step.want == domain.SourceStateLive)
		same(t, "estado", next.State.SourceState, step.want)
	}
}

func TestSessionKindChangeStartsANewSession(t *testing.T) {
	var tr translator
	first := see(t, &tr, real44(t), build13, 0).State.Session
	b := real44(t)
	put32(b, 1696, 10)
	next := see(t, &tr, b, build13, ms(20)).State.Session
	same(t, "práctica", first.Kind.Value.Tag, domain.SessionKindPractice)
	same(t, "carrera", next.Kind, domain.Reliable(domain.SessionKind{Tag: domain.SessionKindRace}))
	same(t, "otra sesión", next.ID != first.ID, true)
	same(t, "mismo circuito", next.TrackName, first.TrackName)
}

func TestPauseRequiresTheKnownKindAndNumber(t *testing.T) {
	for _, test := range []struct {
		name string
		edit func(*signature)
		want domain.SourceState
	}{
		{"igual", func(*signature) {}, domain.SourceStatePaused},
		{"otro tipo", func(s *signature) { s.kind = race }, domain.SourceStateStale},
		{"otro número", func(s *signature) { s.number++ }, domain.SourceStateStale},
		{"otro circuito", func(s *signature) { s.track = "Otro" }, domain.SourceStateStale},
	} {
		tr := translator{kind: domain.SourceKindLive}
		b := withTime(t, 1000)
		first := see(t, &tr, b, build13, 0)
		test.edit(&tr.signature)
		session(t, &tr, `{"session":"PRACTICE1"}`, ms(500))
		next := see(t, &tr, b, build13, ms(500))
		same(t, test.name, next.State.SourceState, test.want)
		same(t, test.name+" sesión", next.State.Session.ID, first.State.Session.ID)
	}
}

func TestStaleKindOrNumberChangesDoNotBecomeAPause(t *testing.T) {
	for _, test := range []struct {
		number int32
		rest   string
		want   domain.SourceState
	}{
		{1, "PRACTICE1", domain.SourceStatePaused}, {2, "PRACTICE2", domain.SourceStateStale}, {10, "RACE", domain.SourceStateStale},
	} {
		tr := translator{kind: domain.SourceKindLive}
		b := withTime(t, 1000)
		first := see(t, &tr, b, build13, 0)
		put32(b, 1696, test.number)
		session(t, &tr, `{"session":"`+test.rest+`"}`, ms(500))
		next := see(t, &tr, b, build13, ms(500))
		same(t, test.rest, next.State.SourceState, test.want)
		same(t, test.rest+" sesión", next.State.Session.ID, first.State.Session.ID)
	}
}

func TestNewTrackOrClockResetStartsASessionButTheDayWrapDoesNot(t *testing.T) {
	var tr translator
	first := see(t, &tr, real44(t), build13, 0)
	same(t, "primera", first.State.Session.ID, 1)
	again := see(t, &tr, real44(t), build13, ms(20))
	same(t, "misma", again.State.Session.ID, 1)
	if !slices.Equal(carIDs(again), carIDs(first)) {
		t.Error("cambian los coches sin cambiar de sesión")
	}
	other := real44(t)
	setText(other, 1632, 64, "Otro")
	second := see(t, &tr, other, build13, ms(40))
	same(t, "otro circuito", second.State.Session.ID, 2)
	same(t, "coches nuevos", disjoint(carIDs(second), carIDs(first)), true)
	see(t, &tr, withTime(t, 10000), build13, ms(60))
	same(t, "reloj atrás", see(t, &tr, withTime(t, 50), build13, ms(80)).State.Session.ID, 4)

	tr = translator{}
	see(t, &tr, lapped(withTime(t, 86400.5)), build13, 0)
	same(t, "giro de 24 h", see(t, &tr, lapped(withTime(t, 10)), build13, ms(20)).State.Session.ID, 1)
}

func TestSlotKeepsItsCarThroughBlinksAndSwapsButNotLongAbsences(t *testing.T) {
	var tr translator
	full := see(t, &tr, real44(t), build13, 0)
	last := full.State.Cars[43].ID
	short := real44(t)
	put32(short, 1736, 43)
	see(t, &tr, short, build13, ms(20))
	same(t, "parpadeo", see(t, &tr, real44(t), build13, ms(40)).State.Cars[43].ID, last)
	swap := real44(t)
	setText(swap, scoringBase+4, 32, "Nuevo")
	swapped := see(t, &tr, swap, build13, ms(60)).State.Cars[0]
	same(t, "relevo", swapped.ID, full.State.Cars[0].ID)
	same(t, "nombre", swapped.Driver.Name, "Nuevo")
	same(t, "piloto nuevo", swapped.Driver.ID != full.State.Cars[0].Driver.ID, true)
	for step := range 31 {
		see(t, &tr, short, build13, ms(80+step))
	}
	long := see(t, &tr, real44(t), build13, ms(200))
	same(t, "otra ocupación", long.State.Cars[43].ID != last, true)
	same(t, "el resto sigue", long.State.Cars[0].ID, full.State.Cars[0].ID)
}

// standings es un cuerpo REST con un número por coche de la foto.
func standings(t testing.TB, label func(vehicle) string) []byte {
	f := admitted(t, real44(t), build13)
	rows := []map[string]any{}
	for _, v := range f.vehicles[:f.count] {
		rows = append(rows, map[string]any{"slotID": v.slot, "carNumber": fmt.Sprint(v.slot % 1000), "vehicleName": label(v)})
	}
	body, err := json.Marshal(rows)
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func ownName(v vehicle) string { return v.name }

func numbered(o domain.Observation) int {
	n := 0
	for _, car := range o.State.Cars {
		if car.Number != "" {
			n++
		}
	}
	return n
}

func TestCarNumbersJoinBySlotAndLabelAndExpire(t *testing.T) {
	var tr translator
	if err := tr.rest.acceptStandings(standings(t, ownName), ms(100)); err != nil {
		t.Fatal(err)
	}
	joined := see(t, &tr, real44(t), build13, ms(200))
	f := admitted(t, real44(t), build13)
	for i, car := range joined.State.Cars {
		same(t, "número", car.Number, fmt.Sprint(f.vehicles[i].slot%1000))
	}
	same(t, "caducados", numbered(see(t, &tr, real44(t), build13, ms(2101))), 0)

	tr = translator{}
	if err := tr.rest.acceptStandings(standings(t, func(vehicle) string { return "Otro coche" }), ms(100)); err != nil {
		t.Fatal(err)
	}
	same(t, "etiqueta ajena", numbered(see(t, &tr, real44(t), build13, ms(200))), 0)
}

func TestRestFromThePreviousSessionCannotNameTheNewCars(t *testing.T) {
	var tr translator
	body := standings(t, ownName)
	if err := tr.rest.acceptStandings(body, ms(100)); err != nil {
		t.Fatal(err)
	}
	same(t, "antes", numbered(see(t, &tr, real44(t), build13, ms(200))), 44)
	other := real44(t)
	setText(other, 1632, 64, "Otro")
	same(t, "sesión nueva", numbered(see(t, &tr, other, build13, ms(300))), 0)
	if err := tr.rest.acceptStandings(body, ms(310)); err != nil {
		t.Fatal(err)
	}
	same(t, "consulta posterior", numbered(see(t, &tr, other, build13, ms(320))), 44)
}

func TestRestBacksUpOnlyWhatTheFrameLacks(t *testing.T) {
	var tr translator
	b := real44(t)
	b[1632] = 0
	put32(b, 1696, 99)
	bare := see(t, &tr, b, build13, 0).State
	unavailable(t, "circuito", bare.Session.TrackName)
	unavailable(t, "tipo", bare.Session.Kind)
	same(t, "banderas", bare.Capabilities.Flags, domain.CapabilitySupported)
	session(t, &tr, `{"trackName":"Track-01","session":"RACE1","yellowFlagState":4}`, ms(10))
	backed := see(t, &tr, b, build13, ms(20)).State
	same(t, "circuito", backed.Session.TrackName, domain.Reliable("Track-01"))
	same(t, "tipo", backed.Session.Kind.Value.Tag, domain.SessionKindRace)
	if backed.Flags.Level != domain.QualityReliable || len(backed.Flags.Value) != 1 {
		t.Errorf("bandera: %+v", backed.Flags)
	}
	same(t, "capacidad", backed.Capabilities.Flags, domain.CapabilityFresh)
	old := see(t, &tr, real44(t), build13, ms(2500)).State
	same(t, "bandera caducada", old.Flags.Level, domain.QualityStale)
	same(t, "capacidad caducada", old.Capabilities.Flags, domain.CapabilityWithData)
}

func TestFuelAndDeltaValidity(t *testing.T) {
	player := once(t, real44(t)).Player
	unavailable(t, "por vuelta", player.Fuel.PerLapL)
	unavailable(t, "vueltas", player.Fuel.LapsLeft)
	unavailable(t, "delta sin mejor vuelta", player.DeltaBestS)
	b := real44(t)
	put64(b, playerTelemetry+524, 150)
	state := once(t, b)
	unavailable(t, "nivel", state.Player.Fuel.LevelL)
	unavailable(t, "capacidad", state.Player.Fuel.CapacityL)
	same(t, "combustible", state.Capabilities.Fuel, domain.CapabilitySupported)
	for _, delta := range []float64{10000, -10000, math.NaN(), math.Inf(1)} {
		b := real44(t)
		put64(b, playerTelemetry+696, delta)
		state := once(t, b)
		unavailable(t, "delta", state.Player.DeltaBestS)
		same(t, "capacidad delta", state.Capabilities.Delta, domain.CapabilitySupported)
	}
	b = real44(t)
	put64(b, playerTelemetry+696, -3.5)
	same(t, "delta real", once(t, b).Player.DeltaBestS, domain.Reliable(-3.5))
	b = real44(t)
	put32(b, 1716, 30)
	same(t, "carrera por vueltas", once(t, b).Session.LapsTotal, domain.Reliable(uint32(30)))
}

func TestStalledSessionClockMarksEverythingStale(t *testing.T) {
	var tr translator
	fresh := see(t, &tr, real44(t), build13, 0)
	same(t, "en vivo", fresh.State.SourceState, domain.SourceStateLive)
	same(t, "499 ms", tr.needsRefresh(ms(499)), false)
	same(t, "500 ms", tr.needsRefresh(ms(500)), true)
	stale := see(t, &tr, real44(t), build13, ms(600))
	same(t, "caducado", stale.State.SourceState, domain.SourceStateStale)
	same(t, "ya publicado", tr.needsRefresh(ms(700)), false)
	same(t, "posición", stale.State.Cars[0].Position.Level, domain.QualityStale)
	same(t, "reloj", stale.State.Session.ElapsedS.Level, domain.QualityStale)
	same(t, "marcha", stale.State.Player.Telemetry.Gear, domain.Stale(int8(1)))
	same(t, "pose", stale.State.Cars[0].Pose.Level, domain.QualityStale)
	c := stale.State.Capabilities
	for _, got := range []domain.Capability{c.SessionClock, c.Positions, c.Spatial, c.DriverInputs, c.Powertrain, c.Fuel, c.Sectors, c.LapProgress} {
		same(t, "capacidad", got, domain.CapabilityWithData)
	}
	same(t, "delta", c.Delta, domain.CapabilitySupported)
	if !slices.Equal(carIDs(stale), carIDs(fresh)) {
		t.Error("cambian los coches al caducar")
	}
}

func TestUnusableFrameDoesNotTouchTheState(t *testing.T) {
	var tr translator
	good := see(t, &tr, real44(t), build13, 0)
	if _, err := tr.observe(real44(t)[:100], build13, ms(20)); err != errShortFrame {
		t.Errorf("corto: %v", err)
	}
	if _, err := tr.observe(real44(t), "9.9.9.9", ms(20)); err != errBuild {
		t.Errorf("build: %v", err)
	}
	after := see(t, &tr, real44(t), build13, ms(40))
	same(t, "sesión", after.State.Session.ID, good.State.Session.ID)
	if !slices.Equal(carIDs(after), carIDs(good)) {
		t.Error("cambian los coches tras un rechazo")
	}
}

func TestMenuIsAValidDatalessObservation(t *testing.T) {
	state := once(t, fixture(t, fixtureRoot+"lmu-menu-fixture.bin"))
	same(t, "estado", state.SourceState, domain.SourceStateWaiting)
	if len(state.Cars) != 0 || state.Player != nil {
		t.Error("el menú no tiene parrilla")
	}
	c := state.Capabilities
	for _, got := range []domain.Capability{c.Positions, c.Fuel, c.Delta, c.Sectors, c.LapProgress} {
		same(t, "capacidad", got, domain.CapabilitySupported)
	}
	same(t, "reloj", c.SessionClock, domain.CapabilityFresh)
}

func TestMutatedNamesCannotGrowTheIdentityMaps(t *testing.T) {
	for _, field := range []struct {
		name   string
		offset int
	}{{"pilotos", 4}, {"clases", 200}} {
		var tr translator
		b := real44(t)
		fixed := 0
		for round := range 2000 {
			put64(b, 1700, float64(round))
			setText(b, scoringBase+field.offset, 32, fmt.Sprintf("n%08d", round))
			see(t, &tr, b, build13, ms(round*16))
			if round == 0 {
				fixed = len(tr.drivers)
			}
			if len(tr.drivers) > identityBudget || len(tr.classes) > identityBudget {
				t.Fatalf("%s: %d pilotos, %d clases", field.name, len(tr.drivers), len(tr.classes))
			}
			if field.offset == 200 && len(tr.drivers) != fixed {
				t.Fatalf("cambian los pilotos al cambiar de clase: %d", len(tr.drivers))
			}
		}
	}
}

func TestRotatingSlotsStayBounded(t *testing.T) {
	var tr translator
	b := real44(t)
	old := bytes.Clone(b[scoringBase : scoringBase+4])
	var tele []int
	for i := range 44 {
		if at := telemetryBase + i*telemetryStride; bytes.Equal(b[at:at+4], old) {
			tele = append(tele, at)
		}
	}
	var stable domain.CarID
	for round := range 600 {
		put64(b, 1700, float64(round))
		for _, at := range append(tele, scoringBase) {
			put32(b, at, int32(1000+round))
		}
		current := see(t, &tr, b, build13, ms(round*16)).State.Cars[1].ID
		if round == 0 {
			stable = current
		}
		same(t, "coche presente", current, stable)
	}
	if len(tr.slots) > identityBudget {
		t.Errorf("huecos sin cota: %d", len(tr.slots))
	}
}

func TestMissingSourceClockCannotResumeAPause(t *testing.T) {
	tr := translator{kind: domain.SourceKindLive}
	see(t, &tr, real44(t), build13, 0)
	session(t, &tr, `{"session":"PRACTICE1"}`, ms(500))
	same(t, "pausa", see(t, &tr, real44(t), build13, ms(500)).State.SourceState, domain.SourceStatePaused)
	same(t, "sin reloj", see(t, &tr, withTime(t, math.NaN()), build13, ms(520)).State.SourceState, domain.SourceStateStale)
}
