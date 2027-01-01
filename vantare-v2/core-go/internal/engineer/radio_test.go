package engineer

import (
	"bytes"
	"encoding/json"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"vantare/core/internal/domain"
	"vantare/core/internal/flows"
	"vantare/core/internal/ipc"
)

const ms = time.Millisecond

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func photo() *domain.Snapshot {
	s := &domain.Snapshot{Epoch: 1, Sequence: 10}
	s.State.SourceState = domain.SourceStateLive
	s.State.Player = &domain.Player{Car: 7}
	s.State.Cars = []domain.Car{{ID: 7, InPits: domain.Reliable(false)}}
	return s
}

func yellow(scope domain.FlagScope) domain.Flag {
	return domain.Flag{Kind: domain.FlagKind{Tag: domain.FlagKindYellow}, Scope: scope}
}

func blue(scope domain.FlagScope) domain.Flag {
	return domain.Flag{Kind: domain.FlagKind{Tag: domain.FlagKindBlue}, Scope: scope}
}

var session = domain.FlagScope{Tag: domain.FlagScopeSession}

func carScope(id domain.CarID) domain.FlagScope {
	return domain.FlagScope{Tag: domain.FlagScopeCar, Car: id}
}

func message(t *testing.T, intent Intent, s *domain.Snapshot) Message {
	t.Helper()
	m, ok := newMessage(intent, LocaleEs, s, 0)
	if !ok {
		t.Fatal("sin jugador")
	}
	return m
}

func intentsOf(messages []Message) (all []Intent) {
	for _, m := range messages {
		all = append(all, m.Intent)
	}
	return
}

func evaluate(f *families, s *domain.Snapshot, applied Applied, now time.Duration) []Intent {
	messages, _ := f.evaluate(s, &applied, LocaleEs, now)
	return intentsOf(messages)
}

// say evalúa y da por presentado lo devuelto.
func say(f *families, s *domain.Snapshot, now time.Duration) []Intent {
	messages, _ := f.evaluate(s, &Applied{}, LocaleEs, now)
	for i := range messages {
		f.started(&messages[i])
	}
	return intentsOf(messages)
}

func lines(t *testing.T, out *bytes.Buffer) (all []map[string]any) {
	t.Helper()
	for _, line := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		if line == "" {
			continue
		}
		var v map[string]any
		check(t, json.Unmarshal([]byte(line), &v))
		all = append(all, v)
	}
	out.Reset()
	return
}

func spoken(all []map[string]any) (found []map[string]any) {
	for _, v := range all {
		if v["version"] == "vantare.radio.v1" {
			found = append(found, v)
		}
	}
	return
}

func radio(t *testing.T, locale Locale, clips string) *Radio {
	t.Helper()
	r, err := NewRadio(locale, clips)
	check(t, err)
	settings := r.settings
	settings.Enabled = true // de fábrica, apagado
	_, err = r.Configure(settings)
	check(t, err)
	return r
}

// switchedOn son los de fábrica después de encenderlo.
func switchedOn() ipc.EngineerSettings2 {
	settings := DefaultSettings()
	settings.Enabled = true
	return settings
}

func ingest(t *testing.T, r *Radio, s *domain.Snapshot, applied Applied, now time.Duration, out *bytes.Buffer) {
	t.Helper()
	check(t, r.Ingest(s, &applied, now, out))
}

// configure parte de todo encendido y sin voz.
func configure(t *testing.T, r *Radio, change func(*ipc.EngineerSettings2)) {
	t.Helper()
	settings := switchedOn()
	settings.Volume = 0
	change(&settings)
	_, err := r.Configure(settings)
	check(t, err)
}

