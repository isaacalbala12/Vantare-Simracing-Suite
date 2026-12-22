package ipc

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"vantare/core/internal/domain"
)

var rustNative = filepath.Join("..", "..", "..", "native")

func verifySaved(t *testing.T, data []byte, label string) {
	t.Helper()
	var header struct{ Version uint32 }
	if err := json.Unmarshal(data, &header); err != nil {
		t.Fatalf("%s: %v", label, err)
	}
	s, err := SnapshotFromSavedJSON(data)
	if err != nil {
		t.Fatalf("%s: %v", label, err)
	}
	out, err := SnapshotToJSON(&s)
	if err != nil {
		t.Fatalf("%s: %v", label, err)
	}
	again, err := SnapshotFromJSON(out)
	if err != nil || !reflect.DeepEqual(s, again) {
		t.Fatalf("%s: ida y vuelta distinta: %v", label, err)
	}
	if header.Version == DTOVersion && !bytes.Equal(data, out) {
		t.Fatalf("%s: diferencia de bytes en %d", label, firstMismatch(data, out))
	}
	if header.Version != DTOVersion {
		var want, got map[string]any
		decode := func(b []byte, dst *map[string]any) {
			decoder := json.NewDecoder(bytes.NewReader(b))
			decoder.UseNumber()
			if err := decoder.Decode(dst); err != nil {
				t.Fatal(err)
			}
		}
		decode(data, &want)
		decode(out, &got)
		want["version"] = json.Number("11")
		state := want["state"].(map[string]any)
		if _, ok := state["driving_situation"]; !ok {
			state["driving_situation"] = "unknown"
		}
		session := state["session"].(map[string]any)
		for _, field := range []string{"started_at_s", "finished_at_s", "scheduled_end_s", "start_phase", "distance_to_start_line_m", "next_kind", "next_starts_at_s"} {
			session[field] = "unavailable"
		}
		if player, ok := state["player"].(map[string]any); ok {
			omitRustDefaults(player, "fuel_history")
		}
		if cars, ok := state["cars"].([]any); ok {
			for _, item := range cars {
				if car, ok := item.(map[string]any); ok {
					omitRustDefaults(car, "number", "vehicle", "driver_id", "driver_name", "class", "last_sectors_s", "current_sectors_s", "best_sectors_s")
				}
			}
		}
		if diff := diffJSON("", want, got); diff != "" {
			t.Fatalf("%s: diferencias tras migrar: %s", label, diff)
		}
	}
}
func omitRustDefaults(fields map[string]any, names ...string) {
	for _, field := range names {
		switch value := fields[field].(type) {
		case nil:
			delete(fields, field)
		case string:
			if value == "" {
				delete(fields, field)
			}
		case json.Number:
			if value == "0" {
				delete(fields, field)
			}
		case []any:
			if len(value) == 0 {
				delete(fields, field)
			}
		}
	}
}
func diffJSON(path string, a, b any) string {
	if reflect.DeepEqual(a, b) {
		return ""
	}
	switch x := a.(type) {
	case json.Number:
		if y, ok := b.(json.Number); ok {
			value, okA := new(big.Rat).SetString(string(x))
			other, okB := new(big.Rat).SetString(string(y))
			if okA && okB && value.Cmp(other) == 0 {
				return ""
			}
		}
	case map[string]any:
		if y, ok := b.(map[string]any); ok {
			for k, v := range x {
				if d := diffJSON(path+"."+k, v, y[k]); d != "" {
					return d
				}
			}
			for k, v := range y {
				if _, ok := x[k]; !ok {
					return fmt.Sprintf("%s.%s: ausente -> %v", path, k, v)
				}
			}
			return ""
		}
	case []any:
		if y, ok := b.([]any); ok && len(x) == len(y) {
			for i, v := range x {
				if d := diffJSON(fmt.Sprintf("%s[%d]", path, i), v, y[i]); d != "" {
					return d
				}
			}
			return ""
		}
	}
	return fmt.Sprintf("%s: %v -> %v", path, a, b)
}
func firstMismatch(a, b []byte) int {
	for i := range min(len(a), len(b)) {
		if a[i] != b[i] {
			return i
		}
	}
	return min(len(a), len(b))
}

