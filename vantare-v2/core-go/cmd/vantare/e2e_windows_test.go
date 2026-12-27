package main

// Todo Vantare en Go junto, con los ejecutables de compilar.sh dentro de una
// instalación de mentira: sin ventanas, sin datos del equipo y sin red (un proxy
// muerto corta cualquier salida).

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"vantare/core/internal/domain"
	"vantare/core/internal/hubhost"
	"vantare/core/internal/ipc"
	"vantare/core/internal/ipc/pipe"
	"vantare/core/internal/license"
	"vantare/core/internal/rights"
)

const (
	generationID = "0123456789abcdef0123456789abcdef"
	bootToken    = "fedcba9876543210fedcba9876543210"
	testChannel  = "qa-e2e"
	noWindow     = 0x08000000
)

// El binario de pruebas hace también de Electron, de overlays (Rust) y de motor
// de instalación (Rust): los tres que no son Go.
func TestMain(m *testing.M) {
	switch strings.ToLower(filepath.Base(os.Args[0])) {
	case "vantare-hub-ui.exe":
		os.Exit(fakeUI())
	case "vantare-overlays.exe", "vantare-motor-overlays.exe":
		_, _ = io.Copy(io.Discard, os.Stdin)
		os.Exit(0)
	case "vantare-motor.exe":
		os.Exit(fakeMotor(os.Args[1:]))
	}
	os.Exit(m.Run())
}

func fakeMotor(args []string) int {
	if len(args) != 3 || args[0] != "active" || args[1] != "-Root" {
		fmt.Fprintln(os.Stderr, "orden no esperada:", args)
		return 1
	}
	out, err := json.Marshal(map[string]any{"Generation": generationID, "Version": "1.2.3", "Channel": testChannel,
		"Data": filepath.Join(args[2], "generations", generationID, "data"), "Engine": 2})
	if err != nil {
		return 1
	}
	fmt.Println(string(out))
	return 0
}

// step es una petición de la interfaz; con Until se repite hasta que la
// respuesta contenga todos los textos.
type step struct {
	Method  string          `json:"method"`
	Request json.RawMessage `json:"request"`
	Until   []string        `json:"until,omitempty"`
}

// fakeUI habla como el proceso principal de Electron: deja las respuestas en
// answers.json y mantiene la ventana abierta hasta que la prueba crea «close».
func fakeUI() int {
	// Una versión que no llega a abrir.
	if _, err := os.Stat(filepath.Join(filepath.Dir(os.Args[0]), "resources", brokenUI)); err == nil {
		return 3
	}
	data := os.Getenv("VANTARE_HUB_DATA_DIR")
	raw, err := os.ReadFile(filepath.Join(data, "script.json"))
	var script []step
	if err != nil || json.Unmarshal(raw, &script) != nil {
		return 20
	}
	stop, err := pipe.NewEvent()
	if err != nil {
		return 21
	}
	conn, err := pipe.Connect(os.Getenv("VANTARE_HUB_PIPE"), stop, time.Minute)
	if err != nil {
		return 22
	}
	reader := &hubhost.Reader{}
	send := func(message string) {
		if err := hubhost.WriteFrame(conn, []byte(message)); err != nil {
			os.Exit(23)
		}
	}
	until := func(match func(kind string, id uint32) bool) []byte {
		for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); {
			message, err := reader.Next(conn)
			if err != nil {
				os.Exit(24)
			}
			var head struct {
				Kind string
				ID   uint32
			}
			if message != nil && json.Unmarshal(message, &head) == nil && match(head.Kind, head.ID) {
				return slices.Clone(message)
			}
		}
		os.Exit(25)
		return nil
	}
	send(`{"kind":"authenticate","token":"` + os.Getenv("VANTARE_HUB_TOKEN") + `"}`)
	until(func(kind string, _ uint32) bool { return kind == "hello" })
	send(`{"kind":"hello","version":74}`)
	send(`{"kind":"ready"}`)
	id := uint32(0)
	ask := func(request json.RawMessage) []byte {
		id++
		send(fmt.Sprintf(`{"kind":"request","id":%d,"request":%s}`, id, request))
		want := id
		return until(func(kind string, got uint32) bool { return got == want && (kind == "response" || kind == "failure") })
	}
	answers := map[string]json.RawMessage{}
	for _, s := range script {
		body := ask(s.Request)
		for deadline := time.Now().Add(30 * time.Second); !containsAll(body, s.Until) && time.Now().Before(deadline); {
			time.Sleep(100 * time.Millisecond)
			body = ask(s.Request)
		}
		answers[s.Method] = body
	}
	out, err := json.Marshal(answers)
	if err == nil {
		err = os.WriteFile(filepath.Join(data, "answers.tmp"), out, 0o600)
	}
	if err == nil {
		err = os.Rename(filepath.Join(data, "answers.tmp"), filepath.Join(data, "answers.json"))
	}
	if err != nil {
		return 26
	}
	conn.SetTimeout(50 * time.Millisecond)
	for closing := false; ; {
		message, err := reader.Next(conn)
		if err != nil {
			return 0
		}
		var head struct{ Kind string }
		if message != nil && json.Unmarshal(message, &head) == nil && head.Kind == "closeRequested" {
			send(`{"kind":"closeAnswer","allow":true}`)
			time.Sleep(100 * time.Millisecond)
			return 0
		}
		if _, err := os.Stat(filepath.Join(data, "close")); err == nil && !closing {
			closing = true
			send(`{"kind":"request","id":9999,"request":{"method":"window.close"}}`)
		}
	}
}

