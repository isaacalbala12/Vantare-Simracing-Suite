package analysis

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"vantare/core/internal/hubhost/module"
)

// La grabación de prueba es un guion: una respuesta por orden. Este mismo
// binario hace de ayudante de almacenamiento cuando recibe --read-only.
func TestMain(m *testing.M) {
	if len(os.Args) == 3 && os.Args[2] == "--read-only" {
		fakeHelper(os.Args[1])
		return
	}
	os.Exit(m.Run())
}

func fakeHelper(path string) {
	data, _ := os.ReadFile(path)
	var script map[string]json.RawMessage
	_ = json.Unmarshal(data, &script)
	out := bufio.NewWriter(os.Stdout)
	say := func(name string) {
		reply, ok := script[name]
		if !ok {
			reply = json.RawMessage(`["unsupported","meta"]`)
		}
		if string(reply) == `"hang"` {
			time.Sleep(time.Minute)
		}
		fmt.Fprintf(out, "%s\n", reply)
		out.Flush()
	}
	say("ready")
	seen := map[string]int{}
	for in := bufio.NewScanner(os.Stdin); in.Scan(); {
		var command []any
		_ = json.Unmarshal(in.Bytes(), &command)
		if command[0] == "plot-page" {
			script["plot-page"] = after(script["plot-page"], command[1].(float64))
		}
		name := command[0].(string)
		seen[name]++
		// "orden#2" responde solo a la segunda vez que llega la orden.
		if again := fmt.Sprintf("%s#%d", name, seen[name]); script[again] != nil {
			name = again
		}
		say(name)
	}
}

// after quita los bloques ya entregados, como el ayudante real.
func after(page json.RawMessage, index float64) json.RawMessage {
	var fields []any
	_ = json.Unmarshal(page, &fields)
	chunks := []any{}
	for _, c := range fields[2].([]any) {
		if c.(map[string]any)["index"].(float64) > index {
			chunks = append(chunks, c)
		}
	}
	fields[2] = chunks
	out, _ := json.Marshal(fields)
	return out
}

const signalJSON = `{"reliable":1,"estimated":0,"stale":0,"unavailable":0,"mean":1.5,"min":1,"max":2}`

func lapJSON(lap, first uint32, next string) string {
	return fmt.Sprintf(`{"epoch":1,"session":1,"car":7,"lap":%d,"first_chunk":%d,"next_chunk":%s,"sealed":true,"gap":false,
	"samples":2,"observed_span_s":1,"first_elapsed_s":0,"last_elapsed_s":90.125,"speed":%s,"throttle":%s,"brake":%s}`,
		lap, first, next, signalJSON, signalJSON, signalJSON)
}

func chunkJSON(index, lap int) string {
	return fmt.Sprintf(`{"index":%d,"epoch":1,"session":1,"car":7,"lap":%d,"offset":0,"gap":false,"samples":[
	{"distance":0,"elapsed":0,"speed":50,"throttle":0.5,"brake":null},{"distance":10,"elapsed":1,"speed":50,"throttle":0.5,"brake":null}]}`, index, lap)
}

// recording escribe un guion de dos vueltas; change retoca respuestas.
func recording(t *testing.T, root, name string, change map[string]string) string {
	t.Helper()
	script := map[string]string{
		"ready":     `["ready",2,true,2]`,
		"status":    `["status",2,true,2]`,
		"summaries": `["summaries","series-summary.v1",2,[` + lapJSON(0, 1, "2") + "," + lapJSON(1, 2, "null") + `],0]`,
		"plot-page": `["plot-page","series-plot.v1",[` + chunkJSON(1, 0) + "," + chunkJSON(2, 1) + `]]`,
		"session-summaries": `["session-summaries","series-session.v1",1,[{"epoch":1,"session":1,"kind":"race","kindText":"a\nb",
		"trackName":"Spa","vehicle":"","className":"GT3","startedAtMs":1000,"endedAtMs":null,"simElapsedS":null,"finalPosition":3,
		"finalClassPosition":null,"lapsCompleted":2,"bestLapMs":90125,"endReason":null,"sealed":false}]]`,
		"lap-times": `["lap-times","series-laps.v1",1,[{"epoch":1,"session":1,"car":7,"lap":0,"officialMs":90125,"sectorMs":[31000,30000,29125]}]]`,
	}
	for k, v := range change {
		script[k] = v
	}
	out := map[string]json.RawMessage{}
	for k, v := range script {
		out[k] = json.RawMessage(strings.ReplaceAll(strings.ReplaceAll(v, "\n", ""), "\t", ""))
	}
	data, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, name)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