func TestSettingsFilterFamiliesLocaleAndVoice(t *testing.T) {
	s := photo()
	s.State.Player.Fuel.LevelL = domain.Reliable(1.0)
	s.State.Flags = domain.Reliable([]domain.Flag{yellow(session)})
	r := radio(t, LocaleEs, "")
	english := func(c *ipc.EngineerSettings2) { c.Locale, c.Families.Fuel = "en", false }
	configure(t, r, english)
	var out bytes.Buffer
	ingest(t, r, s, Applied{}, 0, &out)
	said := spoken(lines(t, &out))
	if len(said) != 1 || said[0]["intent"] != "flags.yellow" || said[0]["locale"] != "en" || said[0]["voice"] != "disabled" {
		t.Fatal(said)
	}
	configure(t, r, func(c *ipc.EngineerSettings2) { english(c); c.Enabled = false })
	s.Sequence++
	ingest(t, r, s, Applied{}, ms, &out)
	if said := spoken(lines(t, &out)); len(said) != 0 {
		t.Fatal(said)
	}
	configure(t, r, func(c *ipc.EngineerSettings2) { english(c); c.Volume = 100 })
	s.Sequence++
	ingest(t, r, s, Applied{}, 2*ms, &out)
	said = spoken(lines(t, &out))
	if len(said) == 0 || said[0]["voice"] != "missing" || said[0]["voice_error"] != "NotFound" || r.VoiceError() == "" || r.LastMessage().Locale != "en" {
		t.Fatal(said)
	}
}

func TestStaleSourceRetiresEverything(t *testing.T) {
	s := photo()
	s.State.Player.Fuel.LevelL = domain.Reliable(1.0)
	s.State.SourceState = domain.SourceStateStale
	var f families
	messages, _ := f.evaluate(s, &Applied{}, LocaleEs, 0)
	stale := message(t, FuelOne, s)
	if len(messages) != 0 || stale.isCurrent(s) {
		t.Fatal("fuente obsoleta", messages)
	}
}

func TestCatalogAndJSON(t *testing.T) {
	s := photo()
	for code, text := range map[string]string{"es": "Te queda un litro", "en": "One litre remaining", "it": "Rimane un litro", "pt-BR": "Resta um litro"} {
		locale, ok := ParseLocale(code)
		m, made := newMessage(FuelOne, locale, s, math.MaxInt64-1)
		if !ok || !made {
			t.Fatal(code)
		}
		v := m.json()
		if v["locale"] != code || v["text"] != text || v["sequence"] != uint64(10) || v["expires_at_ms"] != time.Duration(math.MaxInt64).Milliseconds() {
			t.Fatal(v)
		}
		for _, intent := range Intents {
			if intent.Text(locale) == "" || intent.Key() == "" || intent.TTL() == 0 {
				t.Error(intent)
			}
		}
	}
	if _, ok := ParseLocale("pt"); ok {
		t.Fatal("pt")
	}
	if _, ok := newMessage(Blue, LocaleEs, &domain.Snapshot{}, 0); ok {
		t.Fatal("sin jugador no hay aviso")
	}
}

func TestFuelUsesReliableLevelsAndRearms(t *testing.T) {
	s := photo()
	var f families
	reliableL := domain.Reliable[float64]
	for i, c := range []struct {
		level, capacity domain.Quality[float64]
		want            Intent
	}{
		{reliableL(1), domain.Quality[float64]{}, FuelOne},
		{reliableL(2), domain.Quality[float64]{}, FuelTwo},
		{reliableL(20), reliableL(40), FuelHalf},
		{reliableL(20), domain.Estimated(40.0), IntentNone},
		{reliableL(0), reliableL(40), IntentNone},
		{reliableL(-1), reliableL(40), IntentNone},
		{reliableL(math.NaN()), reliableL(40), IntentNone},
		{reliableL(math.Inf(1)), reliableL(40), IntentNone},
		{domain.Estimated(1.0), reliableL(40), IntentNone},
		{domain.Quality[float64]{}, reliableL(40), IntentNone},
	} {
		f.reset()
		// El medio depósito hay que verlo bajar desde más de la mitad.
		s.State.Player.Fuel = domain.Fuel{LevelL: reliableL(30), CapacityL: reliableL(40)}
		say(&f, s, 0)
		s.State.Player.Fuel = domain.Fuel{LevelL: c.level, CapacityL: c.capacity, LapsLeft: reliableL(0.1)}
		var want []Intent
		if c.want != IntentNone {
			want = []Intent{c.want}
		}
		if got := say(&f, s, 0); !slices.Equal(got, want) {
			t.Error(i, got)
		}
		if got := say(&f, s, 0); len(got) != 0 {
			t.Error(i, "repite", got)
		}
	}
	for _, step := range []struct {
		level float64
		want  int
	}{{1, 1}, {30, 0}, {1, 1}} {
		s.State.Player.Fuel = domain.Fuel{LevelL: reliableL(step.level)}
		if got := say(&f, s, 0); len(got) != step.want {
			t.Error(step.level, got)
		}
	}
}

