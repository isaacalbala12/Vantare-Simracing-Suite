//go:build windows

package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"vantare/core/internal/hubhost"
	"vantare/core/internal/hubhost/studio"
	"vantare/core/internal/ipc"
	"vantare/core/internal/ipc/pipe"
)

const (
	generationID = "0123456789abcdef0123456789abcdef"
	bootToken    = "fedcba9876543210fedcba9876543210"
)

// El binario de pruebas hace también de Electron y de núcleo: así ocupa su sitio
// dentro de una instalación de mentira.
func TestMain(m *testing.M) {
	switch {
	case os.Getenv("VANTARE_HUB_PIPE") != "":
		os.Exit(fakeUI())
	case strings.EqualFold(filepath.Base(os.Args[0]), coreImage):
		os.Exit(fakeCore(os.Args[1]))
	}
	os.Exit(m.Run())
}

// fakeCore sirve derechos y cuenta vigentes hasta que lo maten.
func fakeCore(photo string) int {
	stop, err := pipe.NewEvent()
	if err != nil {
		return 2
	}
	listener, err := pipe.NewListener(ipc.PipeName(photo), stop, 5*time.Second)
	if err != nil {
		return 3
	}
	for {
		conn, err := listener.Instance()
		if err != nil {
			return 4
		}
		if err := conn.Accept(); err != nil {
			return 5
		}
		go func() {
			defer conn.Close()
			request, err := ipc.ControlRead[ipc.ControlRequest](conn)
			if err != nil {
				return
			}
			policy := ipc.Policy{Version: ipc.ControlVersion, Epoch: 1, Revision: 1, CheckedAtMs: ipc.NowMS(),
				State: ipc.AccessState{Kind: ipc.AccessStateActive}, Catalog: ipc.CatalogAccessPro,
				Tester: true, Calendar: true, Engineer: true, Strategy: true, Analysis: true}
			if request.Command.Command == ipc.ControlCommandReadAccountSession {
				_ = ipc.ControlWrite(conn, ipc.AccountControlResponse{Version: ipc.ControlVersion, Sequence: 1,
					Observation: &ipc.AccountObservation{Generation: qaAccount, Policy: policy, Person: "qa-person"}})
			} else {
				_ = ipc.ControlWrite(conn, ipc.ControlResponse{Version: ipc.ControlVersion, Sequence: 1, Policy: policy})
			}
			_, _ = conn.Read(make([]byte, 1)) // hasta que el cliente cuelgue
		}()
	}
}

type step struct {
	Method  string          `json:"method"`
	Request json.RawMessage `json:"request"`
}

type answer struct {
	Method string          `json:"method"`
	Body   json.RawMessage `json:"body"`
}

// fakeUI habla como el proceso principal de Electron: credencial, saludo, las
// órdenes del guion y el cierre de la ventana.
func fakeUI() int {
	data := os.Getenv("VANTARE_HUB_DATA_DIR")
	raw, err := os.ReadFile(filepath.Join(data, "script.json"))
	var script []step
	if err != nil || json.Unmarshal(raw, &script) != nil {
		return 10
	}
	stop, err := pipe.NewEvent()
	if err != nil {
		return 11
	}
	conn, err := pipe.Connect(os.Getenv("VANTARE_HUB_PIPE"), stop, 20*time.Second)
	if err != nil {
		return 12
	}
	reader := &hubhost.Reader{}
	send := func(message string) {
		if err := hubhost.WriteFrame(conn, []byte(message)); err != nil {
			os.Exit(13)
		}
	}
	// until devuelve el primer mensaje que cumple; los eventos se saltan.
	until := func(match func(kind string, id uint32) bool) []byte {
		for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); {
			message, err := reader.Next(conn)
			if err != nil {
				os.Exit(14)
			}
			var head struct {
				Kind string
				ID   uint32
			}
			if message != nil && json.Unmarshal(message, &head) == nil && match(head.Kind, head.ID) {
				return append([]byte(nil), message...)
			}
		}
		os.Exit(15)
		return nil
	}
	kind := func(want string) func(string, uint32) bool {
		return func(got string, _ uint32) bool { return got == want }
	}
	send(`{"kind":"authenticate","token":"` + os.Getenv("VANTARE_HUB_TOKEN") + `"}`)
	answers := []answer{{"hello", until(kind("hello"))}}
	send(`{"kind":"hello","version":74}`)
	send(`{"kind":"ready"}`)
	// Los derechos llegan del núcleo en el primer cuarto de segundo.
	time.Sleep(time.Second)
	revision, event, variant := "", "", ""
	for i, s := range script {
		id := uint32(i + 1)
		// "cut": el guion ha llegado donde quería la prueba; lo demás es esperar a
		// que maten el puente.
		if s.Method == "cut" {
			out, err := json.Marshal(answers)
			if err != nil || os.WriteFile(filepath.Join(data, "answers.json"), out, 0o600) != nil ||
				os.WriteFile(filepath.Join(data, "cut"), nil, 0o600) != nil {
				return 16
			}
			time.Sleep(time.Minute)
			return 17
		}
		// "pause": hasta que el borrador en disco lleve ese texto.
		if s.Method == "pause" {
			var text string
			if json.Unmarshal(s.Request, &text) != nil || !draftHolds(data, text, 30*time.Second) {
				return 18
			}
			continue
		}
		request := strings.NewReplacer("$REVISION", revision, "$EVENT", event, "$VARIANT", variant).Replace(string(s.Request))
		send(fmt.Sprintf(`{"kind":"request","id":%d,"request":%s}`, id, request))
		body := until(func(kind string, got uint32) bool { return got == id && (kind == "response" || kind == "failure") })
		var reply struct {
			Result struct {
				Value struct{ Revision, ActiveEventID, ActiveStrategyID string }
			}
		}
		if (strings.HasPrefix(s.Method, "studio.") || strings.HasPrefix(s.Method, "strategy.")) && json.Unmarshal(body, &reply) == nil {
			value := reply.Result.Value
			revision, event, variant = value.Revision, value.ActiveEventID, value.ActiveStrategyID
		}
		answers = append(answers, answer{s.Method, body})
	}
	send(`{"kind":"request","id":999,"request":{"method":"window.close"}}`)
	until(kind("closeRequested"))
	out, err := json.Marshal(answers)
	if err != nil || os.WriteFile(filepath.Join(data, "answers.json"), out, 0o600) != nil {
		return 16
	}
	send(`{"kind":"closeAnswer","allow":true}`)
	time.Sleep(100 * time.Millisecond)
	return 0
}

