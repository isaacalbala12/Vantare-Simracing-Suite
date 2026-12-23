//go:build windows

package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"vantare/core/internal/hubhost"
	"vantare/core/internal/hubhost/module"
)

// Todo mensaje de la interfaz que hay en el corpus entra en los módulos reales:
// ninguno puede cerrar la sesión, y cada petición acaba contestada o en manos
// de quien la contestará. El núcleo es de mentira y rechaza pedir nada fuera.
func TestTheWholeCorpusGoesThroughTheRealModules(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"VANTARE_NATIVE_DATA_ROOT", "LOCALAPPDATA", "APPDATA"} {
		t.Setenv(name, dir)
	}
	env := module.Env{DataDir: dir, Layout: filepath.Join(dir, "layout.json"), Launcher: filepath.Join(dir, "launcher.json"),
		Engineer: filepath.Join(dir, "engineer.json"), Recordings: filepath.Join(dir, "recordings")}
	a, err := assemble(hubhost.Args{Pipe: "vantare-test-" + filepath.Base(dir), Env: env}, dir, "development", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Core.Close()
	var out bytes.Buffer
	session, err := hubhost.NewSession(hubhost.Options{Core: signedIn{}, Out: &out, Modules: a.Modules})
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	open := func() bool { return false }
	receive := func(message []byte) {
		t.Helper()
		if _, err := session.Receive(message); err != nil {
			t.Fatalf("%s: %v", message, err)
		}
		if _, err := session.Tick(time.Now(), open); err != nil {
			t.Fatalf("%s: tick: %v", message, err)
		}
	}
	receive([]byte(`{"kind":"hello","version":74}`))

	paths, err := filepath.Glob("../../../hub-web/src/contract/generated/corpus/*.json")
	if err != nil || len(paths) == 0 {
		t.Fatal("corpus", err)
	}
	sent := 0
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var file struct{ UI []json.RawMessage }
		if err := json.Unmarshal(data, &file); err != nil {
			t.Fatal(path, err)
		}
		for i, message := range file.UI {
			var head struct {
				Kind    string
				Request struct{ Method string }
			}
			if err := json.Unmarshal(message, &head); err != nil {
				t.Fatal(path, err)
			}
			// El saludo ya está; la X y sus respuestas van aparte.
			if head.Kind == "hello" || head.Kind == "closeAnswer" || head.Request.Method == "window.close" {
				continue
			}
			// Cada petición con un id propio.
			var fields map[string]any
			if err := json.Unmarshal(message, &fields); err != nil {
				t.Fatal(err)
			}
			if head.Kind == "request" {
				fields["id"] = 1000*(sent+1) + i
				if message, err = json.Marshal(fields); err != nil {
					t.Fatal(err)
				}
			}
			out.Reset()
			receive(message)
			sent++
		}
	}
	if sent < 200 {
		t.Fatal("corpus sent", sent)
	}
	// Con un cierre pendiente no se abre nada nuevo.
	ask := func(message string) string {
		t.Helper()
		out.Reset()
		receive([]byte(message))
		var reply strings.Builder
		for raw := out.Bytes(); len(raw) >= 4; {
			n := binary.LittleEndian.Uint32(raw)
			reply.Write(raw[4 : 4+n])
			raw = raw[4+n:]
		}
		return reply.String()
	}
	if got := ask(`{"kind":"request","id":1,"request":{"method":"strategy.open"}}`); !strings.Contains(got, `"kind":"response","id":1`) {
		t.Fatal("strategy does not open", got)
	}
	ask(`{"kind":"request","id":2,"request":{"method":"window.close"}}`)
	if got := ask(`{"kind":"request","id":3,"request":{"method":"strategy.open"}}`); !strings.Contains(got, `"id":3,"error":{"kind":"denied"}`) {
		t.Error("strategy opened while closing", got)
	}
}
