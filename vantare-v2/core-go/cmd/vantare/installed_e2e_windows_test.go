package main

// El recorrido del usuario con la instalación de verdad: el Setup (su motor), el
// Vantare.exe de la raíz, la sesión, el núcleo, los servicios y el anfitrión del
// Hub compilados para publicar, y el vantare-motor.exe real. Solo Electron y los
// overlays son de mentira. Necesita dos ejecutables de Rust, build TEST:
//
//	VANTARE_MOTOR_TEST  vantare-motor.exe
//	VANTARE_SETUP_TEST  installer-write-matrix.exe (ejemplo de vantare-installer)

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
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

	"vantare/core/internal/engineer"
)

// shippedVoice es la voz que mete en el paquete build-candidate.ps1, armada con
// el mismo empaquetador. cada versión lleva metadatos de voz distintos.
func shippedVoice(t *testing.T, version string) map[string][]byte {
	t.Helper()
	source, packed := t.TempDir(), t.TempDir()
	err := os.CopyFS(source, os.DirFS("../../../native/resources/voz"))
	if err != nil {
		t.Fatal(err)
	}
	clip := filepath.Join(source, "es", "flags.blue-1.flac")
	data, err := os.ReadFile(clip)
	if err != nil {
		t.Fatal(err)
	}
	// Añade un bloque APPLICATION después de STREAMINFO y conserva las tramas.
	const streamInfoEnd = 42
	at := data[4] & 0x80
	data[4] &^= 0x80
	block := []byte{at | 2, 0, 0, byte(4 + len(version)), 'T', 'E', 'S', 'T'}
	block = append(block, version...)
	data = slices.Concat(data[:streamInfoEnd], block, data[streamInfoEnd:])
	if err := os.WriteFile(clip, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := engineer.PackVoice(source, packed); err != nil {
		t.Fatal(err)
	}
	members := map[string][]byte{}
	for _, name := range []string{"NOTICE.txt", "es.zip"} {
		if members["bin/voz/"+name], err = os.ReadFile(filepath.Join(packed, name)); err != nil {
			t.Fatal(err)
		}
	}
	return members
}

// voiceInstalled exige en la generación activa la voz de su paquete, sin restos,
// y que el Ingeniero instalado la dé por completa sin voz del usuario.
func (i *installed) voiceInstalled(version string) {
	t := i.t
	t.Helper()
	want := shippedVoice(t, version)
	root := filepath.Join(i.bin, "voz")
	found := 0
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		name, _ := filepath.Rel(i.generation, path)
		got, err := os.ReadFile(path)
		if err == nil && !bytes.Equal(got, want[filepath.ToSlash(name)]) {
			t.Errorf("%s: %s no es el de su paquete", version, name)
		}
		found++
		return err
	})
	if err != nil || found != len(want) {
		t.Fatalf("%s: %d archivos de voz instalados de %d: %v", version, found, len(want), err)
	}
	i.engineerFindsVoice(version)
}

// engineerFindsVoice arranca el Ingeniero instalado, sin núcleo y con datos de
// usuario vacíos, y lee qué voz publica. Sin licencia no habla, pero lo dice igual.
func (i *installed) engineerFindsVoice(version string) {
	t := i.t
	t.Helper()
	data := t.TempDir()
	cmd := i.command(filepath.Join(i.bin, "vantare-engineer.exe"), "--pipe", "--cursor", filepath.Join(data, "cursor"),
		"--settings", filepath.Join(data, "engineer.json"), "--pipe-name", `\\.\pipe\vantare-voz-`+filepath.Base(i.base))
	cmd.Env = append(slices.Clone(cmd.Env), "VANTARE_NATIVE_DATA_ROOT="+data)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	var status []byte
	for deadline := time.Now().Add(20 * time.Second); !bytes.Contains(status, []byte(`"es": true`)) && time.Now().Before(deadline); {
		time.Sleep(100 * time.Millisecond)
		status, _ = os.ReadFile(filepath.Join(data, "engineer-status.json"))
	}
	_ = stdin.Close() // así lo para su supervisor
	stopped := make(chan error, 1)
	go func() { stopped <- cmd.Wait() }()
	select {
	case <-stopped:
	case <-time.After(20 * time.Second):
		_ = cmd.Process.Kill()
		<-stopped
		t.Errorf("%s: el Ingeniero instalado no paró", version)
	}
	if !bytes.Contains(status, []byte(`"es": true`)) {
		t.Errorf("%s: el Ingeniero instalado no encuentra la voz: %s", version, status)
	}
}

