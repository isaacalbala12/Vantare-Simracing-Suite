package analysis

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const coreStatusJSON = `{"schema":"vantare.recording-status.v1","state":"recording","cause":null,
"file":"series-1700000000000-42.duckdb","startedAtMs":1700000000000,"durableWatermark":"18446744073709551615",
"attempted":"7","limits":{"maxRecordings":20,"maxBytes":1000},"lastPrune":{"atMs":5,"items":[
{"name":"series-1-2.duckdb","sizeBytes":3,"modifiedAtMs":4,"reason":"cuota de nº","result":"omitida en uso"}]}}`

func TestProjectStatus(t *testing.T) {
	root := t.TempDir()
	paths := map[string]string{"row": filepath.Join(root, "series-1700000000000-42.duckdb")}
	alive := func(string) bool { return true }
	run := func(change func(map[string]any), alive func(string) bool) *RecordingStatus {
		var v map[string]any
		d := json.NewDecoder(strings.NewReader(coreStatusJSON))
		d.UseNumber()
		if err := d.Decode(&v); err != nil {
			t.Fatal(err)
		}
		change(v)
		data, _ := json.Marshal(v)
		return projectStatus(data, root, paths, alive)
	}
	s := run(func(map[string]any) {}, alive)
	if s == nil || s.State != "recording" || s.Cause != nil || *s.RowID != "row" || *s.DurableWatermark != "18446744073709551615" ||
		s.LastPrune.Items[0].Reason != "count" || s.LastPrune.Items[0].Result != "skippedInUse" || s.Previous != nil {
		t.Fatalf("%+v", s)
	}
	for name, change := range map[string]func(map[string]any){
		"esquema":    func(v map[string]any) { v["schema"] = "v2" },
		"estado":     func(v map[string]any) { v["state"] = "paused" },
		"ruta":       func(v map[string]any) { v["file"] = `..\series-1-2.duckdb` },
		"sin file":   func(v map[string]any) { delete(v, "file") },
		"sin cause":  func(v map[string]any) { delete(v, "cause") },
		"decimal":    func(v map[string]any) { v["attempted"] = "007" },
		"sin prune":  func(v map[string]any) { delete(v, "lastPrune") },
		"sin límite": func(v map[string]any) { v["limits"] = map[string]any{} },
	} {
		if run(change, alive) != nil {
			t.Errorf("%s: se aceptó", name)
		}
	}
	// Causas del núcleo y núcleo muerto.
	for name, c := range map[string]struct {
		state, cause string
		alive        bool
		wantState    string
		wantCause    string
	}{
		"caído":             {"degraded", "writer caído", true, "degraded", "writerDown"},
		"desconocida":       {"degraded", "otra", true, "degraded", "unknown"},
		"inválido del core": {"stopped", "directorio inválido", true, "stopped", "unknown"},
		"core muerto":       {"recording", "", false, "stopped", ""},
		"degradado muerto":  {"degraded", "poda incompleta", false, "stopped", ""},
		"parada muerta":     {"stopped", "finish vencido", false, "stopped", "finishTimeout"},
	} {
		s := run(func(v map[string]any) {
			v["state"] = c.state
			if c.cause != "" {
				v["cause"] = c.cause
			}
		}, func(string) bool { return c.alive })
		got := ""
		if s != nil && s.Cause != nil {
			got = *s.Cause
		}
		if s == nil || s.State != c.wantState || got != c.wantCause {
			t.Errorf("%s: %+v %q", name, s, got)
		}
	}
}

func TestReadStatusFile(t *testing.T) {
	root := filepath.Join(t.TempDir(), "recordings")
	alive := func(string) bool { return true }
	if readStatus(root, nil, alive) != nil {
		t.Fatal("sin carpeta no hay estado")
	}
	if err := os.WriteFile(root, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if s := readStatus(root, nil, alive); s == nil || *s.Cause != "invalidDirectory" || s.State != "stopped" {
		t.Fatalf("%+v", s)
	}
	root = t.TempDir()
	for name, content := range map[string]string{"roto": "{", "grande": coreStatusJSON + string(make([]byte, statusLimit))} {
		os.WriteFile(filepath.Join(root, "recording-status.json"), []byte(content), 0o600)
		if readStatus(root, nil, alive) != nil {
			t.Error(name)
		}
	}
	os.WriteFile(filepath.Join(root, "recording-status.json"), []byte(coreStatusJSON), 0o600)
	if readStatus(root, nil, alive) == nil {
		t.Fatal("válido")
	}
}

func TestNamesAndOwners(t *testing.T) {
	for name, ok := range map[string]bool{
		"series-1-2.duckdb": true, "series-1-2.duckdb.creating-3-4": true, "series-1.duckdb": false,
		"series-a-2.duckdb": false, "x/series-1-2.duckdb": false, "series-1-2.duckdb.creating-3": false,
	} {
		if recordingName(name) != ok {
			t.Error(name)
		}
	}
	now := uint64(time.Now().UnixMilli())
	for name, want := range map[string]uint64{
		"series-1700000000000-1.duckdb": 1700000000000, "series-1700000000000000000-1.duckdb": 1700000000000,
		"series-0-1.duckdb": 0, "series-99999999999999999999999-1.duckdb": 0, "series-9999999999999-1.duckdb": 0, "x.duckdb": 0,
	} {
		if ms, ok := recordingEpochMs(name, now); ok != (want != 0) || ok && ms != want {
			t.Error(name, ms, ok)
		}
	}
	const since1601 = 11_644_473_600_000
	if !bornInTime((since1601+60_000+5)*10_000, 5) || bornInTime((since1601+60_001+5)*10_000, 5) {
		t.Error("margen de nacimiento")
	}
	self := uint32(os.Getpid())
	image, _ := os.Executable()
	if !processOwns(self, now, filepath.Base(image)) || processOwns(self, now, "otro.exe") || processOwns(self, 1, filepath.Base(image)) {
		t.Error("propietario")
	}
	if !coreAlive("sin-epoca.duckdb") {
		t.Error("la duda cuenta como vivo")
	}
}
