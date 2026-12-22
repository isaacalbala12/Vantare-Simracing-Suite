package lmu

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"vantare/core/internal/adapter"
	"vantare/core/internal/domain"
)

const fixtureRoot = "../../../testdata/"
const runtimeFixtures = "../../../native/runtime/testdata/"
const corpusPath = fixtureRoot + "rust-port/lmu47-high-rate-60s.tar.gz"

func fixture(t testing.TB, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func loadJSON(t testing.TB, path string, dst any) {
	t.Helper()
	if err := json.Unmarshal(fixture(t, path), dst); err != nil {
		t.Fatal(err)
	}
}

func TestFixtureAdmission(t *testing.T) {
	for _, test := range []struct {
		file, build string
		count       int
	}{
		{"lmu-fixture", "1.3.0.0", 44}, {"lmu-menu-fixture", "1.3.0.0", 0},
		{"lmu-1.4-menu-fixture", "1.4.0.0", 0}, {"lmu-1.4.1.3-track-fixture", "1.4.1.3", 18},
		{"lmu-1.4.1.3-menu-fixture", "1.4.1.3", 0}, {"lmu-1.4.2.0-track-fixture", "1.4.2.0", 43},
		{"lmu-1.4.2.0-menu-fixture", "1.4.2.0", 0},
	} {
		t.Run(test.file, func(t *testing.T) {
			raw := fixture(t, fixtureRoot+test.file+".bin")
			var tr translator
			obs, err := tr.observe(raw, test.build, 0)
			if err != nil || len(obs.State.Cars) != test.count || (obs.State.Player == nil) != (test.count == 0) {
				t.Fatalf("parrilla %d, error %v", len(obs.State.Cars), err)
			}
			var positions [maxVehicles + 1]bool
			for _, car := range obs.State.Cars {
				n, ok := car.Position.Current()
				if !ok || n == 0 || n > uint32(test.count) || positions[n] {
					t.Fatalf("posición inválida %v", car.Position)
				}
				positions[n] = true
			}
			if has(obs.State.Session.State) || has(obs.State.Flags) {
				t.Fatal("fase o banderas sin evidencia")
			}
			for _, build := range []string{"1.4.0.1", "1.4.1.0", "1.4.1.2", "1.4.2.1", "", "2.0.0.0"} {
				if err := tr.frame.admit(raw, build); err != errBuild {
					t.Fatalf("build %q: %v", build, err)
				}
			}
			for _, n := range []int{0, 1736, objectOutSize - 1} {
				if err := tr.frame.admit(raw[:n], test.build); err != errShortFrame {
					t.Fatalf("prefijo %d: %v", n, err)
				}
			}
		})
	}
	raw := fixture(t, fixtureRoot+"lmu-fixture.bin")
	var tr translator
	o, err := tr.observe(raw, "1.3.0.0", 0)
	if err != nil {
		t.Fatal(err)
	}
	s, p := o.State.Session, o.State.Player
	if s.ID != 1 || s.TrackName != domain.Reliable("Circuit de Barcelona") || s.ElapsedS != domain.Reliable(112.6) ||
		math.Abs(s.RemainingS.Value-3492.4) >= 1e-9 || s.TrackLengthM != domain.Reliable(4655.10986328125) ||
		p.Fuel.LevelL != domain.Reliable(99.58657327772369) || p.Fuel.CapacityL != domain.Reliable(100.0) ||
		p.Telemetry.Gear != domain.Reliable(int8(1)) || math.Abs(p.Telemetry.SpeedMps.Value-15.59221287) >= 1e-6 ||
		math.Abs(p.Telemetry.EngineSpeedRadS.Value-3395.991911935684*(2*math.Pi)/60) >= 1e-6 {
		t.Fatalf("sesión o telemetría inesperada: %+v %+v", s, p)
	}
	for _, edit := range []func([]byte){
		func(b []byte) { binary.LittleEndian.PutUint32(b[1736:], 105) },
		func(b []byte) { copy(b[telemetryBase+telemetryStride:], b[telemetryBase:telemetryBase+4]) },
		func(b []byte) { b[scoringBase+199] = 0 },
		func(b []byte) { b[scoringBase+196] = 1 },
		func(b []byte) { b[scoringBase+scoringStride+199] = b[scoringBase+199] },
		func(b []byte) { binary.LittleEndian.PutUint64(b[scoringBase+144:], math.Float64bits(math.NaN())) },
	} {
		b := bytes.Clone(raw)
		edit(b)
		if err := tr.frame.admit(b, "1.3.0.0"); err != errGrid && err != errVehicleCount {
			t.Fatalf("parrilla corrupta: %v", err)
		}
	}
}

func TestImolaRecordedClocksAndWeather(t *testing.T) {
	var trace struct{ Samples [][3]float64 }
	loadJSON(t, runtimeFixtures+"lmu-imola-2026-10-16/clock-trace.json", &trace)
	for _, column := range []int{1, 2} {
		var g gate
		var previous optional[time.Duration]
		var lastAdvance optional[time.Duration]
		var wasStale bool
		var freezes, recoveries int
		for _, row := range trace.Samples {
			at, source := time.Duration(row[0]), duration(row[column])
			advanced := source != previous
			stale := g.observe(at, source)
			if wasStale && advanced {
				confirmed := lastAdvance.ok && at-lastAdvance.value < stallLimit
				if !stale != confirmed {
					t.Fatalf("columna %d, avance en %v", column, at)
				}
			}
			if wasStale && !stale {
				if !advanced {
					t.Fatalf("recuperación sin avance en %v", at)
				}
				recoveries++
			}
			if stale && !wasStale {
				freezes++
			}
			wasStale, previous = stale, source
			if advanced {
				lastAdvance = when(at, true)
			}
		}
		if freezes < 4 || recoveries < 4 {
			t.Fatalf("columna %d: %d congelaciones, %d recuperaciones", column, freezes, recoveries)
		}
	}
	var c cache
	if err := c.acceptSession(fixture(t, runtimeFixtures+"lmu-imola-2026-10-16/sessionInfo.json"), 0); err != nil {
		t.Fatal(err)
	}
	f := frame{track: "Autodromo Enzo e Dino Ferrari", kind: practice, count: 44}
	for _, test := range []struct {
		now, floor time.Duration
		stale      bool
		level      domain.QualityLevel
	}{
		{0, 0, false, domain.QualityReliable}, {0, 0, true, domain.QualityStale},
		{3 * time.Second, 0, false, domain.QualityUnavailable}, {0, 1, false, domain.QualityUnavailable},
	} {
		info, fresh := c.sessionFor(test.now, test.floor)
		if !fresh {
			info = nil
		}
		weather := observedWeather(&f, info, test.stale)
		want := domain.Quality[float64]{Level: test.level}
		if weather.WindSpeedMps != want || weather.TrackWetness != want || has(weather.WindDirectionRad) || has(weather.PressurePa) {
			t.Fatalf("clima %v: %+v", test, weather)
		}
	}
}

func TestFullRecordingReplay(t *testing.T) {
	const directory = runtimeFixtures + "lmu-rest-2026-10-14/"
	padded := append(fixture(t, directory+"frame.bin"), bytes.Repeat([]byte{0x59}, 327680-objectOutSize)...)
	standings, session := fixture(t, directory+"standings.json"), fixture(t, directory+"sessionInfo.json")
	at := func(ms uint64) uint64 { return ms * uint64(time.Millisecond) }
	ok, failed := uint16(200), uint16(500)
	stable := json.RawMessage(`{"stable":true}`)
	records := []Record{
		{Kind: "header", Details: json.RawMessage(`{"schema":"vantare.lmu-full.v1","build":"1.4.2.0"}`)},
		{Kind: "shm", Key: "LMU_Data", Body: padded, Details: stable},
		{Kind: "rest", Key: standingsPath, AtNS: at(100), StartedNS: at(10), Status: &ok, Body: standings},
		{Kind: "rest", Key: sessionPath, AtNS: at(200), StartedNS: at(110), Status: &ok, Body: session},
		{Kind: "rest", Key: standingsPath, AtNS: at(2200), StartedNS: at(2100), Status: &failed, Body: []byte("bad json")},
		{Kind: "shm", Key: "LMU_Data", AtNS: at(2300), Body: padded, Details: stable},
		{Kind: "gap", Key: "LMU_Data", AtNS: at(2350)},
		{Kind: "footer", AtNS: at(2400)},
	}
	var compressed bytes.Buffer
	w := NewWriter(&compressed)
	for _, record := range records {
		if err := w.Record(record); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Finish(); err != nil {
		t.Fatal(err)
	}
	r, err := NewReader(bytes.NewReader(compressed.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	for _, want := range records {
		got, err := r.Next()
		if err != nil || got.Kind != want.Kind || got.Key != want.Key || !bytes.Equal(got.Body, want.Body) {
			t.Fatalf("registro %s: %v", want.Kind, err)
		}
	}
	if _, err := r.Next(); err != io.EOF {
		t.Fatalf("fin: %v", err)
	}
	path := filepath.Join(t.TempDir(), "fixture.lmu.gz")
	if err := os.WriteFile(path, compressed.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	capture, err := OpenReplay(path)
	if err != nil {
		t.Fatal(err)
	}
	defer capture.Close()
	reference := NewReplay("1.4.2.0", []ReplayEvent{
		{Kind: ReplayEventShm, Frame: padded[:objectOutSize]},
		{Kind: ReplayEventEndpoint, At: 100 * time.Millisecond, Started: 10 * time.Millisecond, Path: standingsPath, Body: standings},
		{Kind: ReplayEventEndpoint, At: 200 * time.Millisecond, Started: 110 * time.Millisecond, Path: sessionPath, Body: session},
		{Kind: ReplayEventEndpoint, At: 2200 * time.Millisecond, Started: 2100 * time.Millisecond, Path: standingsPath},
		{Kind: ReplayEventShm, At: 2300 * time.Millisecond, Frame: padded[:objectOutSize]},
		{Kind: ReplayEventDisconnected, At: 2350 * time.Millisecond},
		{Kind: ReplayEventTick, At: 2400 * time.Millisecond},
	})
	for _, record := range records[1:] {
		now, ok := capture.NextRecordedAt()
		if !ok || now != time.Duration(record.AtNS) {
			t.Fatalf("instante %s: %v", record.Kind, now)
		}
		got, gotOK, gotErr := capture.Poll(now)
		want, wantOK, wantErr := reference.Poll(now)
		if gotOK != wantOK || gotErr != wantErr || !reflect.DeepEqual(got, want) {
			t.Fatalf("foto distinta a %v: %v", now, gotErr)
		}
		if gotOK && len(got.State.Cars) != 37 {
			t.Fatalf("parrilla %d a %v", len(got.State.Cars), now)
		}
	}
	if _, ok := capture.NextRecordedAt(); ok {
		t.Fatal("eventos tras footer")
	}
	for _, test := range []struct {
		name string
		data []byte
	}{
		{"crc truncado", compressed.Bytes()[:compressed.Len()-5]},
		{"sin footer", recordingWithoutFooter(t)},
	} {
		t.Run(test.name, func(t *testing.T) {
			reader, err := NewReader(bytes.NewReader(test.data))
			if err != nil {
				t.Fatal(err)
			}
			defer reader.Close()
			for err == nil {
				_, err = reader.Next()
			}
			if err == io.EOF {
				t.Fatal("aceptó grabación incompleta")
			}
		})
	}
}

func recordingWithoutFooter(t *testing.T) []byte {
	var output bytes.Buffer
	w := NewWriter(&output)
	if err := w.Record(Record{Kind: "shm", Key: "LMU_Data", Body: []byte{1, 2}}); err != nil {
		t.Fatal(err)
	}
	if err := w.Finish(); err != nil {
		t.Fatal(err)
	}
	return output.Bytes()
}

func TestArchivedMenuCaptures(t *testing.T) {
	for _, name := range []string{"menu", "carga-practica", "monza-carga", "singlecar-entrada", "cierre-observado"} {
		t.Run(name, func(t *testing.T) {
			replay, err := OpenReplay(runtimeFixtures + "lmu-rest-2026-09-30/" + name + ".tar.gz")
			if err != nil {
				t.Fatal(err)
			}
			defer replay.Close()
			count := 0
			for now, ok := replay.NextRecordedAt(); ok; now, ok = replay.NextRecordedAt() {
				o, ok, err := replay.Poll(now)
				if err != nil || !ok || len(o.State.Cars) != 0 || o.State.SourceState != domain.SourceStateWaiting {
					t.Fatalf("foto %d a %v: %v, %v, %d", count, now, err, ok, len(o.State.Cars))
				}
				count++
			}
			if count == 0 {
				t.Fatal("captura vacía")
			}
		})
	}
}

func TestStableCopy(t *testing.T) {
	dst, scratch := make([]byte, objectOutSize), make([]byte, objectOutSize)
	for _, test := range []struct {
		reads []byte
		want  error
	}{
		{[]byte{1, 1}, nil}, {[]byte{1, 2, 2}, nil}, {[]byte{1, 2, 3, 4}, errUnstable},
	} {
		calls := 0
		err := readStable(dst, scratch, func(target []byte) error {
			target[objectOutSize-1] = test.reads[calls]
			calls++
			return nil
		})
		if err != test.want || calls != len(test.reads) || dst[objectOutSize-1] != test.reads[len(test.reads)-1] {
			t.Fatalf("lecturas %v: %d, %v", test.reads, calls, err)
		}
	}
	if err := readStable(dst[:len(dst)-1], scratch, func([]byte) error { t.Fatal("lectura fuera de cota"); return nil }); err != errSnapshotSize {
		t.Fatal(err)
	}
}

func TestLoopbackREST(t *testing.T) {
	for _, test := range []struct {
		name     string
		code     int
		size     int
		accepted bool
	}{
		{"ok", 200, 2, true}, {"redirect", 302, 2, false}, {"server error", 500, 2, false}, {"empty", 200, 0, false}, {"oversized", 200, maxResponseBytes + 1, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != standingsPath {
					t.Errorf("endpoint: %s", r.URL.Path)
				}
				if test.code == 302 {
					w.Header().Set("Location", sessionPath)
				}
				w.WriteHeader(test.code)
				_, _ = w.Write(bytes.Repeat([]byte{'a'}, test.size))
			}))
			defer server.Close()
			client := newRESTClient(uint16(server.Listener.Addr().(*net.TCPAddr).Port))
			defer client.client.CloseIdleConnections()
			if got := client.fetch(t.Context(), standingsPath); (got != nil) != test.accepted {
				t.Fatalf("cuerpo de %d bytes", len(got))
			}
		})
	}
}

func TestRESTCacheJoinsOnlyValidCurrentEvidence(t *testing.T) {
	var c cache
	body := []byte(`[{"slotID":1,"carNumber":"007","vehicleName":" Car "},
		{"slotID":2,"carNumber":"X","vehicleName":"Hyper","pitstops":2,"veFraction":0.5,"flag":"BLACK"},
		{"slotID":3,"carNumber":"3"},{"slotID":3,"carNumber":"4"}]`)
	if err := c.acceptStandings(body, time.Second); err != nil {
		t.Fatal(err)
	}
	if err := c.acceptStandings([]byte(`[{"slotID":1.0}]`), 2*time.Second); err != errMalformed {
		t.Fatalf("slot fraccionario: %v", err)
	}
	tr := translator{rest: c}
	if len(c.standings) != 2 || c.standings[1].number != "007" || c.standings[1].vehicle != "Car" {
		t.Fatalf("coches: %+v", c.standings)
	}
	v := vehicle{slot: 2, name: "Hyper"}
	row, fresh := tr.carDetails(&v, 3*time.Second)
	if !fresh || row.number != "" || row.pitStops != when(uint32(2), true) ||
		row.energy != when(0.5, true) || row.flag != when(domain.FlagKindBlack, true) {
		t.Fatalf("señales REST: %+v", row)
	}
	if _, fresh := tr.carDetails(&v, 3*time.Second+1); fresh {
		t.Fatal("caché fuera de TTL")
	}
	v.name = "Distinto"
	if row, _ := tr.carDetails(&v, time.Second); row != (carNumber{}) {
		t.Fatal("señales de otro coche")
	}
	v.name, tr.floor = "Hyper", time.Second+1
	if row, _ := tr.carDetails(&v, 2*time.Second); row != (carNumber{}) {
		t.Fatal("señales de otra sesión")
	}
}

func frame47(t testing.TB) ([]byte, string) {
	t.Helper()
	replay, err := OpenReplay(corpusPath)
	if err != nil {
		t.Fatal(err)
	}
	defer replay.Close()
	replay.peek()
	if replay.pendingErr != nil || len(replay.pending.Frame) != objectOutSize {
		t.Fatalf("primer evento: %v", replay.pendingErr)
	}
	return replay.pending.Frame, replay.build
}

func BenchmarkSnapshot47(b *testing.B) {
	raw, build := frame47(b)
	dst, scratch := make([]byte, objectOutSize), make([]byte, objectOutSize)
	snapshot := func(target []byte) error { copy(target, raw); return nil }
	var f frame
	if err := f.admit(raw, build); err != nil || f.count != 47 {
		b.Fatalf("fixture: %d, %v", f.count, err)
	}
	b.Run("Copy", func(b *testing.B) {
		b.ReportAllocs()
		b.SetBytes(objectOutSize)
		for b.Loop() {
			if err := readStable(dst, scratch, snapshot); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("CopyAndDecode", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if err := readStable(dst, scratch, snapshot); err != nil {
				b.Fatal(err)
			}
			if err := f.admit(dst, build); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("CopyAndTranslate", func(b *testing.B) {
		b.ReportAllocs()
		var t translator
		if _, err := t.observe(raw, build, 0); err != nil {
			b.Fatal(err)
		}
		for b.Loop() {
			if err := readStable(dst, scratch, snapshot); err != nil {
				b.Fatal(err)
			}
			if _, err := t.observe(dst, build, 0); err != nil {
				b.Fatal(err)
			}
		}
	})
}

func TestReplayDisconnectAndReadmission(t *testing.T) {
	raw, build := frame47(t)
	r := NewReplay(build, []ReplayEvent{
		{Kind: ReplayEventShm, Frame: raw},
		{Kind: ReplayEventDisconnected, At: time.Second},
		{Kind: ReplayEventEndpoint, At: 2 * time.Second, Path: sessionPath, Body: []byte("{}")},
		{Kind: ReplayEventShm, At: 3 * time.Second, Frame: raw},
	})
	if _, ok, err := r.Poll(0); !ok || err != nil {
		t.Fatal(err)
	}
	if _, ok, err := r.Poll(time.Second); ok || !errors.Is(err, adapter.ErrDisconnected) {
		t.Fatalf("desconexión: %v", err)
	}
	if _, ok, err := r.Poll(2 * time.Second); ok || err != nil {
		t.Fatalf("REST sin SHM: %v", err)
	}
	if _, ok, err := r.Poll(3 * time.Second); !ok || err != nil {
		t.Fatalf("reconexión: %v", err)
	}
}
