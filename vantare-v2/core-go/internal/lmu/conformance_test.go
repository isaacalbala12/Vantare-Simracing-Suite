package lmu

import (
	"archive/tar"
	"compress/gzip"
	"encoding/json"
	"io"
	"math"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"vantare/core/internal/domain"
)

// replayFixture entrega una sola lectura de una captura, como el núcleo.
func replayFixture(t testing.TB, file, build string) domain.Observation {
	t.Helper()
	r := NewReplay(build, []ReplayEvent{{Kind: ReplayEventShm, Frame: fixture(t, fixtureRoot+file)}})
	o, ok, err := r.Poll(0)
	if !ok || err != nil {
		t.Fatalf("%s: %v", file, err)
	}
	return o
}

func about(t testing.TB, what string, got domain.Quality[float64], want float64) {
	t.Helper()
	if got.Level != domain.QualityReliable || !(math.Abs(got.Value-want) < 1e-6) {
		t.Errorf("%s: %+v, esperado %v", what, got, want)
	}
}

func consistentGrid(t testing.TB, state domain.State) {
	t.Helper()
	ids, positions := map[domain.CarID]bool{}, make([]bool, len(state.Cars)+1)
	for _, car := range state.Cars {
		p := car.Position.Value
		if ids[car.ID] || !has(car.Position) || p == 0 || int(p) > len(state.Cars) || positions[p] {
			t.Fatalf("parrilla inconsistente en %d", car.ID)
		}
		ids[car.ID], positions[p] = true, true
	}
}

func TestPracticeFixtureObservation(t *testing.T) {
	o := replayFixture(t, "lmu-fixture.bin", build13)
	state := o.State
	same(t, "origen", o.Origin.Source, domain.Source{Simulator: "lmu", Kind: domain.SourceKindReplay})
	same(t, "reloj", o.Origin.SourceTime, 112600*time.Millisecond)
	consistentGrid(t, state)
	same(t, "coches", len(state.Cars), 44)
	s := state.Session
	same(t, "práctica", s.Kind, domain.Reliable(domain.SessionKind{Tag: domain.SessionKindPractice}))
	same(t, "fase verde de la práctica", s.State, domain.Reliable(domain.SessionStateRunning))
	unavailable(t, "vueltas restantes", s.LapsRemaining)
	about(t, "transcurrido", s.ElapsedS, 112.6)
	about(t, "restante", s.RemainingS, 3492.4)
	first := state.Cars[0]
	same(t, "posición", first.Position, domain.Reliable(uint32(23)))
	same(t, "en boxes", first.InPits, domain.Reliable(true))
	same(t, "clase", first.Class.Name, "LMP2_ELMS")
	same(t, "sin número", first.Number, "")
	unavailable(t, "mejor", first.BestLapS)
	unavailable(t, "gap líder", first.GapLeader)
	unavailable(t, "gap delante", first.GapAhead)
	for _, car := range state.Cars {
		if _, ok := car.Pose.Current(); !ok {
			t.Errorf("coche %d sin pose", car.ID)
		}
	}
	same(t, "jugador", state.Player.Car, state.Cars[43].ID)
	telemetry := state.Player.Telemetry
	same(t, "marcha", telemetry.Gear, domain.Reliable(int8(1)))
	about(t, "velocidad", telemetry.SpeedMps, 15.59221287)
	about(t, "régimen", telemetry.EngineSpeedRadS, 3395.991911935684*2*math.Pi/60)
	for _, pedal := range []domain.Quality[float64]{telemetry.Throttle, telemetry.Brake, telemetry.Clutch} {
		if !has(pedal) || pedal.Value < 0 || pedal.Value > 1 {
			t.Errorf("pedal: %+v", pedal)
		}
	}
	car := state.PlayerCar()
	same(t, "sector", car.CurrentSector, domain.Reliable(uint8(0)))
	about(t, "distancia", car.LapDistanceM, 1068.2296142578125)
	unavailable(t, "tiempo por posición", car.TrackTimeS)
	c := state.Capabilities
	for _, got := range []domain.Capability{c.SessionClock, c.Positions, c.LapTimes, c.PitStatus, c.Spatial,
		c.DriverInputs, c.Powertrain, c.Fuel, c.Sectors, c.LapProgress} {
		same(t, "capacidad", got, domain.CapabilityFresh)
	}
	same(t, "sin datos", [3]domain.Capability{c.Gaps, c.Delta, c.Flags},
		[3]domain.Capability{domain.CapabilitySupported, domain.CapabilitySupported, domain.CapabilitySupported})
	unavailable(t, "banderas", state.Flags)
}