func TestRustSnapshots(t *testing.T) {
	for _, name := range []string{"lmu", "lmu47"} {
		t.Run(name, func(t *testing.T) {
			file, err := os.Open(filepath.Join(rustNative, "runtime", "tests", "golden", name+".jsonl.gz"))
			if err != nil {
				t.Fatal(err)
			}
			defer file.Close()
			reader, err := gzip.NewReader(file)
			if err != nil {
				t.Fatal(err)
			}
			defer reader.Close()
			scanner := bufio.NewScanner(reader)
			scanner.Buffer(make([]byte, 64<<10), MaxMessage)
			count := 0
			for scanner.Scan() {
				count++
				verifySaved(t, scanner.Bytes(), fmt.Sprintf("%s:%d", name, count))
			}
			if err := scanner.Err(); err != nil {
				t.Fatal(err)
			}
			if count == 0 {
				t.Fatal("captura vacía")
			}
			t.Logf("%d fotos", count)
		})
	}
	paths, err := filepath.Glob(filepath.Join(rustNative, "ipc", "tests", "fixtures", "*.snapshot.json"))
	if err != nil || len(paths) == 0 {
		t.Fatalf("fixtures: %v", err)
	}
	for _, path := range paths {
		t.Run(filepath.Base(path), func(t *testing.T) {
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			verifySaved(t, data, path)
			if _, err := SnapshotFromJSON(data); err == nil {
				t.Fatal("el lector live aceptó una versión histórica")
			}
		})
	}
	fixture := filepath.Join(rustNative, "ui", "fixtures", "lmu47.snapshot.json")
	t.Run("current", func(t *testing.T) {
		data, err := os.ReadFile(fixture)
		if err != nil {
			t.Fatal(err)
		}
		s, err := SnapshotFromJSON(data)
		if err != nil {
			t.Fatal(err)
		}
		out, _ := SnapshotToJSON(&s)
		again, err := SnapshotFromJSON(out)
		if err != nil || !reflect.DeepEqual(s, again) {
			t.Fatalf("escena v11: %v", err)
		}
	})
}

func TestPhotoFraming(t *testing.T) {
	var b bytes.Buffer
	msg := Message{Hello: &HelloMessage{MinVersion: 11, MaxVersion: 11}}
	if err := WriteMessage(&b, msg); err != nil {
		t.Fatal(err)
	}
	want := []byte("{\"hello\":{\"min_version\":11,\"max_version\":11,\"cursor\":null}}")
	if got := b.Bytes(); int(binary.LittleEndian.Uint32(got)) != len(want) || !bytes.Equal(got[4:], want) {
		t.Fatalf("marco: %q", got)
	}
	read, err := ReadMessage(&b)
	if err != nil || !reflect.DeepEqual(msg, read) {
		t.Fatalf("lectura: %+v %v", read, err)
	}
	if _, err = ReadMessage(&b); err != io.EOF {
		t.Fatalf("EOF: %v", err)
	}
	var huge [4]byte
	binary.LittleEndian.PutUint32(huge[:], MaxMessage+1)
	var large TooLargeError
	if _, err = ReadMessage(bytes.NewReader(huge[:])); !errors.As(err, &large) {
		t.Fatalf("límite: %v", err)
	}
}
func TestRecordingEventTolerance(t *testing.T) {
	base := domain.DefaultSnapshot()
	dto := SnapshotToDTO(&base, All())
	var frame []byte
	var out bytes.Buffer
	if err := WriteBuffered(&out, Message{DemandSnapshot: &DemandSnapshotMessage{Snapshot: dto, Requested: All(), Delivered: All()}}, &frame); err != nil {
		t.Fatal(err)
	}
	body := frame[4 : len(frame)-2]
	for _, test := range []struct {
		name, tail     string
		fail, accepted bool
	}{
		{"known", ",\"recordingEvent\":{\"startedAtMs\":7,\"state\":\"notStarted\",\"future\":true}", false, true},
		{"future", ",\"recordingEvent\":{\"startedAtMs\":7,\"state\":\"recovered\"}", false, false},
		{"missing", ",\"recordingEvent\":{\"state\":\"stopped\"}", false, false},
		{"duplicate", ",\"recordingEvent\":null,\"recordingEvent\":null", true, false},
		{"range", ",\"recordingEvent\":{\"startedAtMs\":1e400,\"state\":\"stopped\"}", true, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			data := append(bytes.Clone(body), test.tail+"}}"...)
			var value Message
			err := json.Unmarshal(data, &value)
			if (err != nil) != test.fail {
				t.Fatalf("resultado: %v", err)
			}
			if err == nil && (value.DemandSnapshot.RecordingEvent != nil) != test.accepted {
				t.Fatalf("aviso: %+v", value.DemandSnapshot.RecordingEvent)
			}
		})
	}
}
func BenchmarkEncode47(b *testing.B) {
	file, err := os.Open(filepath.Join(rustNative, "runtime", "tests", "golden", "lmu47.jsonl.gz"))
	if err != nil {
		b.Fatal(err)
	}
	defer file.Close()
	reader, err := gzip.NewReader(file)
	if err != nil {
		b.Fatal(err)
	}
	defer reader.Close()
	data, err := bufio.NewReader(reader).ReadBytes('\n')
	if err != nil {
		b.Fatal(err)
	}
	s, err := SnapshotFromSavedJSON(data)
	if err != nil {
		b.Fatal(err)
	}
	if len(s.State.Cars) != 47 {
		b.Fatalf("coches: %d", len(s.State.Cars))
	}
	b.Run("SnapshotToJSON", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if _, err := SnapshotToJSON(&s); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("ReusableFrame", func(b *testing.B) {
		frame := make([]byte, 0, MaxMessage)
		b.ReportAllocs()
		for b.Loop() {
			dto := SnapshotToDTO(&s, All())
			if err := WriteBuffered(io.Discard, Message{Snapshot: &dto}, &frame); err != nil {
				b.Fatal(err)
			}
		}
	})
}
