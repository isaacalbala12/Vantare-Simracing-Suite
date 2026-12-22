package flows

import (
	"encoding/json"
	"math"
	"strings"
	"testing"
	"time"

	"vantare/core/internal/domain"
	"vantare/core/internal/jsonx"
)

func sessionSnapshot(session uint64, car domain.CarID, laps uint32, sourceMs uint64) *domain.Snapshot {
	at := time.Duration(sourceMs) * time.Millisecond
	sector := domain.Reliable(30.0)
	return &domain.Snapshot{
		Epoch:    7,
		Sequence: sourceMs + 1,
		Origin:   domain.Origin{SourceTime: at, HasSourceTime: true, ReceivedAt: at},
		State: domain.State{
			Session: domain.Session{
				ID:        domain.SessionID(session),
				Kind:      domain.Reliable(domain.SessionKind{Tag: domain.SessionKindPractice}),
				TrackName: domain.Stale("Spa"),
				ElapsedS:  domain.Reliable(at.Seconds()),
			},
			Player: &domain.Player{Car: car},
			Cars: []domain.Car{{
				ID: car, Vehicle: "Porsche", Class: &domain.Class{ID: 1, Name: "GTE"},
				Position: domain.Stale[uint32](3), ClassPosition: domain.Estimated[uint32](2),
				Laps: domain.Reliable(laps), LastLapS: domain.Reliable(90.0), BestLapS: domain.Reliable(89.5),
				LastSectorsS: []domain.Quality[float64]{sector, sector, sector},
			}},
		},
	}
}

type tracked struct {
	t       *testing.T
	tracker SessionTracker
}

// see observa y compara las órdenes en el cable, byte a byte.
func (s *tracked) see(snap *domain.Snapshot, wall uint64, want ...string) {
	s.t.Helper()
	compareCommands(s.t, s.tracker.Observe(nil, snap, wall), want)
}

func (s *tracked) finish(wall uint64, want ...string) {
	s.t.Helper()
	compareCommands(s.t, s.tracker.Finish(nil, wall), want)
}