func containsAll(body []byte, texts []string) bool {
	return !slices.ContainsFunc(texts, func(text string) bool { return !strings.Contains(string(body), text) })
}

// corpusRequest es la petición del corpus del Hub para un método.
func corpusRequest(t *testing.T, method string, until ...string) step {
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
				return step{method, message.Request, until}
			}
		}
	}
	t.Fatal("no está en el corpus:", method)
	return step{}
}

type install struct {
	t                                   *testing.T
	root, generation, bin, data, hubDir string
	env                                 []string
}

// compiled son los ejecutables Go de publicación, los de compilar.sh.
func compiled(t *testing.T, keys string) string {
	t.Helper()
	built := t.TempDir()
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Fatal("compilar.sh necesita sh:", err)
	}
	compile := exec.Command(sh, "../../compilar.sh", filepath.ToSlash(built))
	compile.Env = append(os.Environ(), "VANTARE_VERSION=1.2.3", "VANTARE_BUILD_CHANNEL="+testChannel,
		"VANTARE_LICENSE_PUBLIC_KEYS="+keys)
	if out, err := compile.CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	return built
}

// newInstall compila con compilar.sh, monta <raíz>/generations/<id> y deja una
// licencia de prueba firmada con una clave de un solo uso.
func newInstall(t *testing.T) *install {
	t.Helper()
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	keys := "e2e:" + base64.RawURLEncoding.EncodeToString(public)
	built := compiled(t, keys)

	// La instalación va al TEMP del usuario, en el disco donde vive el producto:
	// t.TempDir sigue a GOTMPDIR y en un disco cargado un guardado de derechos
	// pasa de 2 s, caduca la política y el lanzador para a Engineer.
	temp, err := os.MkdirTemp("", "vantare-e2e-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		// Windows suelta el ejecutable de un proceso un poco después de su salida.
		err := os.RemoveAll(temp)
		for deadline := time.Now().Add(10 * time.Second); err != nil && time.Now().Before(deadline); err = os.RemoveAll(temp) {
			time.Sleep(100 * time.Millisecond)
		}
		if err != nil {
			t.Error(err)
		}
	})
	root, err := filepath.EvalSymlinks(temp)
	if err != nil {
		t.Fatal(err)
	}
	i := &install{t: t, root: root, generation: filepath.Join(root, "generations", generationID)}
	i.bin, i.data = filepath.Join(i.generation, "bin"), filepath.Join(i.generation, "data")
	i.hubDir = filepath.Join(i.data, "hub")
	// Ningún proceso de la instalación sobrevive a la prueba, aunque falle.
	t.Cleanup(func() {
		for _, pid := range i.processes() {
			if process, err := os.FindProcess(int(pid)); err == nil {
				_ = process.Kill()
			}
		}
		i.waitGone("limpieza")
	})
	var files []map[string]any
	write := func(name string, content []byte) string {
		i.file(filepath.Join(i.generation, filepath.FromSlash(name)), content)
		sum := fmt.Sprintf("%x", sha256.Sum256(content))
		files = append(files, map[string]any{"path": name, "size": len(content), "sha256": sum})
		return sum
	}
	executable := func(name, source string) {
		content, err := os.ReadFile(source)
		if err != nil {
			t.Fatal(err)
		}
		sum := write(name, content)
		write(name+".sha256", fmt.Appendf(nil, "%s  %s\n", sum, filepath.Base(name)))
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"vantare", "vantare-core", "vantare-services", "vantare-engineer"} {
		executable("bin/"+name+".exe", filepath.Join(built, name+".exe"))
	}
	executable("bin/vantare-hub.exe", filepath.Join(built, "vantare-hub-host.exe"))
	executable("bin/vantare-overlays.exe", self)
	executable("bin/vantare-motor-overlays.exe", self)
	executable("bin/vantare-motor.exe", self)
	executable("hub-ui/vantare-hub-ui.exe", self)
	write("hub-ui/resources/app.asar", []byte("inert"))
	manifest, err := json.Marshal(map[string]any{"schema": 1, "product": "vantare-native", "candidate": true,
		"architecture": "windows-x64", "version": "1.2.3", "channel": "beta", "data_schema": "opaque-v1",
		"source_sha": strings.Repeat("a", 40), "source_dirty": false, "build_profile": "Release", "files": files})
	if err != nil {
		t.Fatal(err)
	}
	state, err := json.Marshal(map[string]any{"schema": 1, "product": "vantare-native", "channel": "beta",
		"active": map[string]any{"generation": generationID, "manifest_sha256": fmt.Sprintf("%x", sha256.Sum256(manifest))}, "previous": nil})
	if err != nil {
		t.Fatal(err)
	}
	i.file(filepath.Join(i.generation, "manifest.json"), manifest)
	i.file(filepath.Join(root, "state.json"), state)

	i.env = append(os.Environ(), "VANTARE_NATIVE_DATA_ROOT="+i.data, "LOCALAPPDATA="+i.data, "APPDATA="+i.data,
		"HTTPS_PROXY=http://127.0.0.1:9", "HTTP_PROXY=http://127.0.0.1:9", "NO_PROXY=127.0.0.1")
	i.license(private, keys)
	return i
}