func TestTrackFixturesOfEveryBuild(t *testing.T) {
	for _, test := range []struct {
		file, build string
		cars        int
	}{
		{"lmu-1.4-track-fixture.bin", "1.4.0.0", 0}, {"lmu-1.4.1.3-track-fixture.bin", "1.4.1.3", 18}, {track1420, "1.4.2.0", 43},
	} {
		state := replayFixture(t, test.file, test.build).State
		if state.Player == nil || len(state.Cars) == 0 || test.cars > 0 && len(state.Cars) != test.cars {
			t.Fatalf("%s: %d coches", test.file, len(state.Cars))
		}
		same(t, test.file, state.Capabilities.Positions, domain.CapabilityFresh)
		consistentGrid(t, state)
	}
	menu := replayFixture(t, "lmu-1.4.2.0-menu-fixture.bin", "1.4.2.0").State
	c := menu.Capabilities
	for _, got := range []domain.Capability{c.Positions, c.DriverInputs, c.Spatial, c.Fuel, c.Delta, c.Sectors, c.LapProgress} {
		same(t, "menú", got, domain.CapabilitySupported)
	}

	newest := replayFixture(t, track1420, "1.4.2.0").State
	about(t, "nivel", newest.Player.Fuel.LevelL, 97)
	about(t, "capacidad", newest.Player.Fuel.CapacityL, 110)
	unavailable(t, "delta", newest.Player.DeltaBestS)
	unavailable(t, "sin límite de vueltas", newest.Session.LapsTotal)
	about(t, "longitud", newest.Session.TrackLengthM, 13623.9677734375)
	car := newest.PlayerCar()
	same(t, "sector", car.CurrentSector, domain.Reliable(uint8(0)))
	about(t, "distancia", car.LapDistanceM, 104.05534362792969)
	about(t, "tiempo por posición", car.TrackTimeS, 1.7213701009750366)
	unavailable(t, "sin inicio de vuelta no hay cronómetro", car.LapElapsedS)
	c = newest.Capabilities
	same(t, "capacidades", [4]domain.Capability{c.Fuel, c.Delta, c.Sectors, c.LapProgress},
		[4]domain.Capability{domain.CapabilityFresh, domain.CapabilitySupported, domain.CapabilityFresh, domain.CapabilityFresh})

	older := replayFixture(t, "lmu-1.4.1.3-track-fixture.bin", "1.4.1.3").State
	about(t, "nivel", older.Player.Fuel.LevelL, 98)
	about(t, "capacidad", older.Player.Fuel.CapacityL, 115)
	car = older.PlayerCar()
	same(t, "sector", car.CurrentSector, domain.Reliable(uint8(0)))
	unavailable(t, "distancia negativa", car.LapDistanceM)
	unavailable(t, "sin tiempo por posición", car.TrackTimeS)
	unavailable(t, "longitud cero", older.Session.TrackLengthM)
	same(t, "la parrilla declara sectores", older.Capabilities.Sectors, domain.CapabilityFresh)
	same(t, "la parrilla declara progreso", older.Capabilities.LapProgress, domain.CapabilityFresh)
}

func TestCapturesDoNotInventPhaseOrClearFlags(t *testing.T) {
	for file, build := range map[string]string{
		"lmu-1.4-track-fixture.bin": "1.4.0.0", "lmu-1.4-menu-fixture.bin": "1.4.0.0", "lmu-1.4-outlap-fixture.bin": "1.4.0.0",
		"lmu-1.4-pre-pit-track-fixture.bin": "1.4.0.0", "lmu-1.4-pit-fixture.bin": "1.4.0.0", "lmu-1.4-garage-fixture.bin": "1.4.0.0",
		"lmu-1.4.1.3-track-fixture.bin": "1.4.1.3", "lmu-1.4.1.3-menu-fixture.bin": "1.4.1.3",
		track1420: "1.4.2.0", "lmu-1.4.2.0-menu-fixture.bin": "1.4.2.0",
	} {
		state := replayFixture(t, file, build).State
		unavailable(t, file+" fase", state.Session.State)
		unavailable(t, file+" banderas", state.Flags)
		same(t, file+" capacidad", state.Capabilities.Flags, domain.CapabilitySupported)
	}
}

