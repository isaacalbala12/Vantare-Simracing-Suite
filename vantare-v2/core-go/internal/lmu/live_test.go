package lmu

import (
	"errors"
	"reflect"
	"slices"
	"testing"
	"time"

	"vantare/core/internal/adapter"
	"vantare/core/internal/core"
	"vantare/core/internal/domain"
)

// scripted es un adaptador en vivo sobre una fuente simulada de build 1.3.0.0.
func scripted(t testing.TB, source *scriptedSource, opens *int) *Lmu {
	l := newLive(func() (frameSource, string, error) {
		*opens++
		return source, build13, nil
	})
	t.Cleanup(func() { _ = l.Close() })
	return l
}

func step(t testing.TB, c *core.Core, l *Lmu, at int) domain.State {
	t.Helper()
	if err := c.Step(l, ms(at)); err != nil {
		t.Fatal(err)
	}
	return latestPhoto(c).State
}

func TestOpenFailuresKeepTheirDiagnosisDuringRetry(t *testing.T) {
	for _, failure := range []error{
		adapter.ErrDisconnected,
		adapter.RejectedError(errSeveralProcesses.Error()),
		adapter.RejectedError("build de LMU 9 sin layout verificado"),
	} {
		opens := 0
		l := newLive(func() (frameSource, string, error) { opens++; return nil, "", failure })
		for _, at := range []int{0, 10, 16, 500, 999} {
			if _, ok, err := l.Poll(ms(at)); ok || err != failure {
				t.Errorf("%v a %d ms: %v", failure, at, err)
			}
		}
		same(t, "una apertura por intervalo", opens, 1)
		if _, _, err := l.Poll(ms(1000)); err != failure || opens != 2 {
			t.Errorf("reintento: %v, %d", err, opens)
		}
	}
}

func TestLateReadsKeepThePhaseAndSkipMissedFrames(t *testing.T) {
	opens := 0
	source := &scriptedSource{frame: real44(t)}
	l := scripted(t, source, &opens)
	for _, poll := range []struct{ at, next time.Duration }{
		{0, readInterval}, {readInterval + ms(2), 2 * readInterval}, {10*readInterval + ms(3), 11 * readInterval},
		{10*readInterval + ms(4), 11 * readInterval},
	} {
		if _, _, err := l.Poll(poll.at); err != nil {
			t.Fatal(err)
		}
		next, ok := l.NextPoll()
		same(t, "siguiente", next, poll.next)
		same(t, "hay siguiente", ok, true)
	}
}

func TestPublishesChangesAndStallsButNotRepeats(t *testing.T) {
	opens := 0
	source := &scriptedSource{frame: real44(t)}
	l := scripted(t, source, &opens)
	poll := func(at int) (domain.Observation, bool) {
		t.Helper()
		o, ok, err := l.Poll(ms(at))
		if err != nil {
			t.Fatal(err)
		}
		return o, ok
	}
	first, ok := poll(0)
	if !ok || len(first.State.Cars) != 44 || first.Origin.Source.Kind != domain.SourceKindLive || first.Origin.ReceivedAt != 0 {
		t.Fatalf("primera: %v, %d", ok, len(first.State.Cars))
	}
	for _, at := range []int{5, 20} {
		if _, ok := poll(at); ok {
			t.Errorf("repetida a %d ms", at)
		}
	}
	stale, ok := poll(600)
	if !ok || stale.State.Cars[0].Position.Level != domain.QualityStale {
		t.Fatalf("sin caducar: %v", ok)
	}
	if _, ok := poll(700); ok {
		t.Error("ya publicado como caducado")
	}
	put64(source.frame, scoringBase+43*scoringStride+420, 0.5)
	if _, ok := poll(720); !ok {
		t.Error("un frame distinto se publica")
	}
	source.frame = fixture(t, fixtureRoot+"lmu-menu-fixture.bin")
	if menu, ok := poll(740); !ok || len(menu.State.Cars) != 0 {
		t.Error("menú")
	}
	source.err = errUnstable
	if _, ok := poll(760); ok || source.closes != 0 {
		t.Error("una lectura rasgada no publica ni cierra")
	}
}

func TestBrokenFrameIsRejectedAndLeavesTheSourceOpen(t *testing.T) {
	opens := 0
	source := &scriptedSource{frame: real44(t)}
	put32(source.frame, 1736, 105)
	l := scripted(t, source, &opens)
	var rejected adapter.RejectedError
	if _, ok, err := l.Poll(0); ok || !errors.As(err, &rejected) || source.closes != 0 {
		t.Fatalf("%v, cierres %d", err, source.closes)
	}
	source.frame = real44(t)
	if _, ok, err := l.Poll(ms(20)); !ok || err != nil {
		t.Errorf("no se recupera: %v", err)
	}
}