func (i *install) file(path string, content []byte) {
	i.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		i.t.Fatal(err)
	}
	if err := os.WriteFile(path, content, 0o755); err != nil {
		i.t.Fatal(err)
	}
}

// license instala en la carpeta de derechos, como el núcleo, la credencial que
// recuperará al arrancar.
func (i *install) license(private ed25519.PrivateKey, keys string) {
	t := i.t
	t.Helper()
	device, err := license.LegacyFingerprint()
	if err != nil {
		t.Fatal(err)
	}
	stamp := func(at time.Time) string { return at.UTC().Format(time.RFC3339Nano) }
	credential := license.CredentialV1{Version: 1, Algorithm: "Ed25519", KeyID: "e2e", Claims: license.ClaimsV1{
		Issuer: "vantare-license", Subject: "550e8400-e29b-41d4-a716-446655440000", DeviceFingerprint: device,
		IssuedAt:     stamp(time.Now().Add(-time.Minute)),
		Capabilities: []license.Capability{{Key: "vantare.operational.owner", PaidThrough: stamp(time.Now().Add(24 * time.Hour))}},
	}}
	payload, err := credential.SigningBytes()
	if err != nil {
		t.Fatal(err)
	}
	credential.Signature = base64.RawURLEncoding.EncodeToString(ed25519.Sign(private, payload))
	signed, err := json.Marshal(credential)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("VANTARE_NATIVE_DATA_ROOT", i.data)
	root, err := ipc.RootFromEnv()
	if err != nil {
		t.Fatal(err)
	}
	// Un canal que no es de distribución guarda los derechos en «unknown».
	owner, err := rights.OpenOwner(filepath.Join(root.Rights(), "unknown"), keys, rights.Devices{Legacy: device}, 1, rights.WallNow())
	if err != nil {
		t.Fatal(err)
	}
	if err := owner.Install(string(signed), rights.WallNow(), 0); err != nil {
		t.Fatal(err)
	}
	if err := owner.Close(); err != nil {
		t.Fatal(err)
	}
}

