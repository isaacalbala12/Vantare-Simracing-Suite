package acc_test

// El golden de Rust (telemetry_golden.rs): misma captura, época 1463, reloj
// grabado, a través del núcleo. Una sola diferencia declarada, la regla 2 de
// core/frenterust: sin vuelta segura el núcleo Go deja relative_laps en hueco y
// el de Rust lo truncaba de contador y distancia. Esa cuenta no depende de otras
// fotos: se comprueba el hueco, se rehace y el resto va byte a byte.

import (
	"bufio"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"math"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"vantare/core/internal/acc"
	"vantare/core/internal/core"
	"vantare/core/internal/domain"
	"vantare/core/internal/ipc"
)

const native = "../../../native/runtime/tests/golden/"

var cuts = []int{1, 1000, 30_000, 60_000, 90_000, 120_000, 150_000, 190_308}

type once struct{ observation *domain.Observation }

func (o once) Poll(time.Duration) (domain.Observation, bool, error) { return *o.observation, true, nil }
func (once) FreshnessDetail(*domain.Snapshot) string                { return "" }
func (once) NextPoll() (time.Duration, bool)                        { return 0, false }

func golden(t *testing.T) []string {
	t.Helper()
	file, err := os.Open(native + "acc.jsonl.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	gz, err := gzip.NewReader(file)
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	scanner := bufio.NewScanner(gz)
	scanner.Buffer(nil, 1<<20)
	for scanner.Scan() {
		lines = append(lines, scanner.Text())
	}
	if scanner.Err() != nil || len(lines) != len(cuts) {
		t.Fatalf("golden: %d líneas, %v", len(lines), scanner.Err())
	}
	return lines
}

// rustLaps es relative_laps como lo calculaba core/derive.rs.
func rustLaps(s *domain.State, car *domain.Car) domain.Quality[int32] {
	player := s.PlayerCar()
	if player == nil {
		return domain.Quality[int32]{}
	}
	length, ok1 := s.Session.TrackLengthM.Current()
	mine, ok2 := player.LapDistanceM.Current()
	theirs, ok3 := car.LapDistanceM.Current()
	a, ok4 := player.Laps.Current()
	b, ok5 := car.Laps.Current()
	if !(ok1 && ok2 && ok3 && ok4 && ok5) || length <= 0 || mine < 0 || mine >= length || theirs < 0 || theirs >= length {
		return domain.Quality[int32]{}
	}
	return domain.Estimated(int32(math.Trunc(float64(b) - float64(a) + (theirs-mine)/length)))
}

// v9 retira de la foto v11 lo que el golden no tiene.
func v9(t *testing.T, line string) string {
	t.Helper()
	for _, edit := range [][2]string{
		{`{"version":11,`, `{"version":9,`},
		{`"driving_situation":"unknown",`, ""},
		{`"driving_situation":"replay",`, ""},
		{`"started_at_s":"unavailable","finished_at_s":"unavailable","scheduled_end_s":"unavailable",`, ""},
		{`"start_phase":"unavailable","distance_to_start_line_m":"unavailable","next_kind":"unavailable","next_starts_at_s":"unavailable",`, ""},
	} {
		line = strings.Replace(line, edit[0], edit[1], 1)
	}
	for _, gone := range []string{"driving_situation", "started_at_s", "next_starts_at_s"} {
		if strings.Contains(line, `"`+gone+`":`) {
			t.Fatalf("la vista v9 conserva %s", gone)
		}
	}
	return line
}

func TestCoreMatchesRustGolden(t *testing.T) {
	acc.AsRust(t)
	want := golden(t)
	replay, err := acc.OpenReplay("../../../testdata/acc/acc-sesion-udp-20260929.tar.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer replay.Close()
	c := core.New(1463)
	defer c.Close()
	var photo domain.Photo
	var line []byte
	declared := 0
	hash := sha256.New()
	count, next := 0, 0
	for _, more := replay.NextRecordedAt(); more; _, more = replay.NextRecordedAt() {
		o, ok, err := replay.Poll(121 * time.Second)
		if err != nil {
			t.Fatal(err)
		}
		if !ok {
			continue
		}
		count++
		if err := c.Step(once{&o}, o.Origin.ReceivedAt); err != nil {
			t.Fatal(err)
		}
		c.Latest(&photo)
		state := &photo.State
		// Tercera regla declarada: Rust no publicaba el depósito, 62 L de 120.
		if p := state.Player; p != nil {
			if p.Fuel.LevelL != (domain.Quality[float64]{}) && p.Fuel.LevelL.Value != 62 ||
				p.Fuel.CapacityL != (domain.Quality[float64]{}) && p.Fuel.CapacityL.Value != 120 {
				t.Fatalf("foto %d: depósito %+v de %+v", count, p.Fuel.LevelL, p.Fuel.CapacityL)
			}
			p.Fuel.LevelL, p.Fuel.CapacityL = domain.Quality[float64]{}, domain.Quality[float64]{}
		}
		for i := range state.Cars {
			car := &state.Cars[i]
			// Segunda regla declarada: Rust no nombraba el coche.
			car.Vehicle = ""
			if rust := rustLaps(state, car); car.RelativeLaps != rust {
				if car.RelativeLaps.Level != domain.QualityUnavailable {
					t.Fatalf("foto %d, coche %d: relative_laps %+v, Rust %+v", count, car.ID, car.RelativeLaps, rust)
				}
				car.RelativeLaps = rust
				declared++
			}
		}
		line = ipc.AppendSnapshot(line[:0], &photo.Snapshot, ipc.All())
		got := v9(t, string(line))
		hash.Write([]byte(got + "\n"))
		if slices.Contains(cuts, count) {
			if got != want[next] {
				t.Errorf("foto %d distinta del golden:\n%s", count, got)
			}
			next++
		}
	}
	t.Logf("%d fotos, %d cortes, %d huecos declarados en relative_laps", count, next, declared)
	if count != 190_308 || next != len(cuts) {
		t.Fatalf("corpus incompleto: %d fotos, %d cortes", count, next)
	}
	all, err := os.ReadFile(native + "acc-all.sha256")
	if err != nil {
		t.Fatal(err)
	}
	if got := hex.EncodeToString(hash.Sum(nil)); got != strings.TrimSpace(string(all)) {
		t.Errorf("SHA-256 de las %d fotos: %s", count, got)
	}
}