// Una versión nueva de LMU se lee igual. Si su memoria ha cambiado de forma, el
// contenido no cuadra y se rechaza, sea cual sea el número.
func TestAnyBuildIsReadAndAnotherLayoutIsRejected(t *testing.T) {
	raw := fixture(t, fixtureRoot+track1420)
	for _, build := range []string{"1.5.0.0", "9.9.9.9", ""} {
		r := NewReplay(build, []ReplayEvent{{Kind: ReplayEventShm, Frame: raw}})
		if o, ok, err := r.Poll(0); !ok || err != nil || len(o.State.Cars) != 43 {
			t.Errorf("%q: %v, %v", build, ok, err)
		}
	}
	for _, moved := range []struct {
		name       string
		at, amount int
	}{
		{"campo nuevo antes de los coches", scoringBase, 8},
		{"campo nuevo antes de la telemetría", telemetryBase, 4},
		{"coche más largo", scoringBase + scoringStride, 8},
		{"telemetría más larga", telemetryBase + telemetryStride, 8},
	} {
		other := append(append(slices.Clone(raw[:moved.at]), make([]byte, moved.amount)...), raw[moved.at:]...)
		r := NewReplay("9.9.9.9", []ReplayEvent{{Kind: ReplayEventShm, Frame: other[:len(raw)]}})
		if o, ok, err := r.Poll(0); ok && err == nil && len(o.State.Cars) > 1 {
			t.Errorf("%s: se han leído %d coches", moved.name, len(o.State.Cars))
		}
	}
}

// corpusNumbers son los números de carrera de cada ronda REST del corpus.
func corpusNumbers(t testing.TB) [][]string {
	t.Helper()
	file, err := os.Open(corpusPath)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	gz, err := gzip.NewReader(file)
	if err != nil {
		t.Fatal(err)
	}
	var rounds [][]string
	for archive := tar.NewReader(gz); ; {
		header, err := archive.Next()
		if err == io.EOF || err == nil && strings.Contains(header.Name, "shm-") {
			return rounds
		}
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(header.Name, "rest-") {
			continue
		}
		var body struct{ Standings []struct{ CarNumber string } }
		if err := json.NewDecoder(archive).Decode(&body); err != nil {
			t.Fatal(err)
		}
		var numbers []string
		for _, row := range body.Standings {
			numbers = append(numbers, row.CarNumber)
		}
		slices.Sort(numbers)
		rounds = append(rounds, numbers)
	}
}

func TestCorpusNumbersFollowTheLatestRestRound(t *testing.T) {
	rounds := corpusNumbers(t)
	same(t, "rondas", len(rounds), 239)
	r, err := OpenReplay(corpusPath)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	round, events := -1, 0
	var last domain.Observation
	var previous time.Duration
	for now, ok := r.NextRecordedAt(); ok; now, ok = r.NextRecordedAt() {
		rest := r.pending.Kind == ReplayEventRest
		o, ok, err := r.Poll(now)
		if !ok || err != nil {
			t.Fatalf("evento %d: %v", events, err)
		}
		events++
		if rest {
			round++
		}
		var numbers []string
		for i, car := range o.State.Cars {
			same(t, "vehículo", car.Vehicle[:8], "Vehicle-")
			if car.Number != "" {
				numbers = append(numbers, car.Number)
			}
			if i == 0 {
				same(t, "paradas", car.PitStops, domain.FromSource(uint32(0), round >= 0, false))
			}
		}
		slices.Sort(numbers)
		var want []string
		if round >= 0 {
			want = rounds[round]
		}
		if !slices.Equal(numbers, want) || o.Origin.SourceTime < previous {
			t.Fatalf("evento %d: números o reloj", events)
		}
		previous, last = o.Origin.SourceTime, o
	}
	same(t, "eventos", events, 3839)
	same(t, "última ronda", round, 238)
	state := last.State
	about(t, "reloj final", state.Session.ElapsedS, 27232.2)
	unavailable(t, "restante", state.Session.RemainingS)
	same(t, "circuito", state.Session.TrackName, domain.Reliable("Track-01"))
	car := state.Cars[0]
	same(t, "posición", car.Position, domain.Reliable(uint32(21)))
	same(t, "vueltas", car.Laps, domain.Reliable(uint32(79)))
	about(t, "mejor", car.BestLapS, 240.677734375)
	same(t, "clase", car.Class.Name, "Class-001")
	if x, y := car.Pose.Value.XM, car.Pose.Value.YM; math.Abs(x+133.943161) >= 1e-6 || math.Abs(y-1287.463257) >= 1e-6 {
		t.Errorf("pose %v, %v", x, y)
	}
	player := state.Player
	same(t, "punto muerto", player.Telemetry.Gear, domain.Reliable(int8(0)))
	about(t, "freno", player.Telemetry.Brake, 1)
	about(t, "acelerador", player.Telemetry.Throttle, 0)
	about(t, "nivel", player.Fuel.LevelL, 50)
	about(t, "capacidad", player.Fuel.CapacityL, 75)
	about(t, "distancia", state.PlayerCar().LapDistanceM, 269.0178527832031)
	about(t, "tiempo por posición", state.PlayerCar().TrackTimeS, 4.235666275024414)
}