// photos recibe del núcleo de verdad con el cliente y la demanda de Inicio.
func (i *install) photos(name string) {
	t := i.t
	t.Helper()
	core := filepath.Join(i.bin, "vantare-core.exe")
	var demand ipc.Demand
	demand.Request(ipc.SessionInfo, 1000)
	demand.Request(ipc.TrackName, 1000)
	subscriber, err := ipc.ConnectRequested(name, demand, func(peer *ipc.Peer) bool { return peer.IsImage(core) })
	if err != nil {
		t.Fatal(err)
	}
	defer subscriber.Close()
	select {
	case photo := <-subscriber.Photos():
		snapshot := photo.Snapshot
		if photo.SignalState(ipc.TrackName) != ipc.Requested || snapshot.State.Session.TrackName.Value == "" ||
			snapshot.Origin.Source.Simulator != "lmu" || snapshot.Origin.Source.Kind != domain.SourceKindReplay {
			t.Errorf("foto inesperada: %+v", snapshot.Origin)
		}
	case <-time.After(10 * time.Second):
		t.Error("sin fotos del núcleo")
	}
}

// started espera a que estén en marcha: Engineer arranca con su propio permiso,
// algo después de que conteste el Hub.
func (i *install) started(launcher *process, names ...string) {
	i.t.Helper()
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		running := i.processes()
		if !slices.ContainsFunc(names, func(name string) bool { return running[name] == 0 }) {
			return
		}
		if time.Now().After(deadline) {
			i.t.Fatal("no estaba todo en marcha", running, "\n"+launcher.output())
		}
	}
}