func TestFlagsRespectQualityScopeAndAck(t *testing.T) {
	s := photo()
	s.State.Flags = domain.Reliable([]domain.Flag{yellow(session), blue(carScope(7)), blue(carScope(8))})
	var f families
	messages, _ := f.evaluate(s, &Applied{}, LocaleEs, 0)
	if !slices.Equal(intentsOf(messages), []Intent{Yellow, Blue}) {
		t.Fatal(messages)
	}
	for i := range messages {
		f.started(&messages[i])
	}
	for _, flags := range []domain.Quality[[]domain.Flag]{
		domain.Estimated([]domain.Flag{yellow(session)}),
		domain.Reliable([]domain.Flag{blue(carScope(8))}),
		domain.Reliable([]domain.Flag{yellow(domain.FlagScope{Tag: domain.FlagScopeSector, Sector: 1})}),
		{},
	} {
		s.State.Flags = flags
		if got := say(&f, s, 0); len(got) != 0 || messages[0].isCurrent(s) {
			t.Error(flags, got)
		}
	}
	s.State.Flags = domain.Reliable([]domain.Flag{yellow(session)})
	if got := say(&f, s, 0); !slices.Equal(got, []Intent{Yellow}) {
		t.Fatal(got)
	}
}

func TestBoxesNeverComeFromPhoto(t *testing.T) {
	s := photo()
	s.State.Cars[0].InPits = domain.Reliable(true)
	var f families
	gap := flows.GapRetention
	for _, applied := range []Applied{{}, {Baseline: true, Gap: &gap}} {
		if got := evaluate(&f, s, applied, 0); len(got) != 0 {
			t.Fatal(got)
		}
	}
	event := flows.PitEvent{Cursor: flows.Cursor{Epoch: 1, Index: 1}, Sequence: 10, Car: 7, InPits: true}
	if got := evaluate(&f, s, Applied{Event: &event}, 0); !slices.Equal(got, []Intent{PitEntry}) {
		t.Fatal(got)
	}
	old, other, epoch := event, event, event
	old.Sequence, other.Car, epoch.Cursor.Epoch = 11, 8, 0 // futuro
	for _, wrong := range []flows.PitEvent{old, other, epoch} {
		if got := evaluate(&f, s, Applied{Event: &wrong}, 0); len(got) != 0 {
			t.Error(wrong, got)
		}
	}
	s.State.Cars[0].InPits = domain.Estimated(true)
	if got := evaluate(&f, s, Applied{Event: &event}, 0); len(got) != 0 {
		t.Fatal(got)
	}
}

func selected(t *testing.T, q *Queue, now time.Duration, intent Intent, preempts bool) Message {
	t.Helper()
	m, preempted, ok := q.next(now)
	if !ok || m.Intent != intent || preempted != preempts {
		t.Fatal(m.Intent.Key(), preempted, ok)
	}
	return m
}

func nothing(t *testing.T, q *Queue, now time.Duration) {
	t.Helper()
	if m, _, ok := q.next(now); ok {
		t.Fatal(m)
	}
}