func TestCloseReleasesTheSourceAndStopsPolling(t *testing.T) {
	opens := 0
	source := &scriptedSource{frame: real44(t)}
	l := scripted(t, source, &opens)
	if _, _, err := l.Poll(0); err != nil {
		t.Fatal(err)
	}
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	if err := l.Close(); err != nil || source.closes != 1 {
		t.Errorf("cierres %d, %v", source.closes, err)
	}
	if _, ok := l.NextPoll(); ok {
		t.Error("cerrado sigue pidiendo lecturas")
	}
	if _, ok, err := l.Poll(time.Hour); ok || !errors.Is(err, adapter.ErrDisconnected) || opens != 1 {
		t.Errorf("reabre tras cerrar: %v, %d", err, opens)
	}
}

func TestFrozenClockWithLiveRestPreservesData(t *testing.T) {
	opens := 0
	l := scripted(t, &scriptedSource{frame: real44(t)}, &opens)
	c := core.New(1)
	defer c.Close()
	session(t, &l.t, `{"inRealtime":true,"gamePhase":5,"session":"PRACTICE1"}`, 0)
	original := step(t, c, l, 0)
	for at := 250; at <= 6000; at += 250 {
		session(t, &l.t, `{"inRealtime":false,"gamePhase":5,"session":"PRACTICE1"}`, ms(at))
		// Una ronda REST recibida obliga a observar aunque la memoria no cambie.
		o := see(t, &l.t, real44(t), build13, ms(at))
		if err := c.Observe(&o); err != nil {
			t.Fatal(err)
		}
		c.Tick(ms(at))
		if at < 500 {
			continue
		}
		preserved := latestPhoto(c).State
		same(t, "estado", preserved.SourceState, domain.SourceStatePaused)
		situation := original.DrivingSituation
		if at >= 750 {
			situation = domain.DrivingSituationPaused
		}
		same(t, "situación", preserved.DrivingSituation, situation)
		preserved.SourceState, preserved.DrivingSituation = original.SourceState, original.DrivingSituation
		if !reflect.DeepEqual(preserved, original) {
			t.Fatalf("la pausa cambia datos a %d ms", at)
		}
	}
	same(t, "con la sesión vigente", step(t, c, l, 6499).SourceState, domain.SourceStatePaused)
	state := step(t, c, l, 6500)
	same(t, "REST parado", state.SourceState, domain.SourceStateStale)
	same(t, "posición", state.Cars[0].Position.Level, domain.QualityStale)
}

func TestResumingAPauseIsImmediateAndUnrelatedRestCannotConfirmIt(t *testing.T) {
	for _, test := range []struct {
		session string
		want    domain.SourceState
	}{{"PRACTICE1", domain.SourceStatePaused}, {"RACE1", domain.SourceStateStale}} {
		opens := 0
		source := &scriptedSource{frame: real44(t)}
		l := scripted(t, source, &opens)
		c := core.New(1)
		step(t, c, l, 0)
		session(t, &l.t, `{"session":"`+test.session+`","inRealtime":false}`, ms(500))
		same(t, test.session, step(t, c, l, 500).SourceState, test.want)
		if test.want == domain.SourceStatePaused {
			put64(source.frame, 1700, 112.8)
			state := step(t, c, l, 520)
			same(t, "reanudado", state.SourceState, domain.SourceStateLive)
			same(t, "posición actual", state.Cars[0].Position.Level, domain.QualityReliable)
		}
		c.Close()
	}
}

func TestResumingScoringDoesNotHideAFrozenPlayerClock(t *testing.T) {
	opens := 0
	source := &scriptedSource{frame: real44(t)}
	put64(source.frame, playerTelemetry+12, 112.6)
	l := scripted(t, source, &opens)
	c := core.New(1)
	defer c.Close()
	step(t, c, l, 0)
	session(t, &l.t, `{"session":"PRACTICE1"}`, ms(500))
	same(t, "pausa", step(t, c, l, 500).SourceState, domain.SourceStatePaused)
	put64(source.frame, 1700, 112.8)
	state := step(t, c, l, 520)
	same(t, "en vivo", state.SourceState, domain.SourceStateLive)
	same(t, "entradas", state.Capabilities.DriverInputs, domain.CapabilityWithData)
	same(t, "acelerador", state.Player.Telemetry.Throttle.Level, domain.QualityStale)
}

func TestIndependentStallsKeepTheLatestScoringAndLastPlayer(t *testing.T) {
	opens := 0
	source := &scriptedSource{frame: real44(t)}
	put64(source.frame, playerTelemetry+12, 112.6)
	l := scripted(t, source, &opens)
	c := core.New(1)
	defer c.Close()
	player := *step(t, c, l, 0).Player
	put64(source.frame, 1700, 113)
	same(t, "caducado", step(t, c, l, 500).SourceState, domain.SourceStateStale)
	put64(source.frame, 1700, 113.2)
	latestState := step(t, c, l, 700)
	same(t, "en vivo", latestState.SourceState, domain.SourceStateLive)
	same(t, "entradas", latestState.Capabilities.DriverInputs, domain.CapabilityWithData)
	session(t, &l.t, `{"session":"PRACTICE1"}`, ms(1200))
	paused := step(t, c, l, 1200)
	same(t, "pausa", paused.SourceState, domain.SourceStatePaused)
	if !reflect.DeepEqual(paused.Cars, latestState.Cars) || !reflect.DeepEqual(paused.Session, latestState.Session) {
		t.Error("la pausa no conserva el último scoring")
	}
	if !reflect.DeepEqual(*paused.Player, player) {
		t.Errorf("jugador: %+v, esperado %+v", paused.Player, player)
	}
	same(t, "entradas en pausa", paused.Capabilities.DriverInputs, domain.CapabilityFresh)
}