// processes son los PID cuya imagen está dentro de la instalación.
func (i *install) processes() map[string]uint32 {
	i.t.Helper()
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		i.t.Fatal(err)
	}
	defer windows.CloseHandle(snapshot)
	found := map[string]uint32{}
	entry := windows.ProcessEntry32{}
	entry.Size = uint32(unsafe.Sizeof(entry))
	for err = windows.Process32First(snapshot, &entry); err == nil; err = windows.Process32Next(snapshot, &entry) {
		handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, entry.ProcessID)
		if err != nil {
			continue
		}
		var buffer [1024]uint16
		size := uint32(len(buffer))
		err = windows.QueryFullProcessImageName(handle, 0, &buffer[0], &size)
		_ = windows.CloseHandle(handle)
		image := windows.UTF16ToString(buffer[:size])
		if err == nil && strings.HasPrefix(strings.ToLower(image), strings.ToLower(i.root)+`\`) {
			found[strings.ToLower(filepath.Base(image))] = entry.ProcessID
		}
	}
	return found
}

// waitGone espera a que no quede ningún proceso de la instalación, salvo los de
// except.
func (i *install) waitGone(when string, except ...string) {
	i.t.Helper()
	var left map[string]uint32
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		left = i.processes()
		for _, name := range except {
			delete(left, name)
		}
		if len(left) == 0 {
			return
		}
	}
	i.t.Errorf("%s: procesos sueltos %v", when, left)
}

type process struct {
	cmd     *exec.Cmd
	control io.WriteCloser
	log     string
	done    chan struct{}
	err     error // válido tras done
}

// start lanza un ejecutable de la instalación; su salida y la de sus hijos van a
// un archivo, que no retiene ninguna espera.
func (i *install) start(name string, env []string, args ...string) *process {
	t := i.t
	t.Helper()
	log, err := os.CreateTemp(t.TempDir(), name+"-*.log")
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	image := filepath.Join(i.bin, name)
	if name == rootLauncher {
		image = filepath.Join(i.root, name)
	}
	cmd := exec.Command(image, args...)
	cmd.Env = append(slices.Clone(i.env), env...)
	cmd.Stdout, cmd.Stderr = log, log
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: noWindow}
	control, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	p := &process{cmd: cmd, control: control, log: log.Name(), done: make(chan struct{})}
	go func() {
		p.err = cmd.Wait()
		close(p.done)
	}()
	return p
}

func (p *process) output() string {
	data, _ := os.ReadFile(p.log)
	return string(data)
}

// wait exige una salida con código 0.
func (p *process) wait(t *testing.T) {
	t.Helper()
	select {
	case <-p.done:
		if p.err != nil {
			t.Fatalf("%s: %v\n%s", filepath.Base(p.cmd.Path), p.err, p.output())
		}
	case <-time.After(time.Minute):
		t.Fatalf("%s no salió\n%s", filepath.Base(p.cmd.Path), p.output())
	}
}

func (p *process) kill(t *testing.T) {
	t.Helper()
	if err := p.cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	<-p.done
}

func (i *install) plan(script []step) {
	i.t.Helper()
	data, err := json.Marshal(script)
	if err != nil {
		i.t.Fatal(err)
	}
	for _, old := range []string{"answers.json", "close"} {
		if err := os.Remove(filepath.Join(i.hubDir, old)); err != nil && !os.IsNotExist(err) {
			i.t.Fatal(err)
		}
	}
	i.file(filepath.Join(i.hubDir, "script.json"), data)
}

// closeWindow es el clic en la X.
func (i *install) closeWindow() {
	i.t.Helper()
	i.file(filepath.Join(i.hubDir, "close"), nil)
}

// answers espera las respuestas que deja la interfaz.
func (i *install) answers(logs ...*process) map[string]json.RawMessage {
	t := i.t
	t.Helper()
	for deadline := time.Now().Add(2 * time.Minute); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		data, err := os.ReadFile(filepath.Join(i.hubDir, "answers.json"))
		if err != nil {
			continue
		}
		var answers map[string]json.RawMessage
		if err := json.Unmarshal(data, &answers); err != nil {
			t.Fatal(err)
		}
		return answers
	}
	for _, p := range logs {
		t.Log(p.output())
	}
	t.Fatal("la interfaz no contestó")
	return nil
}

func check(t *testing.T, answers map[string]json.RawMessage, want map[string][]string) {
	t.Helper()
	for method, texts := range want {
		if body := answers[method]; len(body) == 0 || !containsAll(body, texts) {
			t.Errorf("%s: falta %q en %s", method, texts, body)
		}
	}
}

func logged(t *testing.T, p *process, texts ...string) {
	t.Helper()
	output := p.output()
	for _, text := range texts {
		if !strings.Contains(output, text) {
			t.Errorf("sin %q:\n%s", text, output)
		}
	}
}

// El lanzador arranca núcleo (reproduciendo la grabación), servicios e Engineer;
// el puente se conecta y contesta en cada módulo; el cierre es ordenado y matar
// al lanzador no deja nada suelto.
func TestEverythingTogetherOverAReplay(t *testing.T) {
	if testing.Short() {
		t.Skip("compila los ejecutables")
	}
	i := newInstall(t)
	corpus, err := filepath.Abs("../../../testdata/rust-port/lmu47-high-rate-60s.tar.gz")
	if err != nil {
		t.Fatal(err)
	}
	instance := fmt.Sprintf("e2e-%d", os.Getpid())
	photo := "vantare-e2e-" + instance
	native := filepath.Join(i.data, "Vantare", "native")
	launcherFile := filepath.Join(native, "launcher.json")
	cursor := filepath.Join(i.data, "engineer.cursor")
	launch := func() *process {
		return i.start("vantare.exe", nil, "--instancia", instance, "--launcher-file", launcherFile, "--engineer", cursor,
			"--", "--replay", corpus, "--pipe", photo)
	}
	// Los mismos argumentos que la sesión instalada da al Hub.
	host := func() *process {
		return i.start("vantare-hub.exe", []string{"VANTARE_BOOT_TOKEN=" + bootToken},
			"--control-stdin", "--pipe", photo, "--data-dir", i.hubDir, "--layout", filepath.Join(native, "layout.json"),
			"--engineer-settings", filepath.Join(native, "engineer.json"), "--launcher-file", launcherFile,
			"--recordings-dir", filepath.Join(i.root, "recordings"))
	}

	// La observación de cuenta llega por su propio lector, después de los derechos.
	connected := []string{`"accountGeneration":"`, `"photos":"connected"`, `"rights":"connected"`, `"services":"connected"`,
		`"verified":true`}
	// Sin cuenta iniciada, sin ventana y sin demo de overlays, estos contestan
	// con su fallo; Inicio solo da por conectado un simulador en directo.
	want := map[string][]string{
		"core.get": connected, "home.get": {`"connected":false`, `"version":"1.2.3"`},
		"mail.get": {`"error":{"kind":"denied"}`}, "roadmap.cached": {`"error":{"kind":"denied"}`},
		"strategy.view": {`"error":{"kind":"denied"}`}, "testing.refresh": {`"error":{"kind":"rejected"}`},
		"triage.prepare": {`"error":{"kind":"rejected"}`}, "notifications.test": {`"error":{"kind":"unsupported"}`},
		"window.minimize": {`"error":{"kind":"unsupported"}`}, "preview.render": {`"reason":"noDemo"`},
		"report.localPrepare": {`"core":"connected"`},
	}
	script := []step{corpusRequest(t, "core.get", connected...)}
	for _, method := range []string{"home.get", "account.get", "analysis.status", "calendar.load", "diagnostics.get",
		"launcher.get", "launcher.resident.get", "mail.get", "notifications.test", "onboarding.get", "pilot.load",
		"preview.render", "privacy.get", "report.localPrepare", "roadmap.cached", "settings.get", "shortcuts.get",
		"strategy.view", "studio.get", "testing.refresh", "triage.prepare", "updates.get", "window.minimize",
		"workshop.catalog"} {
		if want[method] == nil {
			want[method] = []string{`"kind":"response"`}
		}
		// Con el equipo cargado, la cuenta se pierde un instante y vuelve: se
		// pregunta hasta que contesta lo suyo.
		script = append(script, corpusRequest(t, method, want[method]...))
	}
	i.plan(script)

	launcher := launch()
	bridge := host()
	answers := i.answers(launcher, bridge)
	i.started(launcher, "vantare.exe", "vantare-core.exe", "vantare-engineer.exe", "vantare-overlays.exe", "vantare-motor-overlays.exe")
	i.photos(photo)
	i.closeWindow()
	bridge.wait(t)
	check(t, answers, want)
	// Engineer consume el journal del núcleo y confirma su cursor, y ningún hijo
	// se cae ni se reinicia.
	if saved, err := os.ReadFile(cursor); err != nil || len(saved) == 0 {
		t.Error("Engineer sin cursor:", err)
	}
	output := launcher.output()
	if !strings.Contains(output, `"events":"connecting"`) || strings.Count(output, "Engineer en marcha") != 1 ||
		strings.Contains(output, "cayó") || strings.Contains(output, "reinicio en") {
		t.Error("hijos inestables:\n" + output)
	}

	i.start("vantare.exe", nil, "--parar", "--instancia", instance).wait(t)
	launcher.wait(t)
	i.waitGone("cierre ordenado")
	logged(t, launcher, "núcleo cerrado", "overlays cerrado", "Motor cerrado", "Engineer cerrado")

	// Otra vez, matando al lanzador por su PID con todo en marcha.
	i.plan(script[:2])
	launcher = launch()
	bridge = host()
	i.answers(launcher, bridge)
	i.started(launcher, "vantare-core.exe", "vantare-engineer.exe")
	launcher.kill(t)
	// Los hijos del lanzador mueren con él; el puente lo cierra su dueño.
	i.waitGone("lanzador muerto", "vantare-hub.exe", "vantare-hub-ui.exe")
	if err := bridge.control.Close(); err != nil {
		t.Fatal(err)
	}
	<-bridge.done
	i.waitGone("puente sin dueño")
}