const (
	rootLauncher = "Vantare.exe"
	brokenUI     = "no-abre"
)

// hiddenDesktop pone la prueba y a sus hijos en una estación de ventanas que no
// es la del usuario: ni un aviso de error llega a su pantalla.
func hiddenDesktop(t *testing.T) {
	t.Helper()
	user32 := windows.NewLazySystemDLL("user32.dll")
	const all = 0x10000000 // GENERIC_ALL
	station, _, err := user32.NewProc("CreateWindowStationW").Call(0, 0, all, 0)
	if station == 0 {
		t.Fatal(err)
	}
	previous, _, _ := user32.NewProc("GetProcessWindowStation").Call()
	if ok, _, err := user32.NewProc("SetProcessWindowStation").Call(station); ok == 0 {
		t.Fatal(err)
	}
	name, _ := windows.UTF16PtrFromString("Default")
	desktop, _, err := user32.NewProc("CreateDesktopW").Call(uintptr(unsafe.Pointer(name)), 0, 0, 0, all, 0)
	if desktop == 0 {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _, _ = user32.NewProc("SetProcessWindowStation").Call(previous)
		_, _, _ = user32.NewProc("CloseDesktop").Call(desktop)
		_, _, _ = user32.NewProc("CloseWindowStation").Call(station)
	})
}

type installed struct {
	*install
	built, setup, base, registry string
}

