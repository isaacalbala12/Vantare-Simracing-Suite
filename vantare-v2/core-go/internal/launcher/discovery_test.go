package launcher

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
)

func launchable(d Discovery, id string) bool {
	app := d.App(id)
	return app != nil && app.Availability.Launchable
}

func escaped(path string) string { return strings.ReplaceAll(path, `\`, `\\`) }

func TestDiscoveryEvidence(t *testing.T) {
	root := t.TempDir()
	obs := file(t, root, "obs/bin/64bit/OBS64.EXE", "x")
	crew := file(t, root, "crew/CrewChiefV4.exe", "x")
	game := file(t, root, "library/steamapps/common/Le Mans Ultimate/Le Mans Ultimate.exe", "x")
	steam := file(t, root, "steam/steam.exe", "x")
	file(t, root, "steam/steamapps/libraryfolders.vdf", fmt.Sprintf(`"libraryfolders" { "0" { "path" "%s" } }`, escaped(filepath.Join(root, "library"))))
	file(t, root, "library/steamapps/appmanifest_2399420.acf", `"AppState" { "appid" "2399420" "StateFlags" "4" "installdir" "Le Mans Ultimate" }`)
	found := Scan(DefaultDocument().Apps, Sources{
		KnownPaths: []Located{{"obs", filepath.Join(root, "obs")}},
		Registry:   []Located{{"Crew Chief V4", filepath.Join(root, "crew")}, {"MoTeC i2", filepath.Join(root, "missing")}},
		SteamRoots: []string{filepath.Join(root, "steam")},
	})
	if len(found.Warnings) != 0 || found.SteamExecutable != steam || !strings.EqualFold(found.App("obs").Executable, obs) ||
		found.App("crewchief").Executable != crew || found.App("lmu").Executable != game {
		t.Fatal(found)
	}
	if a := found.App("motec").Availability; a != (Availability{Found: true}) {
		t.Fatal("motec", a)
	}
	check(t, os.Remove(game))
	found = Scan(DefaultDocument().Apps, Sources{SteamRoots: []string{filepath.Join(root, "steam")}})
	if a := found.App("lmu").Availability; a != (Availability{Found: true, Installed: true}) {
		t.Fatal("lmu", a)
	}
	if found.App("spotify").Availability != (Availability{}) {
		t.Fatal("spotify")
	}
}

func TestOverridesAndManifestEscape(t *testing.T) {
	root := t.TempDir()
	file(t, root, "known/obs64.exe", "x")
	file(t, root, "steam/steamapps/appmanifest_2399420.acf", `"appid" "2399420" "StateFlags" "4" "installdir" "../../outside"`)
	file(t, root, "outside/LMU.exe", "x")
	document := DefaultDocument()
	gone := filepath.Join(root, "gone.exe")
	document.app("obs").Executable = &gone
	found := Scan(document.Apps, Sources{KnownPaths: []Located{{"obs", filepath.Join(root, "known")}}, SteamRoots: []string{filepath.Join(root, "steam")}})
	if launchable(found, "obs") || launchable(found, "lmu") {
		t.Fatal(found.Apps)
	}
}

func TestOnboardingAcc(t *testing.T) {
	root := t.TempDir()
	file(t, root, "steam/steamapps/libraryfolders.vdf", fmt.Sprintf(`"libraryfolders" { "1" { "path" "%s" } }`, escaped(filepath.Join(root, "segunda"))))
	sources := Sources{SteamRoots: []string{filepath.Join(root, "steam")}}
	for manifest, want := range map[string]bool{
		`"AppState" { "appid" "805550" "StateFlags" "4" "installdir" "ACC" }`: true,
		`"appid" "805550" "StateFlags" "2" "installdir" "ACC"`:                false,
		`"appid" "2399420" "StateFlags" "4"`:                                  false,
		"invalid":                                                             false,
	} {
		file(t, root, "segunda/steamapps/appmanifest_805550.acf", manifest)
		found := Scan(DefaultDocument().Apps, sources)
		if found.OnboardingAccInstalled != want || found.App("acc").Availability.Installed != want {
			t.Error(manifest)
		}
	}
}

func TestSteamBudgetAndRootPreference(t *testing.T) {
	// Crear 20 000 archivos costaba un minuto: se fija el tope y se prueba con uno pequeño.
	if scanBudget != 20_000 {
		t.Fatal(scanBudget)
	}
	scanBudget = 50
	t.Cleanup(func() { scanBudget = 20_000 })
	root := t.TempDir()
	filler := filepath.Join(root, "a", "steamapps", "common")
	check(t, os.MkdirAll(filler, 0o755))
	for i := range scanBudget {
		check(t, os.WriteFile(filepath.Join(filler, fmt.Sprintf("%05d.dat", i)), nil, 0o600))
	}
	file(t, root, "b/steamapps/common/LMU.exe", "x")
	sources := Sources{SteamRoots: []string{filepath.Join(root, "a"), filepath.Join(root, "b")}}
	found := Scan(DefaultDocument().Apps, sources)
	if launchable(found, "lmu") || !slices.ContainsFunc(found.Warnings, func(w string) bool { return strings.Contains(w, "scan truncado") }) {
		t.Fatal(found.Warnings)
	}
	file(t, root, "b/steamapps/appmanifest_2399420.acf", `"AppState" { "appid" "2399420" "StateFlags" "4" "installdir" "Game" }`)
	expected := file(t, root, "b/steamapps/common/Game/LMU.exe", "x")
	if got := Scan(DefaultDocument().Apps, sources); got.App("lmu").Executable != expected {
		t.Fatal(got.App("lmu"))
	}
	file(t, root, "motec/a-child/app.exe", "old")
	primary := file(t, root, "motec/app.exe", "main")
	found = Scan(DefaultDocument().Apps, Sources{KnownPaths: []Located{{"motec", filepath.Join(root, "motec")}}})
	if found.App("motec").Executable != primary {
		t.Fatal("el ejecutable de la raíz manda")
	}
}

func TestShortcutsAndSteamFallback(t *testing.T) {
	root := t.TempDir()
	obs := file(t, root, "Steam/steamapps/common/OBS/bin/64bit/obs64.exe", "x")
	target := file(t, root, "elsewhere/Spotify.exe", "x")
	document := DefaultDocument()
	found := Scan(document.Apps, Sources{SteamRoots: []string{filepath.Join(root, "Steam")}, Shortcuts: []string{target}})
	if found.App("obs").Executable != obs || found.App("spotify").Executable != target {
		t.Fatal(found.Apps)
	}
	missing := filepath.Join(root, "missing", "Spotify.exe")
	document.app("spotify").Executable = &missing
	if launchable(Scan(document.Apps, Sources{Shortcuts: []string{target}}), "spotify") {
		t.Fatal("la ruta manual manda")
	}
}

func TestShortcutScanWarnings(t *testing.T) {
	root := t.TempDir()
	notDir := file(t, root, "not-a-dir", "x")
	var links, warnings []string
	budget := scanBudget
	gather(notDir, 2, &budget, &links, &warnings)
	if len(links) != 0 || len(warnings) == 0 || !strings.Contains(warnings[0], notDir) {
		t.Fatal(warnings)
	}
	for _, name := range []string{"a", "b", "c"} {
		file(t, root, "links/obs studio "+name+".lnk", "x")
	}
	for _, c := range []struct{ budget, already int }{{2, 0}, {scanBudget, linkLimit}} {
		links, warnings = make([]string, c.already), nil
		budget = c.budget
		gather(filepath.Join(root, "links"), 0, &budget, &links, &warnings)
		if len(links) > max(c.already, c.budget) || !slices.ContainsFunc(warnings, func(w string) bool { return strings.Contains(w, "truncad") }) {
			t.Error(len(links), warnings)
		}
	}
}

func hidden(cmd *exec.Cmd) *exec.Cmd {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createNoWindow}
	return cmd
}

func TestSharedShortcutsResolveJunctions(t *testing.T) {
	root := t.TempDir()
	outside := filepath.Clean(t.TempDir())
	// La confianza se fija solo en `trusted`: TEMP puede estar bajo el perfil.
	trustedRoot := filepath.Join(root, "profile")
	for _, name := range []string{"ProgramFiles", "ProgramFiles(x86)", "ProgramW6432", "LOCALAPPDATA", "APPDATA"} {
		t.Setenv(name, "")
	}
	t.Setenv("USERPROFILE", trustedRoot)
	sharedLink := file(t, root, "shared/obs.lnk", "x")
	privateLink := file(t, root, "private.lnk", "x")
	target := file(t, outside, "obs64.exe", "x")
	check(t, os.MkdirAll(trustedRoot, 0o755))
	junction := filepath.Join(trustedRoot, "escape")
	out, err := hidden(exec.Command("cmd.exe", "/c", "mklink", "/J", junction, outside)).CombinedOutput()
	if err != nil {
		t.Fatal(string(out))
	}
	t.Cleanup(func() { _ = os.Remove(junction) })
	roots := []string{filepath.Join(root, "shared")}
	if acceptsTarget(sharedLink, filepath.Join(junction, "obs64.exe"), roots) {
		t.Error("la unión escapa de la raíz de confianza")
	}
	if !acceptsTarget(privateLink, target, roots) {
		t.Error("los enlaces propios se confían")
	}
	if !acceptsTarget(sharedLink, file(t, trustedRoot, "trusted.exe", "x"), roots) {
		t.Error("destino de confianza rechazado")
	}
}

func TestActualShortcutIsReadWithoutRunning(t *testing.T) {
	root := t.TempDir()
	target := helperCopy(t, root)
	obs := filepath.Join(root, "obs64.exe")
	check(t, os.Rename(target, obs))
	link := filepath.Join(root, "OBS Studio.lnk")
	create := hidden(exec.Command(must2(windowsPowerShell()), "-NoProfile", "-NonInteractive", "-Command",
		"$s=(New-Object -ComObject WScript.Shell).CreateShortcut($env:VANTARE_TEST_LINK); $s.TargetPath=$env:VANTARE_TEST_TARGET; $s.Arguments='helper-wait'; $s.Save()"))
	create.Env = append(os.Environ(), "VANTARE_TEST_LINK="+link, "VANTARE_TEST_TARGET="+obs)
	check(t, create.Run())
	original := must2(os.ReadFile(link))
	targets, err := resolveShortcuts([]string{link})
	check(t, err)
	if len(targets) != 1 || must2(Canonicalize(targets[0])) != must2(Canonicalize(obs)) {
		t.Fatal(targets)
	}
	running, err := RunningAll(obs)
	check(t, err)
	if string(must2(os.ReadFile(link))) != string(original) || len(running) != 0 {
		t.Fatal("el enlace se ejecutó o cambió")
	}
	if !launchable(Scan(DefaultDocument().Apps, Sources{Shortcuts: targets}), "obs") {
		t.Fatal("no lanzable")
	}
	if _, err := resolveShortcuts([]string{`\\server\share\OBS.lnk`}); err == nil {
		t.Fatal("red aceptada")
	}
}

func TestSystemSourcesAndOwnIdentity(t *testing.T) {
	self := must2(os.Executable())
	pids, err := RunningAll(self)
	check(t, err)
	if !slices.Contains(pids, uint32(os.Getpid())) {
		t.Fatal("no se reconoce el propio proceso", pids)
	}
	for _, root := range SystemSources().SteamRoots {
		if !filepath.IsAbs(root) {
			t.Error(root)
		}
	}
}