type reply struct {
	id      uint32
	payload any
	err     error
}

type host struct {
	module.Host
	status  module.CoreStatus
	replies []reply
	skew    time.Duration // adelanta el reloj del anfitrión
}

func (h *host) Status() module.CoreStatus { return h.status }
func (h *host) Closing() bool             { return false }
func (h *host) Now() time.Time            { return time.Now().Add(h.skew) }
func (h *host) Reply(id uint32, _ string, payload any, err error) error {
	h.replies = append(h.replies, reply{id, payload, err})
	return nil
}

func allowedHost() *host {
	return &host{status: module.CoreStatus{Rights: module.Connected, Access: module.AccessView{Verified: true, Analysis: true}}}
}

func setup(t *testing.T) (*Module, *host, string) {
	t.Helper()
	root := filepath.Join(t.TempDir(), "recordings")
	if err := os.Mkdir(root, 0o700); err != nil {
		t.Fatal(err)
	}
	m := New(root)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	m.helper = exe
	t.Cleanup(func() { m.Close() })
	return m, allowedHost(), root
}

func call(t *testing.T, m *Module, h *host, id uint32, method string, fields string) (any, error) {
	t.Helper()
	return m.Request(h, id, method, json.RawMessage(`{"method":"`+method+`"`+fields+`}`))
}

// wait hace girar el módulo hasta la siguiente respuesta.
func wait(t *testing.T, m *Module, h *host) reply {
	t.Helper()
	for deadline := time.Now().Add(20 * time.Second); len(h.replies) == 0; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("sin respuesta")
		}
		if err := m.Tick(h); err != nil {
			t.Fatal(err)
		}
	}
	r := h.replies[0]
	h.replies = h.replies[1:]
	return r
}

func ids(t *testing.T, m *Module, h *host) []string {
	t.Helper()
	payload, err := call(t, m, h, 1, "analysis.catalog", "")
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, row := range payload.(catalogReply).Recordings {
		out = append(out, row.ID)
	}
	return out
}

func run(t *testing.T, m *Module, h *host, method, fields string) reply {
	t.Helper()
	if _, err := call(t, m, h, 9, method, fields); err != module.ErrLater {
		t.Fatalf("%s: %v", method, err)
	}
	return wait(t, m, h)
}

func kind(err error) string {
	var e *module.Error
	if errors.As(err, &e) {
		return e.Kind
	}
	return fmt.Sprint(err)
}

func TestInspectOpenCompareClose(t *testing.T) {
	m, h, root := setup(t)
	recording(t, root, "series-1700000000000-1.duckdb", nil)
	id := ids(t, m, h)[0]
	inspected := run(t, m, h, "analysis.inspect", `,"id":"`+id+`"`)
	i, ok := inspected.payload.(inspectReply)
	if !ok || i.State != "complete" || i.Laps != 2 || *i.BestLapApproxMs != 90125 || *i.Sessions[0].KindText != "a?b" || i.Sessions[0].Vehicle != nil {
		t.Fatalf("%+v %v", inspected.payload, inspected.err)
	}
	opened := run(t, m, h, "analysis.open", `,"id":"`+id+`"`)
	o, ok := opened.payload.(openReply)
	if !ok || o.Watermark != "2" || o.LossCause != nil || *o.Laps[0].LapTimeMs != 90125 || (*o.Laps[0].SectorsMs)[2] != 29125 ||
		o.Laps[1].LapTimeMs != nil || *o.Laps[1].Session != 0 {
		t.Fatalf("%+v %v", opened.payload, opened.err)
	}
	session := `,"session":"` + o.Session + `"`
	compared := run(t, m, h, "analysis.compare", session+`,"a":0,"b":1`)
	c, ok := compared.payload.(*Compare)
	if !ok || c.Speed.A[0].Value != "180.0" || c.Speed.B[1].Distance != "10.0" {
		t.Fatalf("%+v %v", compared.payload, compared.err)
	}
	if r := run(t, m, h, "analysis.compare", session+`,"a":0,"b":9`); kind(r.err) != "analysisNotFound" {
		t.Fatal(r.err)
	}
	if r := run(t, m, h, "analysis.close", session); r.err != nil {
		t.Fatal(r.err)
	}
	if _, err := call(t, m, h, 3, "analysis.compare", session+`,"a":0,"b":1`); kind(err) != "analysisNotFound" {
		t.Fatal(err)
	}
}