// La sesión instalada: el lanzador arranca él mismo el Hub, que ve al núcleo y a
// los servicios; cerrar la ventana lo cierra todo y matar al lanzador también.
func TestTheInstalledSessionStartsAndStopsTheHub(t *testing.T) {
	if testing.Short() {
		t.Skip("compila los ejecutables")
	}
	i := newInstall(t)
	session := func() *process {
		return i.start("vantare.exe", []string{"VANTARE_BOOT_TOKEN=" + bootToken}, "--session", "-Root", i.root)
	}
	// Sin juego el núcleo espera la fuente: derechos y servicios, sin pista.
	up := []string{`"rights":"connected"`, `"services":"connected"`, `"verified":true`}
	i.plan([]step{corpusRequest(t, "core.get", up...), corpusRequest(t, "account.get")})
	launcher := session()
	answers := i.answers(launcher)
	check(t, answers, map[string][]string{"core.get": up, "account.get": {`"kind":"response"`}})
	i.closeWindow()
	launcher.wait(t)
	i.waitGone("ventana cerrada")
	if ready, err := os.ReadFile(filepath.Join(i.root, "hub-ready")); err != nil || string(ready) != bootToken {
		t.Error("el Hub no confirmó el arranque:", err, launcher.output())
	}
	logged(t, launcher, "Hub terminó: se cierra todo", "núcleo cerrado")

	i.plan([]step{corpusRequest(t, "core.get", up...)})
	launcher = session()
	i.answers(launcher)
	if running := i.processes(); running["vantare-hub.exe"] == 0 || running["vantare-core.exe"] == 0 {
		t.Fatal("no estaba en marcha", running)
	}
	launcher.kill(t)
	i.waitGone("lanzador de sesión muerto")
}