func TestQueue(t *testing.T) {
	s := photo()
	var q Queue
	q.submit(message(t, PitEntry, s))
	s.Sequence++
	q.submit(message(t, PitEntry, s))
	if len(q.pending) != 1 || selected(t, &q, 0, PitEntry, false).Sequence != 11 {
		t.Fatal("coalescencia")
	}
	q.submit(message(t, Yellow, s))
	selected(t, &q, 0, Yellow, true) // la seguridad corta lo que no lo es
	q.submit(message(t, EngageLimiter, s))
	nothing(t, &q, 0) // bandera y limitador no se cortan
	q.submit(message(t, CarLeft, s))
	selected(t, &q, 0, CarLeft, true)
	q.submit(message(t, CarRight, s))
	nothing(t, &q, 0) // seguridad no se pisa
	q.finish()
	selected(t, &q, 0, CarRight, false)
	q.finish()
	selected(t, &q, 0, EngageLimiter, false)
	q.clear()
	q.submit(message(t, PitExit, s))
	q.submit(message(t, PitEntry, s))
	selected(t, &q, 0, PitExit, false)
	q.finish()
	nothing(t, &q, 10*time.Second)

	q.clear()
	for car := range MaxPending {
		m := message(t, PitEntry, s)
		m.subject.car = domain.CarID(car)
		if !q.submit(m) {
			t.Fatal(car)
		}
	}
	if q.submit(message(t, PitExit, s)) || !q.submit(message(t, CarLeft, s)) || len(q.pending) != MaxPending {
		t.Fatal("cola acotada")
	}
	q.clear()
	s.State.Player.Fuel.LevelL = domain.Reliable(1.0)
	q.submit(message(t, FuelOne, s))
	selected(t, &q, 0, FuelOne, false)
	q.submit(message(t, Yellow, s))
	s.State.Player.Fuel.LevelL = domain.Quality[float64]{}
	if !q.refresh(s) || len(q.pending) != 0 {
		t.Fatal("retirada", q.pending)
	}
	nothing(t, &q, 0)
}

func TestSpotterBoundaries(t *testing.T) {
	for _, c := range []struct {
		ahead, right float64
		existing     bool
		want         Intent
	}{
		{0, -2, false, CarLeft}, {0, 2, false, CarRight}, {0, 1.8, false, IntentNone}, {0, 20, false, CarRight},
		{0, 20.001, false, IntentNone}, {4.899, 2, false, CarRight}, {4.9, 2, false, IntentNone}, {-4.499, -2, false, CarLeft},
		{-4.5, -2, false, IntentNone}, {4.999, 2, true, CarRight}, {-5, -2, true, IntentNone},
		{math.NaN(), 2, false, IntentNone}, {0, math.Inf(1), false, IntentNone},
	} {
		if got := classify(c.ahead, c.right, c.existing); got != c.want {
			t.Error(c, got)
		}
	}
}

func moving() *domain.Snapshot {
	s := &domain.Snapshot{Epoch: 1, Sequence: 1}
	s.State.SourceState = domain.SourceStateLive
	s.State.Player = &domain.Player{Car: 1}
	s.State.Player.Telemetry.SpeedMps = domain.Reliable(40.0)
	for id, y := range []float64{0, 3} {
		s.State.Cars = append(s.State.Cars, domain.Car{ID: domain.CarID(id + 1), Pose: domain.Reliable(domain.Pose{YM: y}),
			VelocityMps: domain.Reliable([2]float64{40, 0}), InPits: domain.Reliable(false)})
	}
	return s
}

