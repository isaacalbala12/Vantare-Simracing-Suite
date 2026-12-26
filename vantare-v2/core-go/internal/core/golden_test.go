package core_test

// Prueba equivalente a native/runtime/tests/telemetry_golden.rs (LMU): los
// mismos corpus, época 1463 y reloj de la grabación, contra los mismos bytes
// congelados. La vista v9 retira de la foto v11 lo que el golden no cubre.

import (
	"bufio"
	"bytes"
	"cmp"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"slices"
	"testing"
	"time"

	"vantare/core/internal/core"
	"vantare/core/internal/core/frenterust"
	"vantare/core/internal/domain"
	"vantare/core/internal/ipc"
)

const native = "../../../native/"

func read(t testing.TB, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func golden(t *testing.T, name string) [][]byte {
	t.Helper()
	file, err := os.Open(native + "runtime/tests/golden/" + name + ".jsonl.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	unzip, err := gzip.NewReader(file)
	if err != nil {
		t.Fatal(err)
	}
	all, err := io.ReadAll(bufio.NewReader(unzip))
	if err != nil {
		t.Fatal(err)
	}
	if len(all) == 0 || all[len(all)-1] != '\n' {
		t.Fatal("golden truncado")
	}
	return bytes.Split(all[:len(all)-1], []byte("\n"))
}

// object es un objeto JSON que conserva el orden y los bytes de sus valores.
type object []member

type member struct {
	key   string
	value json.RawMessage
}

func parse(t testing.TB, data []byte) object {
	t.Helper()
	decoder := json.NewDecoder(bytes.NewReader(data))
	var out object
	if _, err := decoder.Token(); err != nil {
		t.Fatal(err)
	}
	for decoder.More() {
		key, err := decoder.Token()
		if err != nil {
			t.Fatal(err)
		}
		var value json.RawMessage
		if err := decoder.Decode(&value); err != nil {
			t.Fatal(err)
		}
		out = append(out, member{key.(string), value})
	}
	return out
}

func (o object) json() []byte {
	out := []byte{'{'}
	for i, m := range o {
		if i > 0 {
			out = append(out, ',')
		}
		key, _ := json.Marshal(m.key)
		out = append(append(append(out, key...), ':'), m.value...)
	}
	return append(out, '}')
}

func (o object) edit(key string, change func(json.RawMessage) json.RawMessage) {
	for i := range o {
		if o[i].key == key {
			o[i].value = change(o[i].value)
		}
	}
}

func (o object) without(t testing.TB, keys ...string) object {
	t.Helper()
	for _, key := range keys {
		n := len(o)
		o = slices.DeleteFunc(o, func(m member) bool { return m.key == key })
		if len(o) == n {
			t.Fatalf("falta el campo %s", key)
		}
	}
	return o
}

var v11Timing = []string{"started_at_s", "finished_at_s", "scheduled_end_s", "start_phase", "distance_to_start_line_m", "next_kind", "next_starts_at_s"}

// v9 es la vista v9 de una foto v11 serializada.
func v9(t testing.TB, data []byte, situation bool) []byte {
	t.Helper()
	view := parse(t, data)
	view.edit("version", func(v json.RawMessage) json.RawMessage {
		if string(v) != "11" {
			t.Fatalf("revisar la vista al cambiar el DTO: versión %s", v)
		}
		return json.RawMessage("9")
	})
	view.edit("state", func(state json.RawMessage) json.RawMessage {
		s := parse(t, state)
		if situation {
			s = s.without(t, "driving_situation")
		}
		s.edit("session", func(session json.RawMessage) json.RawMessage {
			return parse(t, session).without(t, v11Timing...).json()
		})
		return s.json()
	})
	return view.json()
}

// oracle es la foto como la ve el golden (#1638: vehículo, paradas y ceros REST
// no existían al congelarlo).
func oracle(t testing.TB, snapshot *domain.Snapshot) []byte {
	t.Helper()
	view := snapshot.Clone()
	for i := range view.State.Cars {
		view.State.Cars[i].Vehicle = ""
		view.State.Cars[i].PitStops = domain.Quality[uint32]{}
	}
	weather := &view.State.Session.Weather
	for _, value := range []*domain.Quality[float64]{&weather.WindSpeedMps, &weather.TrackWetness} {
		if *value == domain.Reliable(0.0) || *value == domain.Stale(0.0) {
			*value = domain.Quality[float64]{}
		}
	}
	data, err := ipc.SnapshotToJSON(&view)
	if err != nil {
		t.Fatal(err)
	}
	return v9(t, data, true)
}

// fixture es la vista v9 de las fotos de la UI, que proceden de estos replays.
func fixture(t *testing.T, name string) []byte {
	t.Helper()
	data := read(t, native+"ui/fixtures/telemetry-real/"+name)
	photo := func(raw []byte) []byte {
		var compact bytes.Buffer
		if err := json.Compact(&compact, raw); err != nil {
			t.Fatal(err)
		}
		view := parse(t, compact.Bytes())
		if string(view[0].value) != "11" {
			view.edit("version", func(json.RawMessage) json.RawMessage { return json.RawMessage("9") })
			return view.json()
		}
		// Las fixtures no retiran driving_situation: el oráculo sí.
		return v9(t, compact.Bytes(), false)
	}
	if bytes.HasPrefix(data, []byte("[")) {
		var photos []json.RawMessage
		if err := json.Unmarshal(data, &photos); err != nil {
			t.Fatal(err)
		}
		rows := make([][]byte, len(photos))
		for i := range photos {
			rows[i] = photo(photos[i])
		}
		return []byte("[\n" + string(bytes.Join(rows, []byte(",\n"))) + "\n]\n")
	}
	return photo(data)
}

// once entrega una observación ya leída.
type once struct {
	observation *domain.Observation
}

func (o *once) Poll(time.Duration) (domain.Observation, bool, error) {
	if o.observation == nil {
		return domain.Observation{}, false, nil
	}
	next := *o.observation
	o.observation = nil
	return next, true, nil
}
func (*once) FreshnessDetail(*domain.Snapshot) string { return "" }
func (*once) NextPoll() (time.Duration, bool)         { return 0, false }

// each recorre la fuente por la interfaz del adaptador y entrega cada foto.
func each(t testing.TB, c *core.Core, source domain.Adapter, now time.Duration, photo func(*domain.Observation, *domain.Snapshot)) int {
	t.Helper()
	count := 0
	for {
		observation, ok, err := source.Poll(now)
		if err != nil {
			if err == io.EOF {
				return count
			}
			t.Fatal(err)
		}
		if !ok {
			return count
		}
		if err := c.Step(&once{&observation}, observation.Origin.ReceivedAt); err != nil {
			t.Fatal(err)
		}
		count++
		photo(&observation, latest(c))
	}
}

// ruled es la foto obtenida con los cambios declarados frente a Rust ya
// comprobados y deshechos (ver frenterust).
func ruled(t *testing.T, got, want []byte) []byte {
	t.Helper()
	out, err := new(frenterust.Summary).Check(want, got)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func equal(t *testing.T, got, want []byte, label string) {
	t.Helper()
	if !bytes.Equal(got, want) {
		at := 0
		for at < len(got) && at < len(want) && got[at] == want[at] {
			at++
		}
		from := max(at-200, 0)
		t.Fatalf("%s difiere en el byte %d:\nobtenido %s\nesperado %s", label, at,
			got[from:min(at+120, len(got))], want[from:min(at+120, len(want))])
	}
}

func TestLMUFixturesMatchFrozenDTOs(t *testing.T) {
	want := golden(t, "lmu")
	var got [][]byte
	for _, f := range [][2]string{
		{"lmu-fixture.bin", "1.3.0.0"},
		{"lmu-menu-fixture.bin", "1.3.0.0"},
		{"lmu-1.4-menu-fixture.bin", "1.4.0.0"},
		{"lmu-1.4.1.3-menu-fixture.bin", "1.4.1.3"},
		{"lmu-1.4.2.0-menu-fixture.bin", "1.4.2.0"},
	} {
		c := core.New(1463)
		n := each(t, c, open(t, testdata+f[0], f[1]), 0, func(_ *domain.Observation, s *domain.Snapshot) {
			got = append(got, oracle(t, s))
		})
		if n != 1 {
			t.Fatalf("%s: %d observaciones", f[0], n)
		}
		if f[0] == "lmu-menu-fixture.bin" {
			scene := fixture(t, "lmu-menu.snapshot.json")
			equal(t, ruled(t, got[len(got)-1], scene), scene, "escena de menú")
		}
		c.Tick(500 * time.Millisecond)
		got = append(got, oracle(t, latest(c)))
		if f[0] == "lmu-fixture.bin" {
			scene := fixture(t, "lmu-stale.snapshot.json")
			equal(t, ruled(t, got[len(got)-1], scene), scene, "escena stale")
		}
	}
	if len(got) != len(want) || len(want) != 10 {
		t.Fatalf("%d fotos de %d", len(got), len(want))
	}
	for i := range got {
		equal(t, ruled(t, got[i], want[i]), want[i], fmt.Sprintf("foto %d", i+1))
	}
}

// identity exige que circuito o tipo distintos traigan otro SessionID.
type identity struct {
	id    domain.SessionID
	seen  bool
	track string
	kind  domain.SessionKind
}

func (s *identity) observe(t testing.TB, o *domain.Observation) {
	session := &o.State.Session
	if !s.seen || s.id != session.ID {
		*s = identity{id: session.ID, seen: true}
	}
	if track, ok := session.TrackName.LastKnown(); ok {
		if s.track != "" && s.track != track {
			t.Fatal("circuito distinto exige SessionID nuevo")
		}
		s.track = track
	}
	if kind, ok := session.Kind.LastKnown(); ok {
		if s.kind != (domain.SessionKind{}) && s.kind != kind {
			t.Fatal("tipo distinto exige SessionID nuevo")
		}
		s.kind = kind
	}
}

func TestLMU47CorpusMatchesFrozenDTOs(t *testing.T) {
	want := golden(t, "lmu47")
	replay := open(t, lmu47)
	c := core.New(1463)
	session := &identity{}
	check := &invariants{}
	practice := &invariants{gaps: true}
	index := 0
	n := each(t, c, replay, 61*time.Second, func(o *domain.Observation, s *domain.Snapshot) {
		session.observe(t, o)
		check.photo(t, s)
		practice.photo(t, s)
		got := oracle(t, s)
		if index == 0 {
			ui := fixture(t, "lmu47.snapshot.json")
			equal(t, ruled(t, got, ui), ui, "escena UI")
		}
		got = ruled(t, got, want[index])
		equal(t, got, want[index], fmt.Sprintf("foto %d", index+1))
		index++
	})
	if n != 3839 || len(want) != 3839 {
		t.Fatalf("%d fotos de %d", n, len(want))
	}
}

func TestInputSequenceMatchesLMU47WithObservedClock(t *testing.T) {
	replay := open(t, lmu47)
	c := core.New(1463)
	var rows [][]byte
	for now := time.Duration(0); now <= 61*time.Second && len(rows) < 12; now += 20 * time.Millisecond {
		for len(rows) < 12 {
			observation, ok, err := replay.Poll(now)
			if err != nil {
				t.Fatal(err)
			}
			if !ok {
				break
			}
			if err := c.Step(&once{&observation}, now); err != nil {
				t.Fatal(err)
			}
			rows = append(rows, oracle(t, latest(c)))
		}
	}
	want := fixture(t, "lmu47-input.sequence.json")
	var photos []json.RawMessage
	if err := json.Unmarshal(want, &photos); err != nil || len(photos) != len(rows) {
		t.Fatalf("secuencia de %d fotos, %d obtenidas: %v", len(photos), len(rows), err)
	}
	for i := range rows {
		var compact bytes.Buffer
		if err := json.Compact(&compact, photos[i]); err != nil {
			t.Fatal(err)
		}
		rows[i] = ruled(t, rows[i], compact.Bytes())
	}
	got := "[\n" + string(bytes.Join(rows, []byte(",\n"))) + "\n]\n"
	equal(t, []byte(got), want, "secuencia de entrada")
}

// invariants (#1537): revisión creciente, posiciones nativas únicas y 1..N con
// la parrilla completa, gap al líder creciente (en carrera, o siempre con
// gaps) y posiciones de clase en el orden de la general.
type invariants struct {
	gaps     bool
	epoch    uint64
	sequence uint64
	seen     bool
}

func (v *invariants) photo(t testing.TB, s *domain.Snapshot) {
	if v.seen && cmp.Or(cmp.Compare(s.Epoch, v.epoch), cmp.Compare(s.Sequence, v.sequence)) <= 0 {
		t.Fatalf("revisión %d/%d tras %d/%d", s.Epoch, s.Sequence, v.epoch, v.sequence)
	}
	v.epoch, v.sequence, v.seen = s.Epoch, s.Sequence, true
	var ordered []domain.Car
	for _, c := range s.State.Cars {
		if _, ok := c.Position.Current(); ok {
			ordered = append(ordered, c)
		}
	}
	slices.SortStableFunc(ordered, func(a, b domain.Car) int { return cmp.Compare(a.Position.Value, b.Position.Value) })
	for i := 1; i < len(ordered); i++ {
		if ordered[i].Position.Value == ordered[i-1].Position.Value {
			t.Fatalf("foto %d: posición %d duplicada", s.Sequence, ordered[i].Position.Value)
		}
	}
	n := len(s.State.Cars)
	if n > 0 && len(ordered) == n && int(ordered[n-1].Position.Value) == n && ordered[0].Position.Value != 1 {
		t.Fatalf("foto %d: huecos", s.Sequence)
	}
	race := s.State.Session.Kind.Value.Tag == domain.SessionKindRace
	if _, ok := s.State.Session.Kind.Current(); !ok {
		race = false
	}
	previous, has := 0.0, false
	classes := map[domain.ClassID]uint32{}
	for _, c := range ordered {
		if gap, ok := c.GapLeader.Current(); ok && gap.Kind == domain.GapKindTime {
			if (v.gaps || race) && has && gap.Seconds+1e-9 < previous {
				t.Fatalf("foto %d: gap P%d %v < %v", s.Sequence, c.Position.Value, gap.Seconds, previous)
			}
			previous, has = gap.Seconds, true
		}
		position, ok := c.ClassPosition.Current()
		if c.Class == nil || !ok {
			continue
		}
		if before, ok := classes[c.Class.ID]; ok && before >= position {
			t.Fatalf("foto %d: clase %d fuera de la general", s.Sequence, c.Class.ID)
		}
		classes[c.Class.ID] = position
	}
}

// latest es la copia propia de la última foto publicada.
func latest(c *core.Core) *domain.Snapshot {
	photo := &domain.Photo{}
	c.Latest(photo)
	return &photo.Snapshot
}