func TestReplayDeliversOneEventPerPollOnceDue(t *testing.T) {
	r := NewReplay(build13, []ReplayEvent{
		{Kind: ReplayEventRest, At: ms(50), Standings: []byte("[]"), Session: []byte("{}")},
		{Kind: ReplayEventShm, At: ms(100), Frame: real44(t)},
	})
	for _, at := range []int{50, 99} {
		if _, ok, err := r.Poll(ms(at)); ok || err != nil {
			t.Errorf("a %d ms: %v, %v", at, ok, err)
		}
	}
	o, ok, err := r.Poll(ms(100))
	if !ok || err != nil || o.Origin.ReceivedAt != ms(100) || o.Origin.Source.Kind != domain.SourceKindReplay {
		t.Fatalf("%v, %v", ok, err)
	}
	if _, ok, err := r.Poll(time.Second); ok || err != nil {
		t.Errorf("agotado: %v, %v", ok, err)
	}
}

func TestReplayRestRoundRepublishesTheLatestFrame(t *testing.T) {
	body := []byte(`[{"slotID":1,"carNumber":"7","vehicleName":"DKR Engineering #3:ELMS25"}]`)
	r := NewReplay(build13, []ReplayEvent{
		{Kind: ReplayEventShm, Frame: real44(t)},
		{Kind: ReplayEventRest, At: ms(20), Standings: body, StandingsStarted: ms(20), Session: []byte("{}"), SessionStarted: ms(20)},
	})
	first, _, err := r.Poll(0)
	if err != nil {
		t.Fatal(err)
	}
	same(t, "sin REST", first.State.Cars[0].Number, "")
	joined, ok, err := r.Poll(ms(20))
	if !ok || err != nil || joined.Origin.ReceivedAt != ms(20) {
		t.Fatalf("%v, %v", ok, err)
	}
	same(t, "con REST", joined.State.Cars[0].Number, "7")
}

func TestReplayRejectsBrokenBodiesAndFramesAndContinues(t *testing.T) {
	r := NewReplay(build13, []ReplayEvent{
		{Kind: ReplayEventShm, Frame: make([]byte, 10)},
		{Kind: ReplayEventRest, At: ms(10), Standings: []byte("not json"), Session: []byte("{}")},
		{Kind: ReplayEventShm, At: ms(20), Frame: real44(t)},
	})
	for _, at := range []int{0, 10} {
		var rejected adapter.RejectedError
		if _, ok, err := r.Poll(ms(at)); ok || !errors.As(err, &rejected) {
			t.Errorf("a %d ms: %v", at, err)
		}
	}
	if _, ok, err := r.Poll(ms(20)); !ok || err != nil {
		t.Errorf("no continúa: %v", err)
	}
}

func TestSameEventsGiveIdenticalObservations(t *testing.T) {
	run := func() []domain.Observation {
		r, err := OpenReplay(corpusPath)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Close()
		var all []domain.Observation
		for range 600 {
			now, _ := r.NextRecordedAt()
			o, ok, err := r.Poll(now)
			if !ok || err != nil {
				t.Fatal(err)
			}
			all = append(all, o)
		}
		return all
	}
	if first, second := run(), run(); !reflect.DeepEqual(first, second) {
		t.Error("dos reproducciones difieren")
	}
}

func TestFreshnessDetailNamesTheLMUEvidence(t *testing.T) {
	r := NewReplay(build13, nil)
	var snapshot domain.Snapshot
	for _, state := range []domain.SourceState{
		domain.SourceStateWaiting, domain.SourceStateLive, domain.SourceStatePaused, domain.SourceStateStale, domain.SourceStateLost,
	} {
		for _, inputs := range []domain.Capability{domain.CapabilityFresh, domain.CapabilityWithData} {
			snapshot.State.SourceState, snapshot.State.Capabilities.DriverInputs = state, inputs
			detail := r.FreshnessDetail(&snapshot)
			want := state == domain.SourceStatePaused || state == domain.SourceStateStale ||
				state == domain.SourceStateLive && inputs == domain.CapabilityWithData
			if (detail != "") != want || want && !slices.Equal([]byte(detail[:4]), []byte("LMU:")) {
				t.Errorf("estado %d, entradas %d: %q", state, inputs, detail)
			}
		}
	}
}
