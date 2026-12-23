package lmu_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"vantare/core/internal/core"
	"vantare/core/internal/domain"
	"vantare/core/internal/lmu"
)

const oracleDir = "../../../native/runtime/testdata/oracle"

type oracleEntry struct {
	Input       string
	File        string
	Build       string
	SHA256      string
	InputSHA256 string `json:"input_sha256"`
	Event       int
}

type difference struct {
	Path   string
	Go     any
	Native any
}

func verified(t *testing.T, path, digest string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	if hex.EncodeToString(sum[:]) != digest {
		t.Fatalf("SHA-256 de %s: %x", path, sum)
	}
	return data
}

func decodeOracle(t *testing.T, data []byte, dst any) {
	t.Helper()
	if err := json.Unmarshal(data, dst); err != nil {
		t.Fatal(err)
	}
}

func TestFrozenOracleAndCompleteCorpus(t *testing.T) {
	var manifest struct {
		Schema   string
		GoCommit string `json:"go_commit"`
		Entries  []oracleEntry
		Schedule []time.Duration `json:"corpus_schedule_ns"`
	}
	decodeOracle(t, verified(t, filepath.Join(oracleDir, "manifest.json"), "b53373be4ebe61ded864c63f860998e5f40dff9340e81dee68c02cf58cd0f6b9"), &manifest)
	if manifest.Schema != "vantare.native-lmu-oracle.v1" || manifest.GoCommit != "3ced668f22aa79819aefae059d28b15d52452274" || len(manifest.Entries) != 72 || len(manifest.Schedule) != 3839 {
		t.Fatal("manifiesto congelado incompleto")
	}
	var exceptions []struct {
		difference
		Reason string
	}
	decodeOracle(t, verified(t, filepath.Join(oracleDir, "exceptions.json"), "e1fdcde7b43602eb46ab89364caf817cfda0e9b257d52b6462d7865f8d00a133"), &exceptions)
	allowed := make(map[string]difference)
	for _, e := range exceptions {
		if _, ok := allowed[e.Path]; ok || e.Reason == "" {
			t.Fatalf("excepción inválida %s", e.Path)
		}
		allowed[e.Path] = e.difference
	}
	compare := func(e oracleEntry, s *domain.Snapshot) {
		t.Helper()
		var expected map[string]any
		decodeOracle(t, verified(t, filepath.Join(oracleDir, e.File), e.SHA256), &expected)
		isRace := false
		if session, ok := expected["session"].(map[string]any); ok {
			isRace = session["kind"].(map[string]any)["v"] == "race"
		}
		for _, value := range expected["cars"].([]any) {
			row := value.(map[string]any)
			id := row["id"].(string)
			if !strings.HasPrefix(id, "lmu-slot-") || !strings.Contains(id, "-generation-") {
				t.Fatalf("id inválido %s", id)
			}
			delete(row, "id")
			if !isRace {
				row["gap_leader"] = oracleCell(domain.Quality[domain.Gap]{}, gapValue)
				if reflect.DeepEqual(row["position"], map[string]any{"q": "fresh", "v": float64(1)}) {
					row["gap_leader"] = oracleCell(domain.Reliable(domain.GapTime(0)), gapValue)
				}
				row["gap_ahead"] = oracleCell(domain.Quality[domain.Gap]{}, gapValue)
			}
		}
		compareValue(t, e.File, expected, oracleValues(s), allowed)
	}
	corpus := make(map[int]oracleEntry)
	fixtures := 0
	for _, entry := range manifest.Entries {
		path := filepath.Join("../../..", entry.Input)
		if strings.HasSuffix(entry.Input, ".tar.gz") {
			if _, ok := corpus[entry.Event]; ok {
				t.Fatalf("evento duplicado %d", entry.Event)
			}
			corpus[entry.Event] = entry
			continue
		}
		fixtures++
		verified(t, path, entry.InputSHA256)
		replay, err := lmu.OpenReplay(path, entry.Build)
		if err != nil {
			t.Fatal(err)
		}
		c := core.New(1)
		if err := c.Step(replay, 0); err != nil {
			t.Fatal(err)
		}
		if latestPhoto(c).Sequence != 1 {
			t.Fatalf("fixture %s sin observación", entry.File)
		}
		compare(entry, latestPhoto(c))
		c.Close()
		replay.Close()
	}
	if fixtures != 12 || len(corpus) != 60 {
		t.Fatalf("fixtures %d, muestras %d", fixtures, len(corpus))
	}
	var first oracleEntry
	for _, first = range corpus {
		break
	}
	input := filepath.Join("../../..", first.Input)
	verified(t, input, first.InputSHA256)
	replay, err := lmu.OpenReplay(input)
	if err != nil {
		t.Fatal(err)
	}
	defer replay.Close()
	c := core.New(1)
	defer c.Close()
	ids := make([]domain.CarID, 47)
	var lastTime time.Duration
	joined := false
	compared := 0
	for index, now := range manifest.Schedule {
		if at, ok := replay.NextRecordedAt(); !ok || at != now {
			t.Fatalf("evento %d: instante %v, esperado %v", index, at, now)
		}
		o, ok, err := replay.Poll(now)
		if !ok || err != nil {
			t.Fatalf("evento %d: %v", index, err)
		}
		s := &o.State
		if len(s.Cars) != 47 || s.Session.ID != 1 || s.Player == nil || s.PlayerCar().Position != domain.Reliable(uint32(47)) ||
			s.Capabilities.Positions != domain.CapabilityFresh || s.Capabilities.Flags != domain.CapabilitySupported ||
			s.Flags.Level != domain.QualityUnavailable || s.Session.State.Level != domain.QualityUnavailable ||
			o.Origin.SourceTime < lastTime || o.Origin.ReceivedAt != now {
			t.Fatalf("estado del adaptador en evento %d", index)
		}
		joined = joined || s.Cars[0].Number != ""
		lastTime = o.Origin.SourceTime
		var positions [48]bool
		for i, car := range s.Cars {
			if index == 0 {
				ids[i] = car.ID
			}
			n := car.Position.Value
			if n == 0 || n > 47 || positions[n] || car.ID != ids[i] || car.Vehicle != fmt.Sprintf("Vehicle-%03d", i+1) ||
				(car.Number != "") != joined || car.PitStops != domain.FromSource(uint32(0), joined, false) {
				t.Fatalf("evento %d coche %d: identidad o metadatos", index, i)
			}
			positions[n] = true
		}
		if err := c.Observe(&o); err != nil {
			t.Fatal(err)
		}
		snapshot := latestPhoto(c)
		if snapshot.Sequence != uint64(index+1) {
			t.Fatalf("evento %d: secuencia %d", index, snapshot.Sequence)
		}
		if entry, ok := corpus[index]; ok {
			compare(entry, snapshot)
			compared++
		}
	}
	if _, ok := replay.NextRecordedAt(); ok || compared != 60 {
		t.Fatalf("fin de corpus, muestras %d", compared)
	}
	for path := range allowed {
		t.Errorf("excepción sin aplicar: %s", path)
	}
}