func compareCommands(t *testing.T, events []SessionEvent, want []string) {
	t.Helper()
	var got []string
	for i := range events {
		b, err := jsonx.Marshal(events[i].command())
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, string(b))
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("órdenes:\n%s\nquería:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

const openPractice = `["session-open",{"className":"GTE","epoch":7,"kind":"practice","kindText":"","session":1,"startedAtMs":100,"trackName":"Spa","vehicle":"Porsche"}]`

func lapOrder(car, lap, official, sectors string) string {
	return `["lap",{"car":` + car + `,"epoch":7,"lap":` + lap + `,"officialMs":` + official + `,"sectorMs":` + sectors + `,"session":1}]`
}

func TestOpeningHasExactMetadataAndUnchangedPhotosHaveNoEvents(t *testing.T) {
	s := &tracked{t: t}
	first := sessionSnapshot(1, 7, 0, 0)
	s.see(first, 100, openPractice)
	dst := make([]SessionEvent, 0, 4)
	if n := testing.AllocsPerRun(1000, func() { dst = s.tracker.Observe(dst[:0], first, 101) }); n != 0 || len(dst) != 0 {
		t.Fatalf("foto repetida: %v reservas, %d eventos", n, len(dst))
	}
}

func TestOfficialTimesBelongToTheCompletedLap(t *testing.T) {
	for _, delayed := range []bool{false, true} {
		s := &tracked{t: t}
		s.see(sessionSnapshot(1, 7, 0, 0), 100, openPractice)
		crossed := sessionSnapshot(1, 7, 1, 1000)
		if delayed {
			s.see(crossed, 200)
		}
		crossed.Origin.SourceTime = 2 * time.Second
		crossed.State.Cars[0].LastLapS = domain.Reliable(91.234)
		crossed.State.Cars[0].LastSectorsS = []domain.Quality[float64]{domain.Reliable(31.0), domain.Reliable(32.0), domain.Reliable(28.234)}
		s.see(crossed, 300, lapOrder("7", "0", "91234", "[31000,32000,28234]"))
		s.see(crossed, 400)
	}
}

func TestPendingLapTimesOutOnTheSourceClock(t *testing.T) {
	s := &tracked{t: t}
	s.see(sessionSnapshot(1, 7, 0, 0), 100, openPractice)
	s.see(sessionSnapshot(1, 7, 1, 1000), 200)
	s.see(sessionSnapshot(1, 7, 1, 3999), math.MaxUint64)
	s.see(sessionSnapshot(1, 7, 1, 4000), 400, lapOrder("7", "0", "null", "null"))
	s.see(sessionSnapshot(1, 7, 1, 5000), 500)
}

func TestNonReliableTimeWaitsAndNonReliableSectorMakesSectorsNull(t *testing.T) {
	s := &tracked{t: t}
	s.see(sessionSnapshot(1, 7, 0, 0), 100, openPractice)
	next := sessionSnapshot(1, 7, 1, 1000)
	next.State.Cars[0].LastLapS = domain.Stale(91.0)
	s.see(next, 200)
	next.Origin.SourceTime = 2 * time.Second
	next.State.Cars[0].LastLapS = domain.Reliable(91.0)
	next.State.Cars[0].LastSectorsS[1] = domain.Estimated(30.0)
	s.see(next, 300, lapOrder("7", "0", "91000", "null"))
}

func TestSessionChangeFlushesTheLapBeforeClose(t *testing.T) {
	s := &tracked{t: t}
	s.see(sessionSnapshot(1, 7, 0, 0), 100, openPractice)
	last := sessionSnapshot(1, 7, 1, 1000)
	last.State.Cars[0].Position = domain.Stale[uint32](8)
	last.State.Cars[0].ClassPosition = domain.Stale[uint32](4)
	s.see(last, 200)
	s.see(sessionSnapshot(2, 7, 0, 2000), 900,
		lapOrder("7", "0", "null", "null"),
		`["session-close",{"bestLapMs":89500,"endReason":"sessionChanged","endedAtMs":200,"epoch":7,"finalClassPosition":4,"finalPosition":8,"lapsCompleted":1,"session":1,"simElapsedS":1.0}]`,
		strings.Replace(strings.Replace(openPractice, `"session":1`, `"session":2`, 1), `:100`, `:900`, 1))
}

func TestCarChangeKeepsTheSummaryAndResetsBothLapBaselines(t *testing.T) {
	s := &tracked{t: t}
	s.see(sessionSnapshot(1, 7, 0, 0), 100, openPractice)
	s.see(sessionSnapshot(1, 7, 1, 1000), 200)
	other := sessionSnapshot(1, 9, 50, 2000)
	other.State.Cars[0].Vehicle = "Ferrari"
	other.State.Cars[0].LastLapS = domain.Reliable(120.0)
	s.see(other, 300, lapOrder("7", "0", "null", "null"))
	s.see(other, 400)
	other.Origin.SourceTime = 3 * time.Second
	other.State.Cars[0].Laps = domain.Reliable[uint32](51)
	other.State.Cars[0].LastLapS = domain.Reliable(121.0)
	other.State.Cars[0].Position = domain.Stale[uint32](5)
	other.State.Cars[0].BestLapS = domain.Reliable(119.0)
	s.see(other, 500, lapOrder("9", "50", "121000", "[30000,30000,30000]"))
	s.finish(600, `["session-close",{"bestLapMs":119000,"endReason":"coreStopped","endedAtMs":600,"epoch":7,"finalClassPosition":2,"finalPosition":5,"lapsCompleted":51,"session":1,"simElapsedS":2.0}]`)
}

func TestKindQualityAndMissingClassAreExplicit(t *testing.T) {
	race, quali := domain.SessionKind{Tag: domain.SessionKindRace}, domain.SessionKind{Tag: domain.SessionKindQualifying}
	for _, c := range []struct {
		kind       domain.Quality[domain.SessionKind]
		want, text string
	}{
		{domain.Reliable(domain.SessionKind{Tag: domain.SessionKindOther, Other: "warmup"}), "other", "warmup"},
		{domain.Estimated(race), "unknown", ""},
		{domain.Stale(quali), "unknown", ""},
		{domain.Reliable(race), "race", ""},
		{domain.Reliable(quali), "qualifying", ""},
	} {
		frame := sessionSnapshot(1, 7, 0, 0)
		frame.State.Session.Kind = c.kind
		frame.State.Cars[0].Class = nil
		var tracker SessionTracker
		compareCommands(t, tracker.Observe(nil, frame, 100), []string{
			`["session-open",{"className":"","epoch":7,"kind":"` + c.want + `","kindText":"` + c.text + `","session":1,"startedAtMs":100,"trackName":"Spa","vehicle":"Porsche"}]`,
		})
	}
}

func TestNoPlayerNeverOpensASummary(t *testing.T) {
	s := &tracked{t: t}
	frame := sessionSnapshot(1, 7, 0, 0)
	frame.State.Player = nil
	s.see(frame, 100)
	frame.State.Player = &domain.Player{Car: 9}
	s.see(frame, 200)
	s.finish(300)
}

func closeOrder(t *testing.T, events []SessionEvent, i int) map[string]any {
	t.Helper()
	b, _ := json.Marshal(events[i].command()[1])
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestFinishFlushesPendingAndZeroBestLapIsAbsent(t *testing.T) {
	var tracker SessionTracker
	tracker.Observe(nil, sessionSnapshot(1, 7, 0, 0), 100)
	frame := sessionSnapshot(1, 7, 1, 1000)
	frame.State.Cars[0].BestLapS = domain.Reliable(0.0)
	if len(tracker.Observe(nil, frame, 200)) != 0 {
		t.Fatal("sin eventos")
	}
	events := tracker.Finish(nil, 900)
	if len(events) != 2 || events[0].Tag != SessionLap || events[1].Tag != SessionClose {
		t.Fatalf("%+v", events)
	}
	if m := closeOrder(t, events, 1); m["bestLapMs"] != nil || m["endedAtMs"] != 900.0 {
		t.Fatal(m)
	}
	if len(tracker.Finish(nil, 1000)) != 0 {
		t.Fatal("cerrada")
	}
}

func TestALastFrameWithoutThePlayerStillSetsTheEndClock(t *testing.T) {
	var tracker SessionTracker
	tracker.Observe(nil, sessionSnapshot(1, 7, 0, 0), 100)
	last := sessionSnapshot(1, 7, 0, 2000)
	last.State.Player = nil
	tracker.Observe(nil, last, 300)
	events := tracker.Observe(nil, sessionSnapshot(2, 7, 0, 3000), 900)
	if m := closeOrder(t, events, 0); m["endedAtMs"] != 300.0 || m["simElapsedS"] != 2.0 || m["finalPosition"] != 3.0 {
		t.Fatal(m)
	}
}

func TestEpochChangeClosesAndOpens(t *testing.T) {
	var tracker SessionTracker
	frame := sessionSnapshot(1, 7, 0, 0)
	tracker.Observe(nil, frame, 100)
	frame.Epoch = 8
	events := tracker.Observe(nil, frame, 200)
	if len(events) != 2 || events[0].Tag != SessionClose || events[0].Epoch != 7 ||
		events[0].EndedAtMs != 100 || events[1].Epoch != 8 {
		t.Fatalf("%+v", events)
	}
}

func TestReceivedClockAndBoundedUTF8(t *testing.T) {
	var tracker SessionTracker
	frame := sessionSnapshot(1, 7, 0, 0)
	frame.Origin.HasSourceTime = false
	frame.State.Cars[0].Vehicle = strings.Repeat("€", 200)
	opened := tracker.Observe(nil, frame, 100)
	if opened[0].Vehicle != strings.Repeat("€", 85) {
		t.Fatal(opened[0].Vehicle)
	}
	frame.State.Cars[0].Laps = domain.Reliable[uint32](1)
	frame.Origin.ReceivedAt = time.Second
	if len(tracker.Observe(nil, frame, 100)) != 0 {
		t.Fatal("esperando")
	}
	frame.Origin.ReceivedAt = 4 * time.Second
	events := tracker.Observe(nil, frame, 100)
	if len(events) != 1 || events[0].OfficialMs != nil {
		t.Fatalf("%+v", events)
	}
}

func TestReliableZeroTimesRemainValues(t *testing.T) {
	s := &tracked{t: t}
	s.see(sessionSnapshot(1, 7, 0, 0), 100, openPractice)
	next := sessionSnapshot(1, 7, 1, 1000)
	zero := domain.Reliable(0.0)
	next.State.Cars[0].LastLapS = zero
	next.State.Cars[0].LastSectorsS = []domain.Quality[float64]{zero, zero, zero}
	next.State.Cars[0].BestLapS = zero
	s.see(next, 200, lapOrder("7", "0", "0", "[0,0,0]"))
}

func TestCounterJumpsAndDrops(t *testing.T) {
	s := &tracked{t: t}
	s.see(sessionSnapshot(1, 7, 0, 0), 100, openPractice)
	next := sessionSnapshot(1, 7, 3, 1000)
	next.State.Cars[0].LastLapS = domain.Reliable(91.0)
	s.see(next, 200, lapOrder("7", "2", "91000", "[30000,30000,30000]"))
	next.State.Cars[0].Laps = domain.Reliable[uint32](1)
	next.Origin.SourceTime = 2 * time.Second
	s.see(next, 300)
	next.State.Cars[0].Laps = domain.Reliable[uint32](3)
	next.State.Cars[0].LastLapS = domain.Reliable(92.0)
	next.Origin.SourceTime = 3 * time.Second
	s.see(next, 400, lapOrder("7", "2", "92000", "[30000,30000,30000]"))
}