func TestSpotterAxesFilterAndEvidence(t *testing.T) {
	s := moving()
	expect := func(existing, want Intent) {
		t.Helper()
		if got := evaluateSpotter(s, existing); got != want {
			t.Fatal(got, want)
		}
	}
	expect(IntentNone, CarLeft)
	s.State.Cars[1].Pose = domain.Reliable(domain.Pose{YM: -3})
	expect(IntentNone, CarRight)
	third := s.State.Cars[1]
	third.ID, third.Pose = 3, domain.Reliable(domain.Pose{YM: 3})
	s.State.Cars = append(s.State.Cars, third)
	expect(IntentNone, ThreeWide)
	s.State.Cars = s.State.Cars[:2]
	s.State.Cars[0].Pose = domain.Reliable(domain.Pose{YawRad: math.Pi / 2})
	s.State.Cars[1].Pose = domain.Reliable(domain.Pose{XM: -3})
	expect(IntentNone, CarLeft)

	s = moving()
	for _, velocity := range [][2]float64{{28, 0}, {40, 12}, {52, 0}, {40, -12}} {
		s.State.Cars[1].VelocityMps = domain.Reliable(velocity)
		expect(IntentNone, IntentNone)
	}
	s.State.Cars[1].VelocityMps = domain.Reliable([2]float64{28.1, 11.9})
	expect(IntentNone, CarLeft)
	s.State.Cars[1].Pose = domain.Reliable(domain.Pose{XM: 4.95, YM: 3})
	expect(IntentNone, IntentNone)
	expect(CarLeft, CarLeft)

	for _, index := range []int{0, 1} {
		for _, q := range []domain.Quality[[2]float64]{{}, domain.Estimated([2]float64{math.NaN(), 0}), domain.Stale([2]float64{40, 0}), domain.Reliable([2]float64{math.NaN(), 0})} {
			s = moving()
			s.State.Cars[index].VelocityMps = q
			expect(CarLeft, IntentNone)
		}
		for _, q := range []domain.Quality[bool]{domain.Reliable(true), {}, domain.Estimated(false)} {
			s = moving()
			s.State.Cars[index].InPits = q
			expect(IntentNone, IntentNone)
		}
		s = moving()
		s.State.Cars[index].Pose = domain.Estimated(s.State.Cars[index].Pose.Value)
		expect(IntentNone, IntentNone)
		s = moving()
		s.State.Cars[index].VelocityMps = domain.Estimated([2]float64{40, 0})
		expect(IntentNone, CarLeft)
	}
	s = moving()
	s.State.Player.Telemetry.SpeedMps = domain.Reliable(9.9)
	expect(IntentNone, IntentNone)
	s = moving()
	s.State.SourceState = domain.SourceStateStale
	expect(IntentNone, IntentNone)
}

func TestSpotterAvailability(t *testing.T) {
	s := moving()
	s.State.Cars = append(s.State.Cars, domain.Car{ID: 8})
	expect := func(want ipc.Spotter) {
		t.Helper()
		if got := spotterAvailability(s); got != want {
			t.Fatal(got, want)
		}
	}
	expect(ipc.SpotterReady)
	s.State.Cars[0].InPits = domain.Reliable(true)
	expect(ipc.SpotterWaitingPitLane)
	s.State.Cars[0].InPits = domain.Reliable(false)
	s.State.Player.Telemetry.SpeedMps = domain.Reliable(5.0)
	expect(ipc.SpotterWaitingLowSpeed)
	s.State.Cars[0].Pose = domain.Stale(domain.Pose{})
	expect(ipc.SpotterUnavailableSpatial)
	s.State.Player = nil
	expect(ipc.SpotterWaitingPlayer)
	s.State.SourceState = domain.SourceStateLost
	expect(ipc.SpotterWaitingSource)
}

func TestRadioDeliversSpotterAndRetiresIt(t *testing.T) {
	s := moving()
	r := radio(t, LocaleEs, "")
	var out bytes.Buffer
	ingest(t, r, s, Applied{}, 0, &out)
	if said := spoken(lines(t, &out)); len(said) != 1 || said[0]["intent"] != "spotter.car_left" || said[0]["voice"] != "disabled" {
		t.Fatal(said)
	}
	s.Sequence++
	ingest(t, r, s, Applied{}, ms, &out)
	if out.Len() != 0 {
		t.Fatal(out.String())
	}
	s.Sequence++
	s.State.Cars[1].VelocityMps = domain.Quality[[2]float64]{}
	ingest(t, r, s, Applied{}, 2*ms, &out)
	if out.Len() != 0 {
		t.Fatal("un hueco no retira nada", out.String())
	}
	s.Sequence++
	ingest(t, r, s, Applied{}, ms+spotterClear, &out) // medio segundo sin verlo
	if !strings.Contains(out.String(), `"clear":true`) {
		t.Fatal(out.String())
	}
}