func TestLossesAndHelperFailures(t *testing.T) {
	m, h, root := setup(t)
	summaries := func(lost, cause string) string {
		return `["summaries","series-summary.v1",0,[],` + lost + cause + `]`
	}
	for name, c := range map[string]struct {
		script map[string]string
		state  string // de inspect
		err    string // de open
		tail   string
		cause  LossCause
	}{
		"perdidas en medio": {script: map[string]string{"summaries": summaries("3", `,"writerDown"`)}, state: "unconfirmed", tail: "0", cause: WriterDown},
		"cola perdida":      {script: map[string]string{"ready": `["ready",2,true,5]`, "status": `["status",2,true,5]`, "summaries": summaries("0", `,"raro"`)}, state: "unconfirmed", tail: "3", cause: UnknownCause},
		"sin motivo":        {script: map[string]string{"summaries": summaries("0", "")}, state: "complete", tail: "0"},
		"bloqueada":         {script: map[string]string{"ready": `["error","locked","x"]`}, state: "locked", err: "analysisLocked"},
		"incompatible":      {script: map[string]string{"ready": `["hello"]`}, state: "incompatible", err: "analysisIncompatible"},
		"ilegible":          {script: map[string]string{"ready": `["error","algo","x"]`}, state: "unreadable", err: "analysisUnreadable"},
		"cambiada":          {script: map[string]string{"status": `["status",3,true,2]`}, err: "analysisChanged"},
		"trama enorme":      {script: map[string]string{"ready": `"` + strings.Repeat("x", maxFrame) + `"`}, state: "unreadable", err: "analysisUnreadable"},
		"sin metadatos":     {script: map[string]string{"session-summaries": `["unsupported","meta"]`, "lap-times": `["unsupported","meta"]`}, state: "complete", tail: "0"},
	} {
		path := recording(t, root, "series-1700000000000-1.duckdb", c.script)
		id := ids(t, m, h)[0]
		if c.state != "" {
			r := run(t, m, h, "analysis.inspect", `,"id":"`+id+`"`)
			if i, ok := r.payload.(inspectReply); !ok || i.State != c.state {
				t.Errorf("%s: %+v %v", name, r.payload, r.err)
			}
		}
		r := run(t, m, h, "analysis.open", `,"id":"`+id+`"`)
		if c.err != "" {
			if kind(r.err) != c.err {
				t.Errorf("%s: %v", name, r.err)
			}
		} else if o, ok := r.payload.(openReply); !ok || o.LostTailBlocks != c.tail ||
			c.cause == "" && o.LossCause != nil || c.cause != "" && (o.LossCause == nil || *o.LossCause != c.cause) {
			t.Errorf("%s: %+v %v", name, r.payload, r.err)
		}
		os.Remove(path)
	}
}

func TestPages(t *testing.T) {
	_, _, root := setup(t)
	exe, _ := os.Executable()
	read := func(change map[string]string) (*Reader, []*Sample, *module.Error) {
		path := recording(t, root, "series-1700000000000-1.duckdb", change)
		r, err := Open(t.Context(), exe, path, time.Now().Add(helperTimeout))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(r.Close)
		s, err := r.Summaries(time.Now().Add(helperTimeout))
		if err != nil {
			t.Fatal(err)
		}
		samples, failed := r.samples(s.Laps[1], time.Now().Add(helperTimeout), func() *module.Error { return nil })
		return r, samples, failed
	}
	jump := strings.Replace(chunkJSON(2, 1), `"offset":0`, `"offset":4`, 1)
	if _, samples, err := read(map[string]string{"plot-page": `["plot-page","series-plot.v1",[` + jump + `]]`}); err != nil || len(samples) != 3 || samples[0] != nil {
		t.Fatal(samples, err)
	}
	for name, chunks := range map[string]string{
		"repetido": chunkJSON(1, 1), "fuera del watermark": chunkJSON(3, 1), "otra vuelta": chunkJSON(2, 0), "vacía": "",
		"17 bloques": strings.Repeat(chunkJSON(2, 1)+",", 16) + chunkJSON(2, 1),
	} {
		if r, _, err := read(map[string]string{"plot-page": `["plot-page","series-plot.v1",[` + chunks + `]]`}); err == nil || !r.closed {
			t.Error(name)
		}
	}
}

