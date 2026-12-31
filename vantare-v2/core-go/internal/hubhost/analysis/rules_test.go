package analysis

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"vantare/core/internal/hubhost/module"
)

const recordingName1 = "series-1700000000000-1.duckdb"

// openWith abre una grabación guionizada y devuelve la respuesta.
func openWith(t *testing.T, change map[string]string) (openReply, string) {
	t.Helper()
	m, h, root := setup(t)
	recording(t, root, recordingName1, change)
	r := run(t, m, h, "analysis.open", `,"id":"`+ids(t, m, h)[0]+`"`)
	if r.err != nil {
		return openReply{}, kind(r.err)
	}
	return r.payload.(openReply), ""
}

func sessionRow(session int, change func(map[string]any)) string {
	row := map[string]any{"epoch": 1, "session": session, "kind": "race", "kindText": "", "trackName": "", "vehicle": "",
		"className": "", "startedAtMs": 1, "endedAtMs": nil, "simElapsedS": nil, "finalPosition": nil,
		"finalClassPosition": nil, "lapsCompleted": nil, "bestLapMs": nil, "endReason": nil, "sealed": true}
	if change != nil {
		change(row)
	}
	data, _ := json.Marshal(row)
	return string(data)
}

func sessions(rows ...string) string {
	return fmt.Sprintf(`["session-summaries","series-session.v1",%d,[%s]]`, len(rows), strings.Join(rows, ","))
}

func lapTime(car, lap int) string {
	return fmt.Sprintf(`{"epoch":1,"session":1,"car":%d,"lap":%d,"officialMs":90125,"sectorMs":null}`, car, lap)
}

func lapTimes(total int, rows []string) string {
	return fmt.Sprintf(`["lap-times","series-laps.v1",%d,[%s]]`, total, strings.Join(rows, ","))
}

func page(from, n int) []string {
	var rows []string
	for i := range n {
		rows = append(rows, lapTime(7, from+i))
	}
	return rows
}

func many(n int) string {
	rows := make([]string, n)
	for i := range rows {
		rows[i] = lapJSON(uint32(i), 1, "null")
	}
	return fmt.Sprintf(`["summaries","series-summary.v1",%d,[%s],0]`, n, strings.Join(rows, ","))
}

func TestHelperFrames(t *testing.T) {
	for name, c := range map[string]struct {
		script map[string]string
		err    string
	}{
		"listo sin lista":      {map[string]string{"ready": `{}`}, "analysisIncompatible"},
		"listo mal tipado":     {map[string]string{"ready": `["ready",2,1,2]`}, "analysisUnreadable"},
		"listo desaparecida":   {map[string]string{"ready": `["error","missing","x"]`}, "analysisNotFound"},
		"listo incompatible":   {map[string]string{"ready": `["error","incompatible","x"]`}, "analysisIncompatible"},
		"versión de resúmenes": {map[string]string{"summaries": `["summaries","series-summary.v2",0,[],0]`}, "analysisIncompatible"},
		"total nulo":           {map[string]string{"summaries": `["summaries","series-summary.v1",null,[],0]`}, "analysisUnreadable"},
		"perdidas ausentes":    {map[string]string{"summaries": `["summaries","series-summary.v1",0,[]]`}, "analysisUnreadable"},
		"257 vueltas":          {map[string]string{"summaries": many(257)}, "analysisTooLarge"},
		"estado cambiado":      {map[string]string{"status#2": `["status",2,false,2]`}, "analysisChanged"},
		"intentos cambiados":   {map[string]string{"status": `["status",2,true,3]`}, "analysisChanged"},
		"sesiones sin orden":   {map[string]string{"session-summaries": sessions(sessionRow(1, nil), sessionRow(2, nil))}, "analysisUnreadable"},
		"sesiones repetidas":   {map[string]string{"session-summaries": sessions(sessionRow(1, nil), sessionRow(1, nil))}, "analysisUnreadable"},
		"sesión con extra":     {map[string]string{"session-summaries": sessions(sessionRow(1, func(r map[string]any) { r["x"] = 1 }))}, "analysisUnreadable"},
		"sesión sin fin":       {map[string]string{"session-summaries": sessions(sessionRow(1, func(r map[string]any) { delete(r, "endedAtMs") }))}, "analysisUnreadable"},
		"sesión tipo raro":     {map[string]string{"session-summaries": sessions(sessionRow(1, func(r map[string]any) { r["kind"] = "warmup" }))}, "analysisUnreadable"},
		"fin raro":             {map[string]string{"session-summaries": sessions(sessionRow(1, func(r map[string]any) { r["endReason"] = "x" }))}, "analysisUnreadable"},
		"texto largo":          {map[string]string{"session-summaries": sessions(sessionRow(1, func(r map[string]any) { r["vehicle"] = strings.Repeat("a", 257) }))}, "analysisUnreadable"},
		"tiempo negativo":      {map[string]string{"session-summaries": sessions(sessionRow(1, func(r map[string]any) { r["simElapsedS"] = -1 }))}, "analysisUnreadable"},
		"fecha insegura":       {map[string]string{"session-summaries": sessions(sessionRow(1, func(r map[string]any) { r["startedAtMs"] = uint64(1) << 53 }))}, "analysisUnreadable"},
		"fin inseguro":         {map[string]string{"session-summaries": sessions(sessionRow(1, func(r map[string]any) { r["endedAtMs"] = uint64(1) << 53 }))}, "analysisUnreadable"},
		"metadatos de otra":    {map[string]string{"session-summaries": `["session-summaries","series-session.v2",0,[]]`}, "analysisUnreadable"},
		"más filas que total":  {map[string]string{"session-summaries": `["session-summaries","series-session.v1",0,[` + sessionRow(1, nil) + `]]`}, "analysisUnreadable"},
	} {
		if _, got := openWith(t, c.script); got != c.err {
			t.Errorf("%s: %q, se esperaba %q", name, got, c.err)
		}
	}
}