func TestRadioDeduplicatesAndClears(t *testing.T) {
	s := photo()
	s.State.Player.Fuel.LevelL = domain.Reliable(1.0)
	r := radio(t, LocaleIt, "")
	var out bytes.Buffer
	step := func(applied Applied, now time.Duration, want int) []map[string]any {
		t.Helper()
		ingest(t, r, s, applied, now, &out)
		got := lines(t, &out)
		if len(got) != want {
			t.Fatal(now, got)
		}
		return got
	}
	if first := step(Applied{}, 0, 2); first[1]["intent"] != "fuel.low_1l" || first[1]["locale"] != "it" || first[1]["voice"] != "disabled" {
		t.Fatal(first)
	}
	step(Applied{}, 499*ms, 0)
	if clear := step(Applied{}, 500*ms, 1); clear[0]["clear"] != true {
		t.Fatal(clear)
	}
	check(t, r.Tick(time.Second, &out))
	if out.Len() != 0 {
		t.Fatal("una foto congelada no reanima la radio")
	}
	s.Sequence++
	step(Applied{}, time.Second, 2)
	s.Sequence++
	s.State.Player.Fuel.LevelL = domain.Quality[float64]{}
	step(Applied{}, 1100*ms, 1)
	s.Sequence++
	gap := flows.GapRecordingDisabled
	step(Applied{Gap: &gap, Baseline: true}, 1200*ms, 1)
	s.Epoch++
	s.State.Player = nil
	step(Applied{}, 1300*ms, 1)
}

func TestVisualTTLExpiresWithoutRepeating(t *testing.T) {
	s := photo()
	s.State.Flags = domain.Reliable([]domain.Flag{blue(session)})
	r := radio(t, LocalePtBr, "")
	var out bytes.Buffer
	ingest(t, r, s, Applied{}, 0, &out)
	out.Reset()
	for step := range 50 {
		s.Sequence++
		ingest(t, r, s, Applied{}, time.Duration(step+1)*200*ms, &out)
	}
	if got := lines(t, &out); len(got) != 1 || got[0]["clear"] != true {
		t.Fatal(got)
	}
}

func TestLimiter(t *testing.T) {
	s := photo()
	s.State.Cars[0].InPits = domain.Reliable(true)
	s.State.Player.PitLimiterActive = domain.Reliable(false)
	s.State.Player.Telemetry.SpeedMps = domain.Reliable(10.0)
	var f families
	messages, _ := f.evaluate(s, &Applied{}, LocaleEs, 0)
	if !slices.Equal(intentsOf(messages), []Intent{EngageLimiter}) {
		t.Fatal(messages)
	}
	f.started(&messages[0])
	if got := say(&f, s, time.Second); len(got) != 0 {
		t.Fatal(got)
	}
	s.State.Player.PitLimiterActive = domain.Reliable(true)
	if messages[0].isCurrent(s) {
		t.Fatal("ya no aplica")
	}
	say(&f, s, time.Second)
	s.State.Cars[0].InPits = domain.Reliable(false)
	s.State.Cars[0].CurrentSector = domain.Reliable(uint8(0))
	if got := say(&f, s, 2*time.Second); !slices.Equal(got, []Intent{DisengageLimiter}) {
		t.Fatal("quitar no espera al límite de poner", got)
	}
	// Cada uno sí respeta el suyo.
	again := func(in bool, limiter bool, now time.Duration) []Intent {
		s.State.Cars[0].InPits, s.State.Player.PitLimiterActive = domain.Reliable(in), domain.Reliable(limiter)
		return say(&f, s, now)
	}
	if got := again(true, false, 3*time.Second); len(got) != 0 {
		t.Fatal("cadencia de 30 s de poner", got)
	}
	again(true, true, 4*time.Second)
	if got := again(false, true, 5*time.Second); len(got) != 0 {
		t.Fatal("cadencia de 30 s de quitar", got)
	}
	again(false, false, 6*time.Second)
	if got := again(true, false, 30*time.Second); !slices.Equal(got, []Intent{EngageLimiter}) {
		t.Fatal(got)
	}
	s.State.Cars[0].InPits, s.State.Player.PitLimiterActive = domain.Reliable(false), domain.Reliable(true)

	exit := message(t, DisengageLimiter, s)
	invalid := func(change func()) {
		t.Helper()
		s = photo()
		s.State.Cars[0].CurrentSector = domain.Reliable(uint8(0))
		s.State.Player.PitLimiterActive = domain.Reliable(true)
		s.State.Player.Telemetry.SpeedMps = domain.Reliable(10.0)
		change()
		if exit.isCurrent(s) || limiterIntent(s) != IntentNone && s.State.SourceState == domain.SourceStateLive {
			t.Fatal("evidencia insuficiente aceptada")
		}
	}
	for _, q := range []domain.Quality[bool]{{}, domain.Estimated(true), domain.Stale(true)} {
		invalid(func() { s.State.Player.PitLimiterActive = q })
	}
	for _, q := range []domain.Quality[float64]{{}, domain.Estimated(10.0), domain.Stale(10.0), domain.Reliable(5.0), domain.Reliable(math.NaN())} {
		invalid(func() { s.State.Player.Telemetry.SpeedMps = q })
	}
	for _, q := range []domain.Quality[bool]{{}, domain.Estimated(false), domain.Stale(false)} {
		invalid(func() { s.State.Cars[0].InPits = q })
	}
	invalid(func() { s.State.Cars[0].CurrentSector = domain.Reliable(uint8(1)) })
	invalid(func() { s.State.SourceState = domain.SourceStateStale })
	invalid(func() { s.State.Player.PitStopStopped = domain.Reliable(true) })
}