func TestRightsCancelAndBusy(t *testing.T) {
	m, h, root := setup(t)
	recording(t, root, "series-1700000000000-1.duckdb", map[string]string{"ready": `"hang"`})
	id := ids(t, m, h)[0]
	open := func() {
		t.Helper()
		if _, err := call(t, m, h, 4, "analysis.open", `,"id":"`+id+`"`); err != module.ErrLater {
			t.Fatal(err)
		}
	}
	for name, change := range map[string]func(*module.CoreStatus){
		"sin verificar": func(s *module.CoreStatus) { s.Access.Verified = false },
		"bloqueada":     func(s *module.CoreStatus) { s.Access.Blocked = true },
		"sin derecho":   func(s *module.CoreStatus) { s.Access.Analysis = false },
		"sin derechos":  func(s *module.CoreStatus) { s.Rights = module.Unavailable },
	} {
		denied := allowedHost()
		change(&denied.status)
		for _, method := range []string{"analysis.status", "analysis.catalog", "analysis.cancel"} {
			if _, err := call(t, m, denied, 2, method, ""); err != module.ErrDenied {
				t.Errorf("%s %s: %v", name, method, err)
			}
		}
	}
	if len(m.paths) != 0 {
		t.Fatal("sin derecho no quedan tokens")
	}
	id = ids(t, m, h)[0]
	open()
	if _, err := call(t, m, h, 5, "analysis.inspect", `,"id":"`+id+`"`); err != module.ErrBusy {
		t.Fatal(err)
	}
	if _, err := call(t, m, h, 5, "analysis.catalog", ""); err != module.ErrBusy {
		t.Fatal(err)
	}
	// Un token mal formado se rechaza antes de mirar si hay trabajo en curso.
	if _, err := call(t, m, h, 5, "analysis.open", `,"id":"x"`); kind(err) != "analysisNotFound" {
		t.Fatal(err)
	}
	p, err := call(t, m, h, 6, "analysis.cancel", "")
	if err != nil || !p.(cancelReply).Cancelled || len(h.replies) != 1 || h.replies[0].id != 4 || kind(h.replies[0].err) != "analysisCancelled" {
		t.Fatalf("%v %v %+v", p, err, h.replies)
	}
	h.replies = nil
	// La respuesta tardía del trabajador se descarta y libera el hueco.
	for deadline := time.Now().Add(5 * time.Second); m.pending != nil && time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		m.Tick(h)
	}
	if m.pending != nil || len(h.replies) != 0 {
		t.Fatal("respondió dos veces")
	}
	// Plazo absoluto, pérdida del derecho y cierre contestan una sola vez.
	open()
	h.skew = jobTimeout
	if r := wait(t, m, h); kind(r.err) != "analysisTimeout" {
		t.Fatal(r.err)
	}
	h.skew = 0
	for m.pending != nil {
		m.Tick(h)
		time.Sleep(5 * time.Millisecond)
	}
	open()
	h.status.Access.Analysis = false
	if r := wait(t, m, h); r.err != module.ErrDenied || len(m.paths) != 0 {
		t.Fatal(r.err)
	}
	h.status.Access.Analysis = true
	for m.pending != nil {
		m.Tick(h)
		time.Sleep(5 * time.Millisecond)
	}
	id = ids(t, m, h)[0]
	open()
	if err := m.Closing(h); err != nil || len(h.replies) != 1 || kind(h.replies[0].err) != "analysisCancelled" {
		t.Fatal(err, h.replies)
	}
}

