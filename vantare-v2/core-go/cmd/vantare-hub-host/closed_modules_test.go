//go:build windows

package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"vantare/core/internal/hubhost"
	"vantare/core/internal/hubhost/module"
)

// withAccess es un núcleo de mentira con los derechos que se le digan.
type withAccess struct {
	signedIn
	access module.AccessView
}

func (c withAccess) Status(now time.Time) module.CoreStatus {
	status := c.signedIn.Status(now)
	status.Access = c.access
	return status
}

// Una interfaz trucada que pida igual no abre nada: cada llamada a un módulo
// cerrado se niega aquí, venga de un plan sin él, de una cuenta sin verificar o
// de una bloqueada.
func TestClosedModulesAnswerNothing(t *testing.T) {
	requests := map[string][]map[string]any{}
	for _, name := range []string{"analysis", "calendar", "engineer", "strategy"} {
		paths, err := filepath.Glob("../../../hub-web/src/contract/generated/corpus/*.json")
		if err != nil {
			t.Fatal(err)
		}
		for _, path := range paths {
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			var file struct{ UI []map[string]any }
			if err := json.Unmarshal(data, &file); err != nil {
				t.Fatal(err)
			}
			for _, message := range file.UI {
				request, _ := message["request"].(map[string]any)
				if method, _ := request["method"].(string); strings.HasPrefix(method, name+".") {
					requests[name] = append(requests[name], message)
				}
			}
		}
		if len(requests[name]) == 0 {
			t.Fatal("corpus sin", name)
		}
	}
	every := module.AccessView{Verified: true, Tester: true, Calendar: true, Engineer: true, Strategy: true, Analysis: true}
	blocked, unverified := every, every
	blocked.Blocked, unverified.Verified = true, false
	for name, access := range map[string]module.AccessView{
		"ninguno": {Verified: true}, "bloqueada": blocked, "sin verificar": unverified,
	} {
		t.Run(name, func(t *testing.T) {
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
			session, err := hubhost.NewSession(hubhost.Options{Core: withAccess{access: access}, Out: &out, Modules: a.Modules})
			if err != nil {
				t.Fatal(err)
			}
			defer session.Close()
			if _, err := session.Receive([]byte(`{"kind":"hello","version":74}`)); err != nil {
				t.Fatal(err)
			}
			id := 0
			for _, messages := range requests {
				for _, message := range messages {
					id++
					message["id"] = id
					data, err := json.Marshal(message)
					if err != nil {
						t.Fatal(err)
					}
					out.Reset()
					if _, err := session.Receive(data); err != nil {
						t.Fatalf("%s: %v", data, err)
					}
					if !denied(out.Bytes(), id) {
						t.Errorf("%s: %s", data, out.Bytes())
					}
				}
			}
		})
	}
}

func denied(raw []byte, id int) bool {
	for reader := bytes.NewReader(raw); ; {
		var size uint32
		if binary.Read(reader, binary.LittleEndian, &size) != nil {
			return false
		}
		data := make([]byte, size)
		if _, err := io.ReadFull(reader, data); err != nil {
			return false
		}
		var reply struct {
			Kind  string
			ID    int
			Error struct{ Kind string }
		}
		if json.Unmarshal(data, &reply) == nil && reply.Kind == "failure" && reply.ID == id && reply.Error.Kind == "denied" {
			return true
		}
	}
}