// corpusRequest es la petición del corpus para un método.
func corpusRequest(t *testing.T, method string) step {
	t.Helper()
	paths, err := filepath.Glob("../../../hub-web/src/contract/generated/corpus/*.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var file struct {
			UI []struct{ Request json.RawMessage }
		}
		if err := json.Unmarshal(data, &file); err != nil {
			t.Fatal(err)
		}
		for _, message := range file.UI {
			var head struct{ Method string }
			if json.Unmarshal(message.Request, &head) == nil && head.Method == method {
				return step{method, message.Request}
			}
		}
	}
	t.Fatal("not in the corpus", method)
	return step{}
}

// installation crea <raíz>/generations/<id> con su manifiesto y su estado.
func installation(t *testing.T) (root, generation string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	generation = filepath.Join(root, "generations", generationID)
	var files []map[string]any
	write := func(name string, content []byte) string {
		path := filepath.Join(generation, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, content, 0o755); err != nil {
			t.Fatal(err)
		}
		sum := fmt.Sprintf("%x", sha256.Sum256(content))
		files = append(files, map[string]any{"path": name, "size": len(content), "sha256": sum})
		return sum
	}
	executable := func(name, source string) {
		file, err := os.Open(source)
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		content, err := io.ReadAll(file)
		if err != nil {
			t.Fatal(err)
		}
		sum := write(name, content)
		write(name+".sha256", fmt.Appendf(nil, "%s  %s\n", sum, filepath.Base(name)))
	}
	built := filepath.Join(t.TempDir(), "vantare-hub.exe")
	build := exec.Command("go", "build", "-o", built, ".")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	executable("bin/vantare-hub.exe", built)
	executable("bin/"+coreImage, self)
	executable("hub-ui/vantare-hub-ui.exe", self)
	write("hub-ui/resources/app.asar", []byte("inert"))
	if err := os.MkdirAll(filepath.Join(generation, "data"), 0o755); err != nil {
		t.Fatal(err)
	}
	manifest, _ := json.Marshal(map[string]any{"schema": 1, "product": "vantare-native", "candidate": true,
		"architecture": "windows-x64", "version": "1.2.3", "channel": "beta", "data_schema": "opaque-v1",
		"source_sha": strings.Repeat("a", 40), "source_dirty": false, "build_profile": "Release", "files": files})
	state, _ := json.Marshal(map[string]any{"schema": 1, "product": "vantare-native", "channel": "beta",
		"active": map[string]any{"generation": generationID, "manifest_sha256": fmt.Sprintf("%x", sha256.Sum256(manifest))}, "previous": nil})
	for path, content := range map[string][]byte{filepath.Join(generation, "manifest.json"): manifest, filepath.Join(root, "state.json"): state} {
		if err := os.WriteFile(path, content, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return root, generation
}

// El ejecutable, instalado y arrancado como lo arranca la sesión, saluda,
// contesta a cada módulo con las peticiones del corpus, guarda un cambio del
// estudio con el escritor real y se cierra. Sin ventanas y sin datos del equipo.
func TestTheInstalledHostServesEveryModule(t *testing.T) {
	if testing.Short() {
		t.Skip("compila el ejecutable")
	}
	root, generation := installation(t)
	data := filepath.Join(generation, "data")
	hub := filepath.Join(data, "VantareNative", "hub")
	layout := filepath.Join(data, "Vantare", "native", "layout.json")
	standings, ok := studio.Defaults(studio.Standings)
	if !ok {
		t.Fatal("defaults")
	}
	var settings any
	if err := json.Unmarshal(standings.Settings, &settings); err != nil {
		t.Fatal(err)
	}
	design, _ := json.Marshal(map[string]any{"version": 2, "instances": []any{map[string]any{
		"id": "widget-1", "x": 10, "y": 20, "visible": true, "opacity": 1.0, "settings": settings}}})
	var script []step
	for _, method := range []string{"core.get", "settings.get", "account.get", "analysis.status", "calendar.load",
		"diagnostics.get", "home.get", "launcher.get", "launcher.resident.get", "mail.get", "notifications.test",
		"onboarding.get", "pilot.load", "privacy.get", "report.localPrepare", "roadmap.cached", "shortcuts.get",
		"strategy.view", "testing.refresh", "triage.prepare", "updates.get", "window.minimize", "workshop.catalog",
		"preview.render", "studio.get"} {
		script = append(script, corpusRequest(t, method))
	}
	script = append(script,
		step{"studio.visibility", json.RawMessage(`{"method":"studio.visibility","id":"widget-1","visible":false,"baseRevision":"$REVISION"}`)},
		step{"studio.get", json.RawMessage(`{"method":"studio.get"}`)})
	encoded, err := json.Marshal(script)
	if err != nil {
		t.Fatal(err)
	}
	for path, content := range map[string][]byte{filepath.Join(hub, "script.json"): encoded, layout: design} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, content, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	photo := "vantare-e2e-" + fmt.Sprint(os.Getpid())
	core := exec.Command(filepath.Join(generation, "bin", coreImage), photo)
	if err := core.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = core.Process.Kill(); _ = core.Wait() }()

	host := exec.Command(filepath.Join(generation, "bin", "vantare-hub.exe"), "--control-stdin", "--pipe", photo,
		"--recordings-dir", filepath.Join(root, "recordings"))
	host.Env = append(os.Environ(), "VANTARE_NATIVE_DATA_ROOT="+data, "VANTARE_BOOT_TOKEN="+bootToken, "LOCALAPPDATA="+data, "APPDATA="+data)
	control, err := host.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer control.Close()
	var stderr strings.Builder
	host.Stderr = &stderr
	if err := host.Start(); err != nil {
		t.Fatal(err)
	}
	finished := make(chan error, 1)
	go func() { finished <- host.Wait() }()
	select {
	case err := <-finished:
		if err != nil {
			t.Fatalf("host: %v %s", err, stderr.String())
		}
	case <-time.After(90 * time.Second):
		_ = host.Process.Kill()
		t.Fatal("the host did not leave", stderr.String())
	}

	raw, err := os.ReadFile(filepath.Join(hub, "answers.json"))
	if err != nil {
		t.Fatal(err, stderr.String())
	}
	var answers []answer
	if err := json.Unmarshal(raw, &answers); err != nil || len(answers) != len(script)+1 {
		t.Fatal(err, len(answers))
	}
	// Sin servicios ni fotos, estas contestan con un fallo; las demás, con su respuesta.
	failures := map[string]bool{"mail.get": true, "notifications.test": true, "pilot.load": true, "testing.refresh": true,
		"triage.prepare": true, "window.minimize": true, "preview.render": true, "strategy.view": true,
		"report.localPrepare": true,
		"roadmap.cached":      true}
	for _, a := range answers {
		var head struct{ Kind string }
		if err := json.Unmarshal(a.Body, &head); err != nil {
			t.Fatal(a.Method, err)
		}
		t.Log(a.Method, string(a.Body[:min(len(a.Body), 200)]))
		if a.Method != "hello" && head.Kind != "response" && !failures[a.Method] {
			t.Error(a.Method, string(a.Body))
		}
	}
	// El cambio se guardó con el escritor real y se lee del disco.
	saved, err := os.ReadFile(layout)
	if err != nil {
		t.Fatal(err)
	}
	var document struct {
		Instances []struct{ Visible bool }
	}
	if err := json.Unmarshal(saved, &document); err != nil || len(document.Instances) != 1 || document.Instances[0].Visible {
		t.Fatal("not saved", string(saved))
	}
	if !strings.Contains(string(answers[len(answers)-1].Body), `"visible":false`) {
		t.Error("not read back", string(answers[len(answers)-1].Body))
	}
	if ready, err := os.ReadFile(filepath.Join(root, "hub-ready")); err != nil || string(ready) != bootToken {
		t.Error("not confirmed to the launcher", err)
	}
}