func TestRecordingInProgress(t *testing.T) {
	m, h, root := setup(t)
	name := "series-1700000000000-1.duckdb"
	recording(t, root, name, nil)
	recording(t, root, "series-1700000000001-1.duckdb", nil)
	os.WriteFile(filepath.Join(root, "recording-status.json"), []byte(`{"state":"recording","file":"`+name+`","cause":null}`), 0o600)
	m.alive = func(string) bool { return true }
	payload, err := call(t, m, h, 1, "analysis.catalog", "")
	rows := payload.(catalogReply).Recordings
	if err != nil || rows[0].Recording || !rows[1].Recording || rows[0].StartedAtMs != 1700000000001 {
		t.Fatal(rows, err)
	}
	for _, method := range []string{"analysis.open", "analysis.inspect"} {
		if _, err := call(t, m, h, 2, method, `,"id":"`+rows[1].ID+`"`); kind(err) != "analysisLocked" {
			t.Error(method, err)
		}
	}
	m.alive = func(string) bool { return false }
	if r := run(t, m, h, "analysis.inspect", `,"id":"`+rows[1].ID+`"`); r.err != nil {
		t.Fatal(r.err)
	}
	for _, bad := range []string{"x", strings.Repeat("A", 64), strings.Repeat("a", 64)} {
		if _, err := call(t, m, h, 3, "analysis.open", `,"id":"`+bad+`"`); kind(err) != "analysisNotFound" {
			t.Error(bad, err)
		}
	}
}

// La grabación que se abre tiene que ser la que se listó.
func TestARecordingReplacedBeforeOpeningIsRefused(t *testing.T) {
	_, _, root := setup(t)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	path := recording(t, root, "series-1700000000000-1.duckdb", nil)
	stamp, err := stampOf(path)
	if err != nil {
		t.Fatal(err)
	}
	w := &worker{helper: exe}
	for created, want := range map[int64]string{stamp.created: "", stamp.created + 1: "analysisChanged"} {
		reader, _, _, failed := w.read(&job{path: path, created: created, cancel: context.Background(), deadline: time.Now().Add(10 * time.Second)})
		got := ""
		if failed != nil {
			got = failed.Kind
		} else {
			reader.Close()
		}
		if got != want {
			t.Error(created, got)
		}
	}
}

// Ocupada, de un núcleo en marcha y recién escrita: la está terminando de
// guardar Vantare. Si no, es de otro programa.
func TestABusyRecordingOfTheRunningCoreIsBeingSaved(t *testing.T) {
	for name, tc := range map[string]struct {
		alive bool
		age   time.Duration
		want  string
	}{
		"cerrándose":       {true, 0, "analysisClosing"},
		"núcleo parado":    {false, 0, "analysisLocked"},
		"de hace una hora": {true, time.Hour, "analysisLocked"},
	} {
		t.Run(name, func(t *testing.T) {
			m, h, root := setup(t)
			m.alive = func(string) bool { return tc.alive }
			path := recording(t, root, "series-1700000000000-1.duckdb", map[string]string{"ready": `["error","locked","x"]`})
			at := time.Now().Add(-tc.age)
			if err := os.Chtimes(path, at, at); err != nil {
				t.Fatal(err)
			}
			for _, method := range []string{"analysis.inspect", "analysis.open"} {
				id := ids(t, m, h)[0]
				if r := run(t, m, h, method, `,"id":"`+id+`"`); kind(r.err) != tc.want {
					// inspect dice «ocupada» en su estado, no como error.
					reply, ok := r.payload.(inspectReply)
					if tc.want != "analysisLocked" || !ok || reply.State != "locked" {
						t.Error(method, r.err, r.payload)
					}
				}
			}
		})
	}
}

// El núcleo guarda 500: el catálogo tiene que listarlas, y alguna más que la
// poda no haya podido borrar.
func TestTheCatalogHoldsEverythingTheCoreKeeps(t *testing.T) {
	m, h, root := setup(t)
	for i := range 520 {
		if err := os.WriteFile(filepath.Join(root, fmt.Sprintf("series-%d-1.duckdb", i+1)), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if got := len(ids(t, m, h)); got != 520 {
		t.Fatal(got)
	}
}