func TestPitSettingsGateLimiter(t *testing.T) {
	s := photo()
	s.State.Cars[0].InPits = domain.Reliable(true)
	s.State.Player.PitLimiterActive = domain.Reliable(false)
	s.State.Player.Telemetry.SpeedMps = domain.Reliable(10.0)
	r := radio(t, LocaleEs, "")
	configure(t, r, func(c *ipc.EngineerSettings2) { c.Families.Pitstops = false })
	var out bytes.Buffer
	ingest(t, r, s, Applied{}, 0, &out)
	if said := spoken(lines(t, &out)); len(said) != 0 {
		t.Fatal(said)
	}
	configure(t, r, func(*ipc.EngineerSettings2) {})
	s.Sequence++
	ingest(t, r, s, Applied{}, ms, &out)
	if said := spoken(lines(t, &out)); len(said) != 1 || said[0]["intent"] != "pitstops.engage_limiter" {
		t.Fatal(said)
	}
}

func TestStatusConnectionHistoryAndMissingVoice(t *testing.T) {
	r := radio(t, LocaleEs, "")
	if r.Status(0, nil).Connection != ipc.EngineerConnectionWaiting {
		t.Fatal("inicial")
	}
	s := moving()
	var out bytes.Buffer
	ingest(t, r, s, Applied{}, 0, &out)
	st := r.Status(0, nil)
	if st.Connection != ipc.EngineerConnectionLive || st.Spotter != ipc.SpotterReady || !st.TelemetryPlayerAvailable || *st.Epoch != 1 {
		t.Fatal(st)
	}
	check(t, r.Tick(500*ms, &out))
	if st := r.Status(0, nil); st.Connection != ipc.EngineerConnectionStale || st.Spotter != ipc.SpotterWaitingSource {
		t.Fatal(st)
	}
	s.Sequence++
	ingest(t, r, s, Applied{}, 501*ms, &out)
	if r.Status(0, nil).Connection != ipc.EngineerConnectionLive {
		t.Fatal("recuperación")
	}
	configure(t, r, func(c *ipc.EngineerSettings2) { c.Enabled = false })
	s.Sequence++
	ingest(t, r, s, Applied{}, 502*ms, &out)
	if r.Status(0, nil).Spotter != ipc.SpotterDisabled {
		t.Fatal("apagado")
	}
	check(t, r.Clear())
	if r.Status(0, nil).Connection != ipc.EngineerConnectionDisconnected {
		t.Fatal("desconectado")
	}

	r = radio(t, LocaleEs, "")
	configure(t, r, func(c *ipc.EngineerSettings2) { c.Volume = 100 })
	s = photo()
	s.State.Player.Fuel.LevelL = domain.Reliable(1.0)
	s.State.Flags = domain.Reliable([]domain.Flag{yellow(session)})
	ingest(t, r, s, Applied{}, 0, &out)
	st = r.Status(100, nil)
	history := st.Delivery.History
	if len(history) != 2 || history[0].ID == history[1].ID || history[0].Audio != ipc.AudioOutcomeMissing || !history[1].TextEmitted ||
		st.Delivery.Speaking || st.Delivery.Pending != 0 || history[1].Message != *r.LastMessage() || st.Voice.ClipsConfigured || st.Voice.Error == nil {
		t.Fatal(st.Delivery)
	}
	for sequence := 2; sequence <= 70; sequence++ {
		s.Sequence, s.Epoch = uint64(sequence), uint64(sequence)
		ingest(t, r, s, Applied{}, time.Duration(sequence)*ms, &out)
	}
	if st = r.Status(100, nil); len(st.Delivery.History) != HistoryLimit || st.Delivery.Evicted != 140-HistoryLimit {
		t.Fatal(len(st.Delivery.History), st.Delivery.Evicted)
	}
}

