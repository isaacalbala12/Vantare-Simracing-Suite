package supervisor

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
)

func setupConfig(t *testing.T, args ...string) Config {
	t.Helper()
	config, err := parse(args, "bin", "", false)
	if err != nil {
		t.Fatal(err)
	}
	return config
}

// Every consumer is given the same snapshot pipe, once.
func TestSetupSharesOnePipeAndManagesRights(t *testing.T) {
	t.Setenv("VANTARE_NATIVE_DATA_ROOT", t.TempDir())
	for _, tc := range []struct {
		args  []string
		photo string
	}{
		{[]string{"--instancia", "qa", "--engineer", "c.json"}, ""},
		{[]string{"--instancia", "qa", "--engineer", "c.json", "--", "--live", "--pipe", "explicit"}, "explicit"},
	} {
		services, workers, _, err := (Wiring{}).setup(setupConfig(t, tc.args...))
		if err != nil || len(workers) != 0 {
			t.Fatal(workers, err)
		}
		core, overlays, engineer := services[0].Program.Args, services[1].Program.Args, services[len(services)-1].Program.Args
		photo, _ := argValue(core, "--pipe")
		if tc.photo != "" && photo != tc.photo || tc.photo == "" && !strings.HasSuffix(photo, "-qa") {
			t.Fatal(photo)
		}
		pipes := 0
		for _, arg := range core {
			if arg == "--pipe" {
				pipes++
			}
		}
		source, _ := argValue(overlays, "--fuente")
		given, _ := argValue(engineer, "--pipe-name")
		if pipes != 1 || !slices.Contains(core, "--managed-rights") || source != "pipe:"+photo || !slices.Contains(overlays, "--control-stdin") || given != photo {
			t.Fatal(core, overlays, engineer)
		}
		boot := services[0].Bootstrap
		if len(boot) != 4+len(`{"nonce":""}`)+64 || int(boot[0]) != len(boot)-4 || len(services[1].Bootstrap) != 0 {
			t.Fatalf("bootstrap %q", boot)
		}
	}
}

// The resident belongs to the default instance or to an explicit settings file.
func TestSetupResidentPathAndErrors(t *testing.T) {
	data := t.TempDir()
	t.Setenv("VANTARE_NATIVE_DATA_ROOT", data)
	var paths []string
	wiring := Wiring{StartResident: func(path string, profile *string, startup bool, pipe, image string) (Worker, error) {
		if startup {
			t.Error("solo la instancia principal registra el inicio")
		}
		paths = append(paths, path+"|"+pipe[len(pipe)-len("-rights"):]+"|"+image)
		return newWorker(false), nil
	}}
	if _, workers, _, err := wiring.setup(setupConfig(t, "--instancia", "qa")); err != nil || len(workers) != 0 {
		t.Fatal(workers, err)
	}
	explicit := filepath.Join(data, "l.json")
	if _, workers, _, err := wiring.setup(setupConfig(t, "--instancia", "qa", "--launcher-file", explicit)); err != nil || len(workers) != 1 {
		t.Fatal(workers, err)
	}
	if len(paths) != 1 || paths[0] != explicit+"|-rights|"+filepath.Join("bin", "vantare-core.exe") {
		t.Fatal(paths)
	}
	path, err := launcherPath(Config{})
	if err != nil || path != filepath.Join(data, "Vantare", "native", "launcher.json") {
		t.Fatal(path, err)
	}
	if _, err := launcherPath(Config{HasLauncherFile: true, LauncherFile: `\\server\share\l.json`}); err == nil {
		t.Fatal("el Launcher requiere archivo local")
	}
}