// Los tiempos oficiales que no se pueden leer no impiden abrir: la vuelta va
// sin ellos; una grabación que cambió, sí.
func TestOfficialTimes(t *testing.T) {
	first := func(rows ...string) map[string]string {
		return map[string]string{"lap-times": lapTimes(len(rows), rows)}
	}
	for name, c := range map[string]struct {
		script map[string]string
		times  bool
		err    string
	}{
		"paginados":          {script: map[string]string{"lap-times": lapTimes(257, page(0, 256)), "lap-times#2": lapTimes(257, page(256, 1))}, times: true},
		"total cambiado":     {script: map[string]string{"lap-times": lapTimes(257, page(0, 256)), "lap-times#2": lapTimes(258, page(256, 2))}},
		"página incompleta":  {script: map[string]string{"lap-times": lapTimes(257, page(0, 255))}},
		"desaparecen":        {script: map[string]string{"lap-times": lapTimes(257, page(0, 256)), "lap-times#2": `["unsupported","meta"]`}},
		"más de 4096":        {script: map[string]string{"lap-times": lapTimes(4097, page(0, 256))}},
		"fuera de orden":     {script: first(lapTime(7, 1), lapTime(7, 0))},
		"repetida":           {script: first(lapTime(7, 0), lapTime(7, 0))},
		"de otra sesión":     {script: first(strings.Replace(lapTime(7, 0), `"session":1`, `"session":2`, 1))},
		"17 sectores":        {script: first(strings.Replace(lapTime(7, 0), `null`, "["+strings.Repeat("1,", 16)+"1]", 1))},
		"sin oficial":        {script: first(strings.Replace(lapTime(7, 0), `"officialMs":90125,`, "", 1))},
		"cambió al reabrir":  {script: map[string]string{"lap-times": `["x"]`, "status#4": `["status",3,true,2]`}, err: "analysisChanged"},
		"error del ayudante": {script: map[string]string{"lap-times": `["error","locked","x"]`}, err: "analysisLocked"},
	} {
		o, got := openWith(t, c.script)
		if got != c.err {
			t.Errorf("%s: %q, se esperaba %q", name, got, c.err)
		} else if c.err == "" && (len(o.Laps) != 2 || (o.Laps[0].LapTimeMs != nil) != c.times) {
			t.Errorf("%s: %+v", name, o.Laps)
		}
	}
}