// fakeVoice no abre ningún dispositivo de audio.
type fakeVoice struct{ until time.Duration }

func (v *fakeVoice) clip(Locale, Intent, uint8) (time.Duration, error) { return 2 * time.Second, nil }
func (v *fakeVoice) play(_ Locale, _ Intent, _, _, _ uint8, now time.Duration) (bool, error) {
	v.until = now + 4*time.Second
	return true, nil
}
func (v *fakeVoice) stop() error { v.until = 0; return nil }
func (v *fakeVoice) tick(now time.Duration) (bool, error) {
	if v.until != 0 && now >= v.until {
		v.until = 0
		return true, nil
	}
	return false, nil
}

func TestWithdrawingAudioKeepsPendingPitEvent(t *testing.T) {
	s := photo()
	s.Sequence = 1
	s.State.Player.Fuel.LevelL = domain.Reliable(1.0)
	r := radio(t, LocaleEs, "fixture")
	r.voice = &fakeVoice{}
	var out bytes.Buffer
	ingest(t, r, s, Applied{}, 0, &out)
	if !r.Status(0, nil).Delivery.Speaking {
		t.Fatal("no suena")
	}
	s.Sequence = 2
	s.State.Cars[0].InPits = domain.Reliable(true)
	event := flows.PitEvent{Cursor: flows.Cursor{Epoch: 1, Index: 1}, Sequence: 2, Car: 7, InPits: true}
	ingest(t, r, s, Applied{Event: &event}, 100*ms, &out)
	if r.Status(0, nil).Delivery.Pending != 1 {
		t.Fatal("pendiente")
	}
	s.Sequence = 3
	s.State.Player.Fuel.LevelL = domain.Reliable(20.0)
	ingest(t, r, s, Applied{}, 200*ms, &out)
	// Repostado a media frase: se acaba, y el paso por boxes espera detrás.
	if st := r.Status(0, nil).Delivery; len(st.History) != 1 || st.History[0].Audio != ipc.AudioOutcomeStarted || st.Pending != 1 {
		t.Fatal(st)
	}
	for at := 600 * ms; at <= 4200*ms; at += 400 * ms {
		s.Sequence++
		ingest(t, r, s, Applied{}, at, &out)
	}
	st := r.Status(0, nil).Delivery
	said := spoken(lines(t, &out))
	if len(st.History) != 2 || st.History[0].Audio != ipc.AudioOutcomeFinished || st.History[1].Message.Intent != "pitstops.entry" ||
		st.Pending != 0 || len(said) != 2 || said[1]["intent"] != "pitstops.entry" || said[1]["voice"] != "started" {
		t.Fatal(st, said)
	}
}