func recordingHub(t *testing.T) (string, func(string)) {
	hub := t.TempDir()
	return hub, func(settings string) {
		if err := os.WriteFile(filepath.Join(hub, "hub-settings.json"), []byte(settings), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestRecordingIsOnUnlessTheHubSaysNo(t *testing.T) {
	hub, save := recordingHub(t)
	folder := filepath.Join(hub, "recordings")
	on := []string{"--live", "--series-dir", folder}
	check := func(want []string, args ...string) {
		t.Helper()
		if args == nil {
			args = []string{"--live"}
		}
		if got := recordingArgs(args, hub, folder); !slices.Equal(got, want) {
			t.Fatal(got, want)
		}
	}
	check(on)
	settings := filepath.Join(hub, "hub-settings.json")
	if err := os.Mkdir(settings, 0o700); err != nil {
		t.Fatal(err)
	}
	check(on) // unreadable after its retries
	if err := os.Remove(settings); err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{"{}", "{", "[]", `{"general":{}}`, `{"general":{"grabacion":null}}`, `{"general":{"grabacion":"false"}}`,
		`{"general":{"grabacion":0}}`, `{"general":{"grabacion":true}}`} {
		save(text)
		check(on)
	}
	off := `{"general":{"grabacion":false}}`
	save(off)
	check([]string{"--live"})
	save("\ufeff" + off)
	check([]string{"--live"})
	limit := off + strings.Repeat(" ", 32*1024-len(off))
	save(limit)
	check([]string{"--live"})
	save(limit + " ")
	check(on)
	for _, args := range [][]string{{"--series-dir", "mine"}, {"--replay", "s.lmu.gz"}, {"--replay", "s", "--series-dir", "x"}} {
		for _, text := range []string{off, `{"general":{"grabacion":true}}`} {
			save(text)
			check(args, args...)
		}
	}
}

// ADR 0111: core and Hub are told about one folder; a link or a file is never
// used, and the reason is noted.
func TestInstalledRecordingTellsBothChildren(t *testing.T) {
	base := t.TempDir()
	root, data, outside := filepath.Join(base, "Vantare"), filepath.Join(base, "datos"), filepath.Join(base, "fuera")
	hub := filepath.Join(data, "hub")
	for _, dir := range []string{root, hub, outside} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	var adopted, notes int
	wiring := Wiring{AdoptRecordings: func(string) { adopted++ }, RecordNote: func(_, note string) {
		if strings.Contains(note, "Grabaciones: desactivadas") {
			notes++
		}
	}}
	single := filepath.Join(root, "recordings")
	core, host := wiring.installedRecording(root, data, "foto", []string{"--live"})
	want := []string{"--control-stdin", "--pipe", "foto", "--data-dir", hub,
		"--layout", filepath.Join(data, "Vantare", "native", "layout.json"),
		"--engineer-settings", filepath.Join(data, "Vantare", "native", "engineer.json"),
		"--launcher-file", filepath.Join(data, "Vantare", "native", "launcher.json"),
		"--recordings-dir", single}
	if !slices.Equal(core, []string{"--live", "--series-dir", single}) || !slices.Equal(host, want) || adopted != 1 || notes != 0 {
		t.Fatal(core, host, adopted, notes)
	}
	settings := filepath.Join(hub, "hub-settings.json")
	if err := os.WriteFile(settings, []byte(`{"general":{"grabacion":false}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	core, host = wiring.installedRecording(root, data, "foto", []string{"--live"})
	if !slices.Equal(core, []string{"--live"}) || !slices.Equal(host, want) || adopted != 2 {
		t.Fatal(core, host, adopted)
	}
	if err := os.Remove(settings); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"junction", "file"} {
		if kind == "junction" {
			makeJunction(t, single, outside)
		} else if err := os.WriteFile(single, []byte("not a folder"), 0o600); err != nil {
			t.Fatal(err)
		}
		adopted, notes = 0, 0
		core, host = wiring.installedRecording(root, data, "foto", []string{"--live"})
		if !slices.Equal(core, []string{"--live"}) || !slices.Equal(host, want) || adopted != 0 || notes != 1 {
			t.Fatal(kind, core, host, adopted, notes)
		}
		// Removes the link itself, never what it points at.
		if err := os.Remove(single); err != nil {
			t.Fatal(err)
		}
	}
}

// makeJunction needs no privilege, unlike a symbolic link.
func makeJunction(t *testing.T, link, target string) {
	t.Helper()
	cmd := exec.Command("cmd.exe", "/d", "/c", "mklink", "/J", link, target)
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: noWindow}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("mklink: %v %s", err, out)
	}
}

// Ni los servicios ni el derecho del Engineer que no arrancan dejan sin núcleo.
func TestSetupGoesOnWithoutItsSecondaryParts(t *testing.T) {
	t.Setenv("VANTARE_NATIVE_DATA_ROOT", t.TempDir())
	broken := errors.New("no disponible")
	wiring := Wiring{
		StartHost:       func(HostOptions) (Worker, error) { return nil, broken },
		EngineerAllowed: func(string, string) (func() bool, error) { return nil, broken },
	}
	services, workers, allowed, err := wiring.setup(setupConfig(t, "--instancia", "qa", "--engineer", "c.json"))
	if err != nil || len(services) != 3 || len(workers) != 0 || allowed != nil {
		t.Fatal(services, workers, err)
	}
}