func TestPageRules(t *testing.T) {
	compare := func(change map[string]string, a, b int) (*Compare, string) {
		m, h, root := setup(t)
		recording(t, root, recordingName1, change)
		o := run(t, m, h, "analysis.open", `,"id":"`+ids(t, m, h)[0]+`"`).payload.(openReply)
		r := run(t, m, h, "analysis.compare", fmt.Sprintf(`,"session":"%s","a":%d,"b":%d`, o.Session, a, b))
		if r.err != nil {
			return nil, kind(r.err)
		}
		return r.payload.(*Compare), ""
	}
	chunks := func(c ...string) string { return `["plot-page","series-plot.v1",[` + strings.Join(c, ",") + `]]` }
	big := strings.Replace(chunkJSON(1, 0), `[`, `[`+strings.Repeat(`{"distance":1,"elapsed":1,"speed":1,"throttle":1,"brake":1},`, 63), 1)
	for name, c := range map[string]struct {
		change map[string]string
		a, b   int
		err    string
		delta  DeltaUnavailable
		points int
	}{
		"dos vueltas":      {a: 0, b: 1, points: 2},
		"misma vuelta":     {a: 1, b: 1, points: 2},
		"b fuera":          {a: 0, b: 2, err: "analysisNotFound"},
		"a fuera":          {a: 2, b: 0, err: "analysisNotFound"},
		"otro coche":       {change: map[string]string{"summaries": `["summaries","series-summary.v1",2,[` + lapJSON(0, 1, "2") + "," + strings.Replace(lapJSON(1, 2, "null"), `"car":7`, `"car":8`, 1) + `],0]`}, a: 0, b: 1, err: "analysisIncomparable"},
		"65 fotos":         {change: map[string]string{"plot-page": chunks(big, chunkJSON(2, 1))}, a: 0, b: 1, err: "analysisUnreadable"},
		"versión":          {change: map[string]string{"plot-page": `["plot-page","series-plot.v2",[]]`}, a: 0, b: 1, err: "analysisIncompatible"},
		"bloque con hueco": {change: map[string]string{"plot-page": chunks(strings.Replace(chunkJSON(1, 0), `"gap":false`, `"gap":true`, 1), chunkJSON(2, 1))}, a: 0, b: 1, delta: GapInA, points: 2},
		"vuelta sin fotos": {change: map[string]string{"plot-page": chunks(chunkJSON(2, 1))}, a: 0, b: 1, err: "analysisIncomparable"},
	} {
		got, err := compare(c.change, c.a, c.b)
		switch {
		case err != c.err:
			t.Errorf("%s: %q, se esperaba %q", name, err, c.err)
		case c.err != "":
		case c.delta == "" && (got.Delta == nil || len(*got.Delta) != c.points),
			c.delta != "" && (got.DeltaUnavailable == nil || *got.DeltaUnavailable != c.delta),
			len(got.Speed.A) != c.points:
			t.Errorf("%s: %+v", name, got)
		}
	}
}

func TestCatalogRules(t *testing.T) {
	m, h, root := setup(t)
	os.Remove(root)
	if len(ids(t, m, h)) != 0 {
		t.Fatal("sin carpeta, vacío")
	}
	if err := os.Mkdir(root, 0o700); err != nil {
		t.Fatal(err)
	}
	os.Mkdir(filepath.Join(root, "series-1700000000009-1.duckdb"), 0o700)
	for _, name := range []string{".duckdb", "notas.txt", "x.duckdb.wal", "series-1700000000005-1.duckdb", "series-1700000000006-1.DUCKDB"} {
		os.WriteFile(filepath.Join(root, name), []byte("x"), 0o600)
	}
	// Sin época válida en el nombre cuenta la fecha del archivo: la más reciente.
	os.WriteFile(filepath.Join(root, "series-99999999999999-1.duckdb"), []byte("xx"), 0o600)
	payload, err := call(t, m, h, 1, "analysis.catalog", "")
	if err != nil {
		t.Fatal(err)
	}
	rows := payload.(catalogReply).Recordings
	if len(rows) != 3 || rows[0].StartedAtMs < 1_750_000_000_000 || rows[2].StartedAtMs != 1700000000005 {
		t.Fatalf("%+v", rows)
	}
	for i := range catalogMax - 2 {
		os.WriteFile(filepath.Join(root, fmt.Sprintf("series-%d-2.duckdb", i+1)), nil, 0o600)
	}
	if _, err := call(t, m, h, 1, "analysis.catalog", ""); kind(err) != "analysisTooMany" {
		t.Fatal(err)
	}
}