func newInstalled(t *testing.T) *installed {
	t.Helper()
	motor, setup := os.Getenv("VANTARE_MOTOR_TEST"), os.Getenv("VANTARE_SETUP_TEST")
	if motor == "" || setup == "" {
		t.Skip("sin VANTARE_MOTOR_TEST y VANTARE_SETUP_TEST: no se prueba la instalación real")
	}
	hiddenDesktop(t)
	// Donde la build TEST del motor deja trabajar.
	parent := `D:\VantareServer\qa`
	if os.Getenv("CI") == "true" {
		parent = os.Getenv("RUNNER_TEMP")
	}
	base, err := os.MkdirTemp(parent, "vantare-instalada-")
	if err != nil {
		t.Fatal(err)
	}
	id := strings.ToLower(strings.TrimLeft(fmt.Sprintf("%x", sha256.Sum256([]byte(base))), " "))[:32]
	i := &installed{base: base, setup: setup, registry: `Software\VantareInstallerMatrix\` + id + `\e2e`,
		install: &install{t: t, root: filepath.Join(base, "install")}, built: compiled(t, "")}
	raw, err := os.ReadFile(motor)
	if err != nil {
		t.Fatal(err)
	}
	i.file(filepath.Join(i.built, "vantare-motor.exe"), raw)
	local, shell := filepath.Join(base, "local"), filepath.Join(base, "shell")
	for _, dir := range []string{local, shell} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	i.env = append(slices.DeleteFunc(os.Environ(), func(v string) bool { return strings.HasPrefix(v, "VANTARE_NATIVE_DATA_ROOT=") }),
		"TEMP="+base, "TMP="+base, "LOCALAPPDATA="+local, "APPDATA="+local,
		"VANTARE_QA_LOCAL_APP_DATA="+local, "VANTARE_QA_REGISTRY_PREFIX="+i.registry, "VANTARE_QA_SHELL_ROOT="+shell,
		"HTTPS_PROXY=http://127.0.0.1:9", "HTTP_PROXY=http://127.0.0.1:9", "NO_PROXY=127.0.0.1")
	t.Cleanup(func() {
		for _, pid := range i.processes() {
			if process, err := os.FindProcess(int(pid)); err == nil {
				_ = process.Kill()
			}
		}
		i.waitGone("limpieza")
		_ = i.command("reg.exe", "delete", `HKCU\Software\VantareInstallerMatrix\`+id, "/f").Run()
		if t.Failed() {
			t.Log("se conserva", base)
			return
		}
		for deadline := time.Now().Add(10 * time.Second); os.RemoveAll(base) != nil && time.Now().Before(deadline); {
			time.Sleep(100 * time.Millisecond)
		}
	})
	return i
}

func (i *installed) command(name string, args ...string) *exec.Cmd {
	cmd := exec.Command(name, args...)
	cmd.Env = i.env
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: noWindow}
	return cmd
}

// pack es el paquete de una versión; broken no llega a abrir el Hub.
func (i *installed) pack(version string, broken bool) (archive, sha string) {
	t := i.t
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	members := map[string][]byte{"hub-ui/resources/app.asar": []byte("inert")}
	for name, source := range map[string]string{
		"bin/vantare.exe": filepath.Join(i.built, "vantare.exe"), "bin/vantare-core.exe": filepath.Join(i.built, "vantare-core.exe"),
		"bin/vantare-services.exe": filepath.Join(i.built, "vantare-services.exe"), "bin/vantare-engineer.exe": filepath.Join(i.built, "vantare-engineer.exe"),
		"bin/vantare-hub.exe": filepath.Join(i.built, "vantare-hub-host.exe"), "bin/vantare-motor.exe": filepath.Join(i.built, "vantare-motor.exe"),
		"bin/vantare-overlays.exe": self, "bin/vantare-motor-overlays.exe": self, "hub-ui/vantare-hub-ui.exe": self,
	} {
		raw, err := os.ReadFile(source)
		if err != nil {
			t.Fatal(err)
		}
		if name == "bin/vantare.exe" {
			raw = append(raw, "version "+version...) // para distinguir el lanzador de cada una
		}
		members[name] = raw
		members[name+".sha256"] = fmt.Appendf(nil, "%x  %s\n", sha256.Sum256(raw), filepath.Base(name))
	}
	maps.Copy(members, shippedVoice(t, version))
	if broken {
		members["hub-ui/resources/"+brokenUI] = []byte("x")
	}
	var files []map[string]any
	names := slices.Sorted(maps.Keys(members))
	for _, name := range names {
		files = append(files, map[string]any{"path": name, "size": len(members[name]), "sha256": fmt.Sprintf("%x", sha256.Sum256(members[name]))})
	}
	manifest, err := json.Marshal(map[string]any{"schema": 1, "product": "vantare-native", "candidate": true,
		"architecture": "windows-x64", "version": version, "channel": "beta", "data_schema": "opaque-v1", "engine": 2,
		"source_sha": strings.Repeat("a", 40), "source_dirty": false, "build_profile": "Release", "files": files})
	if err != nil {
		t.Fatal(err)
	}
	members["manifest.json"] = manifest
	var out bytes.Buffer
	w := zip.NewWriter(&out)
	for _, name := range append(names, "manifest.json") {
		entry, err := w.Create(name)
		if err == nil {
			_, err = entry.Write(members[name])
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	sha = fmt.Sprintf("%x", sha256.Sum256(out.Bytes()))
	archive = filepath.Join(i.base, version+".zip")
	i.file(archive, out.Bytes())
	return archive, sha
}

// runSetup instala como el Setup silencioso.
func (i *installed) runSetup(version string) {
	t := i.t
	t.Helper()
	archive, sha := i.pack(version, false)
	payload := filepath.Join(i.base, "payload")
	raw, err := os.ReadFile(archive)
	if err != nil {
		t.Fatal(err)
	}
	uninstaller, err := os.ReadFile(filepath.Join(os.Getenv("WINDIR"), "System32", "cmd.exe"))
	if err != nil {
		t.Fatal(err)
	}
	i.file(filepath.Join(payload, "package.zip"), raw)
	i.file(filepath.Join(payload, "Uninstall.exe"), uninstaller)
	i.file(filepath.Join(payload, "installer-notices.txt"), []byte("QA"))
	contract := filepath.Join(i.base, "setup.json")
	body, err := json.Marshal(map[string]any{
		"request": map[string]any{"operation": "Install", "root": i.root, "qa": false, "silent": true, "uninstall": false,
			"version": version, "size": 1, "mode": "auto", "desktop": true, "autostart": false,
			"processId": 2147483647, "packageSha": sha, "logFile": contract + ".log"},
		"context": map[string]any{"localAppData": filepath.Join(i.base, "local"), "registryPrefix": i.registry,
			"shellRoot": filepath.Join(i.base, "shell")},
		"payloadDirectory": payload, "qaAction": nil,
	})
	if err != nil {
		t.Fatal(err)
	}
	i.file(contract, body)
	if out, err := i.command(i.setup, contract).CombinedOutput(); err != nil {
		t.Fatalf("Setup %s: %v\n%s", version, err, out)
	}
	i.active(version)
}

// update aplica como la sesión: el paquete en staging y la orden del motor.
func (i *installed) update(version string, broken bool) {
	t := i.t
	t.Helper()
	archive, sha := i.pack(version, broken)
	staged := filepath.Join(i.root, "staging", sha+".zip")
	raw, err := os.ReadFile(archive)
	if err != nil {
		t.Fatal(err)
	}
	i.file(staged, raw)
	// Un proceso cualquiera, no la imagen instalada: la tiene en exclusiva.
	out, err := i.command(filepath.Join(i.built, "vantare-motor.exe"), "update", "-Root", i.root, "-Archive", staged,
		"-Sha256", sha, "-Version", version, "-Channel", "beta").CombinedOutput()
	if err != nil {
		t.Fatalf("actualizar a %s: %v\n%s", version, err, out)
	}
	i.active(version)
}

type ledger struct {
	Active      string
	Generations map[string]struct{ Version, Status string }
}

func (i *installed) ledger() (doc ledger) {
	i.t.Helper()
	raw, err := os.ReadFile(filepath.Join(i.root, "install.json"))
	if err == nil {
		err = json.Unmarshal(raw, &doc)
	}
	if err != nil {
		i.t.Fatal(err)
	}
	return doc
}

// active exige que la activa sea version y apunta la prueba a su carpeta.
func (i *installed) active(version string) {
	i.t.Helper()
	doc := i.ledger()
	if got := doc.Generations[doc.Active].Version; got != version {
		i.t.Fatalf("activa %q, se esperaba %s", got, version)
	}
	i.generation = filepath.Join(i.root, "generations", doc.Active)
	i.bin, i.data = filepath.Join(i.generation, "bin"), filepath.Join(i.generation, "data")
	i.hubDir = filepath.Join(i.data, "hub")
}

func (i *installed) launcherIs(version string) {
	i.t.Helper()
	raw, err := os.ReadFile(filepath.Join(i.root, rootLauncher))
	if err != nil || !bytes.HasSuffix(raw, []byte("version "+version)) {
		i.t.Errorf("el Vantare.exe de la raíz no es el de %s: %v", version, err)
	}
}

// open es el doble clic en Vantare; vuelve cuando el Hub ha contestado.
func (i *installed) open() *process {
	i.t.Helper()
	p := i.start(rootLauncher, nil, "--root", "-Root", i.root)
	i.answers(p)
	return p
}

// close es la X, y la salida ordenada de todo.
func (i *installed) close(p *process) {
	i.t.Helper()
	i.closeWindow()
	p.wait(i.t)
	i.waitGone("Vantare cerrado")
}

func TestTheUserInstallsOpensUpdatesAndGoesBack(t *testing.T) {
	i := newInstalled(t)
	hub := []step{corpusRequest(t, "core.get")}

	// Instalar y abrir: el Hub contesta y cerrar lo cierra todo.
	i.runSetup("1.2.3")
	i.plan(hub)
	i.voiceInstalled("1.2.3")
	i.close(i.open())
	mine := []byte("lo que hizo el usuario")
	i.file(filepath.Join(i.hubDir, "mio.bin"), mine)
	kept := func(when string) {
		t.Helper()
		if got, err := os.ReadFile(filepath.Join(i.hubDir, "mio.bin")); err != nil || !bytes.Equal(got, mine) {
			t.Fatalf("%s: faltan los datos del usuario: %v", when, err)
		}
	}

	// Actualizar: la nueva abre, se confirma sola y hereda los datos.
	i.plan(hub)
	i.update("1.2.4", false)
	kept("actualizada")
	i.launcherIs("1.2.3")
	i.voiceInstalled("1.2.4")
	p := i.open()
	for deadline := time.Now().Add(time.Minute); ; time.Sleep(200 * time.Millisecond) {
		if doc := i.ledger(); doc.Generations[doc.Active].Status == "confirmed" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("la nueva no se confirmó:", p.output())
		}
	}
	i.close(p)
	i.active("1.2.4")
	i.launcherIs("1.2.4")

	// Una que no llega a abrir: la misma apertura vuelve a la que funcionaba.
	i.plan(hub)
	good := i.hubDir
	i.update("1.2.5", true)
	i.hubDir = good
	p = i.start(rootLauncher, nil, "--root", "-Root", i.root)
	i.answers(p)
	i.close(p)
	i.active("1.2.4")
	kept("vuelta atrás")
	i.launcherIs("1.2.4")
	failed := false
	for _, generation := range i.ledger().Generations {
		failed = failed || generation.Version == "1.2.5" && generation.Status == "failed"
	}
	if !failed {
		t.Error("la 1.2.5 no quedó fallida:", i.ledger())
	}
}
