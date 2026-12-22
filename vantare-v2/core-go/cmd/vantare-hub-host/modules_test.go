//go:build windows

package main

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"testing"

	"vantare/core/internal/hubhost"
	"vantare/core/internal/hubhost/module"
)

// Módulos que aún no se registran; la prueba falla en cuanto sobren de aquí.
var pending = map[string]bool{"launcher_resident": true}

// Cada método y tema del corpus tiene exactamente un módulo registrado.
func TestEveryCorpusRequestHasOneModule(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("VANTARE_NATIVE_DATA_ROOT", dir)
	env := module.Env{DataDir: dir, Layout: filepath.Join(dir, "layout.json"), Launcher: filepath.Join(dir, "launcher.json"),
		Engineer: filepath.Join(dir, "engineer.json"), Recordings: filepath.Join(dir, "recordings")}
	a, err := assemble(hubhost.Args{Pipe: "vantare-test-" + filepath.Base(dir), Env: env}, dir, "development", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Core.Close()
	// NewSession rechaza dos módulos con el mismo método, tema o mensaje.
	session, err := hubhost.NewSession(hubhost.Options{Core: a.Core, Out: io.Discard, Modules: a.Modules})
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	methods, topics := map[string]bool{}, map[string]bool{}
	for _, m := range a.Modules {
		for _, method := range m.Methods() {
			methods[method] = true
		}
		for _, topic := range m.Topics() {
			topics[topic] = true
		}
	}
	corpus, err := filepath.Glob("../../../hub-web/src/contract/generated/corpus/*.json")
	if err != nil || len(corpus) == 0 {
		t.Fatal("corpus", err)
	}
	for _, path := range corpus {
		name := filepath.Base(path[:len(path)-len(".json")])
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var file struct {
			UI []struct {
				Kind, Topic string
				Request     struct{ Method string }
			}
		}
		if err := json.Unmarshal(data, &file); err != nil {
			t.Fatal(name, err)
		}
		for _, message := range file.UI {
			known, what := true, ""
			switch message.Kind {
			case "request":
				what, known = message.Request.Method, methods[message.Request.Method]
			case "subscribe":
				what, known = message.Topic, topics[message.Topic]
			default:
				continue
			}
			if !known && !pending[name] {
				t.Errorf("%s: %s sin módulo", name, what)
			}
			if known && pending[name] {
				t.Errorf("%s: %s ya tiene módulo; quítalo de pending", name, what)
			}
		}
	}
}
