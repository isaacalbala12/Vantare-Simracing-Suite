package install

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

const id = "0123456789abcdef0123456789abcdef"

func write(t *testing.T, path string, content []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, content, 0o644); err != nil {
		t.Fatal(err)
	}
}

// fixture es una instalación mínima y válida; devuelve su generación.
func fixture(t *testing.T) string {
	t.Helper()
	root, err := Canonical(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	generation := filepath.Join(root, "generations", id)
	image := make([]byte, 70)
	copy(image, "MZ")
	image[60] = 64
	copy(image[64:], "PE\x00\x00\x64\x86")
	var files []map[string]any
	add := func(name string, content []byte) {
		write(t, filepath.Join(generation, filepath.FromSlash(name)), content)
		sum := fmt.Sprintf("%x", sha256.Sum256(content))
		files = append(files, map[string]any{"path": name, "size": len(content), "sha256": sum})
	}
	for _, name := range []string{"bin/vantare-hub.exe", "hub-ui/vantare-hub-ui.exe", "hub-ui/resources/app.asar", "hub-ui/locales/es.pak"} {
		if !strings.HasSuffix(name, ".exe") {
			add(name, []byte("inert"))
			continue
		}
		add(name, image)
		sum := files[len(files)-1]["sha256"]
		add(name+".sha256", fmt.Appendf(nil, "%s  %s\n", sum, filepath.Base(name)))
	}
	if err := os.MkdirAll(filepath.Join(generation, "data"), 0o755); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(map[string]any{"schema": 1, "product": "vantare-native", "candidate": true,
		"architecture": "windows-x64", "version": "1.2.3", "channel": "beta", "data_schema": "opaque-v1",
		"source_sha": strings.Repeat("a", 40), "source_dirty": false, "build_profile": "Release", "files": files})
	write(t, filepath.Join(generation, "manifest.json"), raw)
	state, _ := json.Marshal(map[string]any{"schema": 1, "product": "vantare-native", "channel": "beta",
		"active": map[string]any{"generation": id, "manifest_sha256": fmt.Sprintf("%x", sha256.Sum256(raw))}, "previous": nil})
	write(t, filepath.Join(root, "state.json"), state)
	return generation
}

func TestOnlyAnIntactInventoryGivesTheUI(t *testing.T) {
	generation := fixture(t)
	ui, err := UI(generation)
	if err != nil || filepath.Base(ui) != "vantare-hub-ui.exe" {
		t.Fatal(ui, err)
	}
	if found, ok := Generation(filepath.Join(generation, "bin", "vantare-hub.exe")); !ok || found != generation {
		t.Fatal(found)
	}
	for name, tamper := range map[string]func(string){
		"modificado":   func(g string) { write(t, filepath.Join(g, "hub-ui/resources/app.asar"), []byte("other")) },
		"sin declarar": func(g string) { write(t, filepath.Join(g, "hub-ui/extra.dll"), []byte("x")) },
		"env":          func(g string) { write(t, filepath.Join(g, "hub-ui/.env"), []byte("x")) },
		"sidecar":      func(g string) { write(t, filepath.Join(g, "hub-ui/vantare-hub-ui.exe.sha256"), []byte("x")) },
		"manifiesto":   func(g string) { write(t, filepath.Join(g, "manifest.json"), []byte("{}")) },
		"sin estado":   func(g string) { _ = os.Remove(filepath.Join(Root(g), "state.json")) },
	} {
		g := fixture(t)
		tamper(g)
		if _, err := UI(g); err == nil {
			t.Error(name, "accepted")
		}
	}
}

func TestSafeMembers(t *testing.T) {
	if !safeMember("assets/new-resource.bin") {
		t.Fatal("arbitrary safe member")
	}
	for _, path := range []string{"data/user.json", "../outside", "/rooted", "C:/rooted", ".env", "bin//a.exe", "manifest.json", "bin/CON.txt", "bin/LPT1.exe"} {
		if safeMember(path) {
			t.Error(path)
		}
	}
}

func TestAHostStartedByHandGoesThroughTheLauncher(t *testing.T) {
	generation := fixture(t)
	for _, supplied := range []string{filepath.Join(generation, "data"), filepath.Join(generation, "bin", "..", "data")} {
		if cmd, err := redirection(generation, supplied, false, nil); err != nil || cmd != nil {
			t.Fatal(supplied, err)
		}
	}
	for _, supplied := range []string{"", t.TempDir()} {
		cmd, err := redirection(generation, supplied, false, []string{"VANTARE_BOOT_TOKEN=x", "PATH=p"})
		if err != nil || cmd == nil {
			t.Fatal(err)
		}
		root := Root(generation)
		if cmd.Path != filepath.Join(root, "Vantare.exe") || cmd.Dir != root ||
			strings.Join(cmd.Args[1:], "|") != "--root|-Root|"+root ||
			strings.Join(cmd.Env, "|") != "PATH=p|VANTARE_HUB_REDIRECTED=1" {
			t.Fatal(cmd.Args, cmd.Env)
		}
		if _, err := redirection(generation, supplied, true, nil); err == nil {
			t.Fatal("redirected twice")
		}
	}
}

func TestReadyIsPublishedOnceAndMustBeAccepted(t *testing.T) {
	root := t.TempDir()
	for _, token := range []string{"", "x", strings.Repeat("A", 32)} {
		if _, err := NewReady(root, token); err == nil {
			t.Error(token)
		}
	}
	ready, err := NewReady(root, id)
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(root, "boot-pending.json"), []byte("{}"))
	late := time.Now().Add(2 * time.Minute)
	if ready.Check(late) != nil {
		t.Fatal("not shown yet")
	}
	if err := ready.Publish(); err != nil || ready.Publish() != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(filepath.Join(root, "hub-ready")); string(got) != id {
		t.Fatal(string(got))
	}
	if ready.Check(time.Now()) != nil || ready.Check(time.Now().Add(2*time.Minute)) == nil {
		t.Fatal("the launcher's minute")
	}
	_ = os.Remove(filepath.Join(root, "boot-pending.json"))
	if ready.Check(time.Now().Add(2*time.Minute)) != nil {
		t.Fatal("accepted")
	}
}