// El juego sale de la nota que deja el núcleo; sin ella, o rara, no se supone.
func TestCatalogSaysTheGameOnlyWhenItWasNoted(t *testing.T) {
	m, h, root := setup(t)
	for name, note := range map[string]string{"1": "lmu", "2": "acc", "3": "", "4": "iracing"} {
		base := filepath.Join(root, "series-170000000000"+name+"-1")
		os.WriteFile(base+".duckdb", []byte("x"), 0o600)
		if note != "" {
			os.WriteFile(base+".game", []byte(note), 0o600)
		}
	}
	payload, err := call(t, m, h, 1, "analysis.catalog", "")
	if err != nil {
		t.Fatal(err)
	}
	var games []string
	for _, row := range payload.(catalogReply).Recordings {
		games = append(games, row.Game)
	}
	if want := []string{"", "", "acc", "lmu"}; !slices.Equal(games, want) {
		t.Fatalf("%q", games)
	}
}

// Una fila del catálogo deja de valer si su archivo desaparece o se sustituye.
func TestReplacedRecording(t *testing.T) {
	m, h, root := setup(t)
	path := recording(t, root, recordingName1, nil)
	id := ids(t, m, h)[0]
	data, _ := os.ReadFile(path)
	os.Remove(path)
	if _, err := call(t, m, h, 1, "analysis.open", `,"id":"`+id+`"`); kind(err) != "analysisChanged" {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	// Windows puede conservar la fecha de creación si el archivo se recrea
	// enseguida: se pone otra a propósito.
	file, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	created := syscall.NsecToFiletime(time.Now().Add(time.Hour).UnixNano())
	err = syscall.SetFileTime(syscall.Handle(file.Fd()), &created, nil, nil)
	if err := errors.Join(err, file.Close()); err != nil {
		t.Fatal(err)
	}
	if _, err := call(t, m, h, 1, "analysis.inspect", `,"id":"`+id+`"`); kind(err) != "analysisChanged" {
		t.Fatal(err)
	}
}

// El resultado de inspeccionar se guarda mientras el archivo no cambie; un
// bloqueo, no.
func TestInspectCache(t *testing.T) {
	for first, again := range map[string]string{`["error","algo","x"]`: "unreadable", `["error","locked","x"]`: "complete"} {
		m, h, root := setup(t)
		path := recording(t, root, recordingName1, map[string]string{"ready": first})
		id := ids(t, m, h)[0]
		state := func() string {
			return run(t, m, h, "analysis.inspect", `,"id":"`+id+`"`).payload.(inspectReply).State
		}
		state()
		info, _ := os.Stat(path)
		good := recording(t, t.TempDir(), recordingName1, nil)
		data, _ := os.ReadFile(good)
		// Mismo tamaño y fechas: el sello no cambia.
		if len(data) > int(info.Size()) {
			t.Fatal("el guion bueno no cabe")
		}
		padded := append(data, strings.Repeat(" ", int(info.Size())-len(data))...)
		os.WriteFile(path, padded, 0o600)
		os.Chtimes(path, info.ModTime(), info.ModTime())
		if got := state(); got != again {
			t.Errorf("%s: %s, se esperaba %s", first, got, again)
		}
	}
}

func TestPendingAndSession(t *testing.T) {
	m, h, root := setup(t)
	recording(t, root, recordingName1, nil)
	id := ids(t, m, h)[0]
	first := run(t, m, h, "analysis.open", `,"id":"`+id+`"`).payload.(openReply).Session
	second := run(t, m, h, "analysis.open", `,"id":"`+id+`"`).payload.(openReply).Session
	compare := func(session string) string {
		_, err := call(t, m, h, 2, "analysis.compare", `,"session":"`+session+`","a":0,"b":1`)
		return kind(err)
	}
	if first == second || compare(first) != "analysisNotFound" {
		t.Fatal("la sesión anterior sigue viva")
	}
	// Pedir otra apertura suelta la anterior aunque la nueva falle.
	recording(t, root, "series-1700000000001-1.duckdb", map[string]string{"ready": `["error","locked","x"]`})
	if r := run(t, m, h, "analysis.open", `,"id":"`+ids(t, m, h)[0]+`"`); kind(r.err) != "analysisLocked" || compare(second) != "analysisNotFound" {
		t.Fatal("quedó la sesión anterior", r.err)
	}
	second = run(t, m, h, "analysis.open", `,"id":"`+ids(t, m, h)[1]+`"`).payload.(openReply).Session
	// El cierre puede cancelarse: la sesión abierta sigue ahí.
	if err := m.Closing(h); err != nil || m.session != second {
		t.Fatal("el cierre pendiente soltó la sesión", err)
	}
	for _, bad := range []struct{ method, fields string }{
		{"analysis.status", `,"id":"x"`}, {"analysis.open", ``}, {"analysis.compare", `,"session":"x","a":1`},
		{"analysis.close", `,"session":"x","extra":1`},
	} {
		if _, err := call(t, m, h, 3, bad.method, bad.fields); err == nil || kind(err) == "analysisNotFound" || err == module.ErrLater {
			t.Error(bad, err)
		}
	}
}

func TestReplyTooLarge(t *testing.T) {
	gaps := make([]Range, 100_000)
	if _, err := bounded(1, "analysis.compare", &Compare{Gaps: Gaps{A: gaps, B: []Range{}}}); kind(err) != "analysisTooLarge" {
		t.Fatal(err)
	}
}

func TestStatusRules(t *testing.T) {
	root := t.TempDir()
	alive := func(string) bool { return true }
	project := func(change func(map[string]any)) *RecordingStatus {
		var v map[string]any
		d := json.NewDecoder(strings.NewReader(coreStatusJSON))
		d.UseNumber()
		if err := d.Decode(&v); err != nil {
			t.Fatal(err)
		}
		change(v)
		data, _ := json.Marshal(v)
		os.WriteFile(filepath.Join(root, "recording-status.json"), data, 0o600)
		return readStatus(root, nil, alive)
	}
	item := func(v map[string]any) map[string]any {
		return v["lastPrune"].(map[string]any)["items"].([]any)[0].(map[string]any)
	}
	items := func(n int) func(map[string]any) {
		return func(v map[string]any) {
			p := v["lastPrune"].(map[string]any)
			one := item(v)
			rows := []any{}
			for range n {
				rows = append(rows, one)
			}
			p["items"] = rows
		}
	}
	for name, c := range map[string]struct {
		change func(map[string]any)
		ok     bool
	}{
		"50 podas":           {items(50), true},
		"51 podas":           {items(51), false},
		"campo de más":       {func(v map[string]any) { v["x"] = 1; item(v)["x"] = 1 }, true},
		"sin fichero":        {func(v map[string]any) { v["file"] = nil }, true},
		"motivo de poda":     {func(v map[string]any) { item(v)["reason"] = "otra" }, false},
		"resultado":          {func(v map[string]any) { item(v)["result"] = "ok" }, false},
		"nombre de poda":     {func(v map[string]any) { item(v)["name"] = "C:/x" }, false},
		"tamaño inseguro":    {func(v map[string]any) { item(v)["sizeBytes"] = uint64(1) << 53 }, false},
		"fecha insegura":     {func(v map[string]any) { item(v)["modifiedAtMs"] = -1 }, false},
		"inicio inseguro":    {func(v map[string]any) { v["startedAtMs"] = uint64(1) << 53 }, false},
		"inicio nulo":        {func(v map[string]any) { v["startedAtMs"] = nil }, false},
		"sin máximo":         {func(v map[string]any) { delete(v["limits"].(map[string]any), "maxBytes") }, false},
		"poda insegura":      {func(v map[string]any) { v["lastPrune"].(map[string]any)["atMs"] = uint64(1) << 53 }, false},
		"sin atMs":           {func(v map[string]any) { delete(v["lastPrune"].(map[string]any), "atMs") }, false},
		"sin watermark":      {func(v map[string]any) { delete(v, "durableWatermark") }, false},
		"sin attempted":      {func(v map[string]any) { delete(v, "attempted") }, false},
		"watermark numérico": {func(v map[string]any) { v["durableWatermark"] = 7 }, false},
		"intentos nulos":     {func(v map[string]any) { v["attempted"] = nil }, true},
		"causa numérica":     {func(v map[string]any) { v["cause"] = 1 }, false},
	} {
		if (project(c.change) != nil) != c.ok {
			t.Errorf("%s: ok=%v", name, !c.ok)
		}
	}
	previous := map[string]any{"startedAtMs": 5, "cause": "writerDown"}
	for name, c := range map[string]struct {
		value map[string]any
		ok    bool
	}{
		"exacto":     {previous, true},
		"con extra":  {map[string]any{"startedAtMs": 5, "cause": "writerDown", "x": 1}, false},
		"otra causa": {map[string]any{"startedAtMs": 5, "cause": "otra"}, false},
		"sin fecha":  {map[string]any{"cause": "writerDown"}, false},
		"insegura":   {map[string]any{"startedAtMs": uint64(1) << 53, "cause": "writerDown"}, false},
	} {
		s := project(func(v map[string]any) { v["previous"] = c.value })
		if s == nil || (s.Previous != nil) != c.ok {
			t.Errorf("previous %s: %+v", name, s)
		}
	}
}

// Qué grabación cuenta como en curso según el estado del núcleo.
func TestRecordingFile(t *testing.T) {
	m, _, root := setup(t)
	m.alive = func(string) bool { return true }
	for body, want := range map[string]bool{
		`{"state":"recording","file":"a","cause":null}`:                        true,
		`{"state":"recording","file":"a","cause":7}`:                           true,
		`{"state":"degraded","file":"a","cause":"otra"}`:                       true,
		`{"state":"degraded","file":"a","cause":"writer caído"}`:               false,
		`{"state":"stopped","file":"a","cause":null}`:                          false,
		`{"state":"recording","file":7}`:                                       false,
		`{"state":"recording","file":"a"` + strings.Repeat(" ", 16*1024) + `}`: false,
	} {
		os.WriteFile(filepath.Join(root, "recording-status.json"), []byte(body), 0o600)
		if (m.recordingFile() == "a") != want {
			t.Error(body[:40], !want)
		}
	}
}

// Límites que desde el módulo dan el mismo resultado que otro rechazo.
func TestIsolatedLimits(t *testing.T) {
	_, _, root := setup(t)
	exe, _ := os.Executable()
	deadline := time.Now().Add(helperTimeout)
	open := func(change map[string]string) (*Reader, Summary) {
		r, err := Open(t.Context(), exe, recording(t, root, recordingName1, change), deadline)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(r.Close)
		s, err := r.Summaries(deadline)
		if err != nil {
			t.Fatal(err)
		}
		return r, s
	}
	r, _ := open(map[string]string{"lap-times": lapTimes(4097, page(0, 256))})
	if _, err := r.LapTimes(1, 1, deadline); code(err) != Limit {
		t.Error("4097 vueltas:", err)
	}
	var chunks []string
	for i := range 17 {
		chunks = append(chunks, chunkJSON(i+2, 1))
	}
	r, s := open(map[string]string{"ready": `["ready",18,true,18]`, "status": `["status",18,true,18]`,
		"plot-page": `["plot-page","series-plot.v1",[` + strings.Join(chunks, ",") + `]]`})
	if _, err := r.samples(s.Laps[1], deadline, func() *module.Error { return nil }); err == nil || err.Kind != "analysisUnreadable" {
		t.Error("17 bloques:", err)
	}
	_, s = open(map[string]string{"ready": `["ready",2,false,2]`, "status": `["status",2,false,2]`})
	if s.Complete() {
		t.Error("sin final confirmado no está completa")
	}
	l := lap()
	full, one := make([]*Sample, MaxSamples+1), []*Sample{sample(0, 0)}
	for i := range full {
		full[i] = one[0]
	}
	for _, pair := range [][2][]*Sample{{full, one}, {one, full}} {
		if _, err := project(&l, &l, pair[0], pair[1]); err != errTooLarge {
			t.Error("tope de fotos:", err)
		}
	}
}

// La caché de inspección se descarta cuando el archivo cambia.
func TestInspectCacheStamp(t *testing.T) {
	m, h, root := setup(t)
	recording(t, root, recordingName1, nil)
	id := ids(t, m, h)[0]
	state := func() string {
		return run(t, m, h, "analysis.inspect", `,"id":"`+id+`"`).payload.(inspectReply).State
	}
	if state() != "complete" {
		t.Fatal("primera lectura")
	}
	recording(t, root, recordingName1, map[string]string{"ready": `["error","algo","x"]`})
	if got := state(); got != "unreadable" {
		t.Fatal(got)
	}
}