func oracleValues(s *domain.Snapshot) map[string]any {
	state := &s.State
	cars := slices.Clone(state.Cars)
	ordered := func(c domain.Car) uint32 {
		if p, ok := c.Position.Current(); ok {
			return p
		}
		return math.MaxUint32
	}
	slices.SortStableFunc(cars, func(a, b domain.Car) int { return int(ordered(a)) - int(ordered(b)) })
	rows := make([]any, 0, len(cars))
	for _, car := range cars {
		class := ""
		if car.Class != nil {
			class = car.Class.Name
		}
		rows = append(rows, map[string]any{
			"ordinal": float64(car.ID), "number": car.Number, "driver": car.Driver.Name, "class": class,
			"position": oracleCell(car.Position, number), "class_position": oracleCell(car.ClassPosition, number),
			"laps": oracleCell(car.Laps, number), "last_lap_ms": oracleCell(car.LastLapS, milliseconds),
			"best_lap_ms": oracleCell(car.BestLapS, milliseconds), "gap_leader": oracleCell(car.GapLeader, gapValue),
			"gap_ahead": oracleCell(car.GapAhead, gapValue), "in_pits": oracleCell(car.InPits, direct[bool]),
		})
	}
	return map[string]any{"go_rejection": "", "cars": rows, "session": map[string]any{
		"kind": oracleCell(state.Session.Kind, func(k domain.SessionKind) any {
			if k.Tag == domain.SessionKindOther {
				return k.Other
			}
			return [...]string{"practice", "qualifying", "race"}[k.Tag]
		}),
		"remaining_ms": oracleCell(state.Session.RemainingS, milliseconds),
		"track":        oracleCell(state.Session.TrackName, direct[string]),
	}}
}

func number(n uint32) any        { return float64(n) }
func milliseconds(n float64) any { return n * 1000 }
func direct[T any](v T) any      { return v }

func gapValue(v domain.Gap) any {
	if v.Kind == domain.GapKindLaps {
		return map[string]any{"laps": float64(v.Count)}
	}
	return map[string]any{"time_ms": v.Seconds * 1000}
}

func oracleCell[T any](v domain.Quality[T], convert func(T) any) map[string]any {
	switch v.Level {
	case domain.QualityReliable, domain.QualityEstimated:
		return map[string]any{"q": "fresh", "v": convert(v.Value)}
	case domain.QualityStale:
		return map[string]any{"q": "stale", "v": convert(v.Value)}
	default:
		return map[string]any{"q": "missing", "v": nil}
	}
}

func compareValue(t *testing.T, path string, want, got any, allowed map[string]difference) {
	if reflect.DeepEqual(want, got) {
		return
	}
	if a, ok := want.(map[string]any); ok {
		if b, ok := got.(map[string]any); ok && len(a) == len(b) {
			sameKeys := true
			for key := range a {
				if _, exists := b[key]; !exists {
					sameKeys = false
					break
				}
			}
			if sameKeys {
				for key, x := range a {
					compareValue(t, path+"."+key, x, b[key], allowed)
				}
				return
			}
		}
	}
	if a, ok := want.([]any); ok {
		if b, ok := got.([]any); ok {
			if len(a) != len(b) {
				t.Fatalf("%s: longitud %d, esperada %d", path, len(b), len(a))
			}
			for i, x := range a {
				compareValue(t, fmt.Sprintf("%s[%d]", path, i), x, b[i], allowed)
			}
			return
		}
	}
	if strings.HasSuffix(path, "_ms.v") || strings.HasSuffix(path, ".time_ms") {
		a, aok := want.(float64)
		b, bok := got.(float64)
		if aok && bok && math.Abs(a-b) <= 1 {
			return
		}
	}
	if exception, ok := allowed[path]; ok && reflect.DeepEqual(exception.Go, want) && reflect.DeepEqual(exception.Native, got) {
		delete(allowed, path)
		return
	}
	t.Errorf("%s: %v, esperado %v", path, got, want)
}

// latest es la copia propia de la última foto publicada.
func latestPhoto(c *core.Core) *domain.Snapshot {
	photo := &domain.Photo{}
	c.Latest(photo)
	return &photo.Snapshot
}