// Cada regla del manifiesto y del estado, con la huella recalculada para que
// solo falle la que se toca.
func TestManifestAndStateRules(t *testing.T) {
	type object = map[string]any
	rewrite := func(g string, manifest, state func(object)) {
		read := func(path string) object {
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			var o object
			if err := json.Unmarshal(raw, &o); err != nil {
				t.Fatal(err)
			}
			return o
		}
		m, s := read(filepath.Join(g, "manifest.json")), read(filepath.Join(Root(g), "state.json"))
		if manifest != nil {
			manifest(m)
		}
		raw, _ := json.Marshal(m)
		write(t, filepath.Join(g, "manifest.json"), raw)
		s["active"].(object)["manifest_sha256"] = fmt.Sprintf("%x", sha256.Sum256(raw))
		if state != nil {
			state(s)
		}
		raw, _ = json.Marshal(s)
		write(t, filepath.Join(Root(g), "state.json"), raw)
	}
	set := func(key string, value any) func(object) { return func(o object) { o[key] = value } }
	first := func(m object) object { return m["files"].([]any)[0].(object) }
	g := fixture(t)
	rewrite(g, nil, nil)
	if _, err := UI(g); err != nil {
		t.Fatal("rewritten", err)
	}
	for name, c := range map[string]struct{ manifest, state func(object) }{
		"schema": {manifest: set("schema", 2)}, "product": {manifest: set("product", "x")},
		"candidate": {manifest: set("candidate", false)}, "architecture": {manifest: set("architecture", "x")},
		"channel": {manifest: set("channel", "nightly")}, "data schema": {manifest: set("data_schema", "x")},
		"source": {manifest: set("source_sha", "a")}, "profile": {manifest: set("build_profile", "Fast")},
		"engine": {manifest: set("engine", 3)}, "version": {manifest: set("version", "1.02.3")},
		"size": {manifest: func(m object) { first(m)["size"] = 1 }}, "repeated": {manifest: func(m object) { m["files"] = append(m["files"].([]any), m["files"].([]any)[0]) }},
		"state schema":    {state: set("schema", 2)},
		"state product":   {state: set("product", "x")},
		"state channel":   {state: set("channel", "x")},
		"no previous key": {state: func(s object) { delete(s, "previous") }},
		"hash":            {state: func(s object) { s["active"].(object)["manifest_sha256"] = strings.Repeat("0", 64) }},
		"another":         {state: func(s object) { s["active"].(object)["generation"] = strings.Repeat("f", 32) }},
	} {
		g := fixture(t)
		rewrite(g, c.manifest, c.state)
		if _, err := UI(g); err == nil {
			t.Error(name, "accepted")
		}
	}
	// Falta un programa obligatorio, sin dejar nada sin declarar.
	g = fixture(t)
	if err := os.Remove(filepath.Join(g, "hub-ui/resources/app.asar")); err != nil {
		t.Fatal(err)
	}
	rewrite(g, func(m object) {
		m["files"] = slices.DeleteFunc(m["files"].([]any), func(f any) bool {
			return f.(object)["path"] == "hub-ui/resources/app.asar"
		})
	}, nil)
	if _, err := UI(g); err == nil {
		t.Error("required: accepted")
	}
	// Un programa sin su .sha256, aunque el manifiesto tampoco lo nombre.
	g = fixture(t)
	if err := os.Remove(filepath.Join(g, "bin/vantare-hub.exe.sha256")); err != nil {
		t.Fatal(err)
	}
	rewrite(g, func(m object) {
		m["files"] = slices.DeleteFunc(m["files"].([]any), func(f any) bool {
			return f.(object)["path"] == "bin/vantare-hub.exe.sha256"
		})
	}, nil)
	if _, err := UI(g); err == nil {
		t.Error("no sidecar: accepted")
	}
	// Un archivo declarado convertido en enlace: Inicio no lee contenidos, pero
	// tampoco da la generación por buena.
	g = fixture(t)
	member := filepath.Join(g, "hub-ui", "locales", "es.pak")
	if err := os.Remove(member); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", filepath.FromSlash(member), filepath.FromSlash(t.TempDir())).CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	if _, err := Inspect(Root(g)); err == nil {
		t.Error("link inside the generation: accepted")
	}
	// Una carpeta .env vacía tampoco se admite.
	g = fixture(t)
	if err := os.Mkdir(filepath.Join(g, "hub-ui", ".env.d"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := UI(g); err == nil {
		t.Error(".env folder: accepted")
	}
	// Un PE de 32 bits, con su huella y su acompañante al día.
	g = fixture(t)
	content, err := os.ReadFile(filepath.Join(g, "bin/vantare-hub.exe"))
	if err != nil {
		t.Fatal(err)
	}
	copy(content[68:], "\x4c\x01")
	sum := fmt.Sprintf("%x", sha256.Sum256(content))
	companion := fmt.Appendf(nil, "%s  vantare-hub.exe\n", sum)
	write(t, filepath.Join(g, "bin/vantare-hub.exe"), content)
	write(t, filepath.Join(g, "bin/vantare-hub.exe.sha256"), companion)
	rewrite(g, func(m object) {
		for _, f := range m["files"].([]any) {
			switch f := f.(object); f["path"] {
			case "bin/vantare-hub.exe":
				f["sha256"] = sum
			case "bin/vantare-hub.exe.sha256":
				f["sha256"] = fmt.Sprintf("%x", sha256.Sum256(companion))
			}
		}
	}, nil)
	if _, err := UI(g); err == nil {
		t.Error("not an x64 executable: accepted")
	}
}
