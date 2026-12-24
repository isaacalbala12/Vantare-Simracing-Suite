package app

import (
	"bytes"
	"log"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"vantare/core/internal/core"
	"vantare/core/internal/domain"
	"vantare/core/internal/planreserve"
)

const spa = "Circuit de Spa-Francorchamps"

func writePlans(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func onePlan(track, class string, laps float64) string {
	return string(planreserve.Marshal([]planreserve.Plan{{Track: track, Class: class, FuelLaps: laps, RaceLaps: 40, RaceMinutes: 60, AcceptedAt: "2026-12-24T12:00:00Z"}}, ""))
}

func logged(t *testing.T) *bytes.Buffer {
	var out bytes.Buffer
	previous := log.Writer()
	log.SetOutput(&out)
	t.Cleanup(func() { log.SetOutput(previous) })
	return &out
}

// obedient corre 40 vueltas en Spa con depósito para 15, parando donde dice el
// consejo y cargando lo que dice. Da las vueltas que sobran al cruzar la meta.
func obedient(t *testing.T, reserves *planReserves) float64 {
	t.Helper()
	const laps, perLap, tank, pace = 40, 4.0, 60.0, 60.0
	c, s := core.New(1), newStrategist(wantsStrategy, reserves)
	defer c.Close()
	c.Strategy = s
	level, used, stop, add := tank, 0.0, uint32(0), 0.0
	var photo domain.Photo
	for i := 0; ; i++ {
		at := time.Duration(i) * 500 * time.Millisecond
		lap := at.Seconds() / pace
		if lap >= laps {
			return level / perLap
		}
		now := uint32(lap)
		level -= lap*perLap - used
		used = lap * perLap
		if level < 0 {
			t.Fatalf("tirado en la vuelta %d", now+1)
		}
		pits := stop > 0 && now == stop && lap-float64(now) < .05
		if pits && add > 0 {
			level, add = min(tank, level+add), 0
		}
		o := domain.DefaultObservation()
		o.Origin.ReceivedAt, o.Origin.SourceTime, o.Origin.HasSourceTime = at, at, true
		o.State = domain.State{SourceState: domain.SourceStateLive, DrivingSituation: domain.DrivingSituationOnTrack,
			Session: domain.Session{ID: 1, Kind: domain.Reliable(domain.SessionKind{Tag: domain.SessionKindRace}), GamePhase: domain.PhaseGreen,
				TrackName: domain.Reliable(spa), TrackLengthM: domain.Reliable(7000.0), LapsTotal: domain.Reliable(uint32(laps))},
			Player: &domain.Player{Car: 1, Fuel: domain.Fuel{LevelL: domain.Reliable(level), CapacityL: domain.Reliable(tank)}},
			Cars: []domain.Car{{ID: 1, Class: &domain.Class{Name: "LMP2"}, Position: domain.Reliable(uint32(1)), Laps: domain.Reliable(now),
				InPits: domain.Reliable(pits), LapDistanceM: domain.Reliable((lap - math.Floor(lap)) * 7000), EstimatedLapS: domain.Reliable(pace)}}}
		if err := c.Observe(&o); err != nil {
			t.Fatal(err)
		}
		c.Latest(&photo)
		advice := photo.State.Player.Strategy.Value
		if advice.Verdict == domain.VerdictStop && advice.LastStopLap == now+1 && lap-float64(now) > .9 {
			stop, add = now+1, advice.FuelAddL
		}
	}
}

func TestRaceEndsWithTheReserveOfThePlan(t *testing.T) {
	path := filepath.Join(t.TempDir(), planreserve.Name)
	reserves := &planReserves{path: path}
	reserves.refresh()
	without := obedient(t, reserves)
	writePlans(t, path, onePlan("Spa", "lmp2", 1))
	out := logged(t)
	reserves.refresh()
	with := obedient(t, reserves)
	t.Logf("sobran %.2f vueltas con una de reserva y %.2f sin ella", with, without)
	if without >= 1 || with < 1 || with > without+1.1 {
		t.Fatalf("sobran %.2f vueltas con una de reserva y %.2f sin ella", with, without)
	}
	if text := out.String(); strings.Count(text, "\n") != 1 || !strings.Contains(text, "reserva del plan: 1 vueltas de combustible") {
		t.Fatalf("registro:\n%s", text)
	}
}

func TestReserveOnlyForItsTrackAndClass(t *testing.T) {
	path := filepath.Join(t.TempDir(), planreserve.Name)
	out := logged(t)
	photo := func(session domain.SessionID, track, class string) *domain.Snapshot {
		s := &domain.Snapshot{State: domain.State{Session: domain.Session{ID: session}, Player: &domain.Player{Car: 1}, Cars: []domain.Car{{ID: 1}}}}
		if track != "" {
			s.State.Session.TrackName, s.State.Cars[0].Class = domain.Reliable(track), &domain.Class{Name: class}
			s.State.Session.Kind, s.State.Session.LapsTotal = domain.Reliable(domain.SessionKind{Tag: domain.SessionKindRace}), domain.Reliable(uint32(40))
		}
		return s
	}
	r, last := &planReserves{path: path}, reserveChoice{}
	step := func(name string, s *domain.Snapshot, want float64, changed bool, line string) {
		t.Helper()
		out.Reset()
		r.refresh()
		config, got := r.reserve(s, &last)
		if got != changed || config.Fuel.Laps != want || config.Energy.Laps != 0 || (line == "") != (out.Len() == 0) || !strings.Contains(out.String(), line) {
			t.Fatalf("%s: %+v %v, registro %q", name, config, got, out)
		}
	}
	step("sin archivo", photo(1, spa, "GT3"), 0, true, "")
	step("lo mismo", photo(1, spa, "GT3"), 0, false, "")
	writePlans(t, path, onePlan("Spa", "LMGT3", 1.5))
	step("aceptado en carrera", photo(1, spa, "GT3"), 1.5, true, "1.5 vueltas")
	step("un hueco", photo(1, "", ""), 0, false, "")
	step("otra vez", photo(1, spa, "GT3"), 0, false, "")
	step("sesión nueva sin circuito aún", photo(2, "", ""), 0, true, "")
	step("ya se sabe", photo(2, spa, "GT3"), 1.5, true, "1.5 vueltas")
	step("otro trazado", photo(3, spa+" Endurance", "GT3"), 0, true, "ninguno aceptado")
	step("otra clase", photo(4, spa, "Hyper"), 0, true, "ninguno aceptado")
	sprint := photo(8, spa, "GT3")
	sprint.State.Session.LapsTotal = domain.Reliable(uint32(10))
	step("sprint", sprint, 0, true, "otra duración (esta: 10 vueltas")
	hour := photo(9, spa, "GT3")
	hour.State.Session.LapsTotal, hour.State.Session.Timing.ScheduledEndS = domain.Quality[uint32]{}, domain.Reliable(3630.0)
	step("una hora", hour, 1.5, true, "1.5 vueltas")
	practice := photo(10, spa, "GT3")
	practice.State.Session.Kind.Value.Tag = domain.SessionKindPractice
	step("práctica", practice, 0, true, "")
	writePlans(t, path, `{"version":2,"plans":[]}`)
	step("versión futura", photo(5, spa, "GT3"), 0, true, "versión 2")
	writePlans(t, path, `{"version":1,"pla`)
	step("roto", photo(6, spa, "GT3"), 0, true, "no se entiende")
	writePlans(t, path, strings.Repeat(" ", planreserve.Limit+1))
	step("enorme", photo(7, spa, "GT3"), 0, true, "supera")
	writePlans(t, path, onePlan("Spa", "GT3", 2))
	step("arreglado", photo(7, spa, "GT3"), 2, true, "2 vueltas")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	step("plan quitado", photo(7, spa, "GT3"), 0, true, "")
}

func TestReserveDoesNotAllocate(t *testing.T) {
	path := filepath.Join(t.TempDir(), planreserve.Name)
	writePlans(t, path, onePlan("Spa", "GT3", 1))
	logged(t)
	r, last := &planReserves{path: path}, reserveChoice{}
	r.refresh()
	s := &domain.Snapshot{State: domain.State{Session: domain.Session{Kind: domain.Reliable(domain.SessionKind{Tag: domain.SessionKindRace}), TrackName: domain.Reliable(spa), LapsTotal: domain.Reliable(uint32(40))}, Player: &domain.Player{Car: 1},
		Cars: []domain.Car{{ID: 1, Class: &domain.Class{Name: "GT3"}}}}}
	r.reserve(s, &last)
	if n := testing.AllocsPerRun(1000, func() { r.reserve(s, &last) }); n != 0 {
		t.Fatalf("%v reservas de memoria", n)
	}
}
