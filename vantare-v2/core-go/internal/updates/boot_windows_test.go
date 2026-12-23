package updates

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// Las sesiones de mentira son copias de este mismo ejecutable de prueba en
// generations/<id>/bin/vantare.exe: sin ventanas ni producto.
func TestMain(m *testing.M) {
	if mode := os.Getenv("VANTARE_FAKE_MOTOR"); mode != "" {
		os.Exit(fakeMotor(mode))
	}
	if len(os.Args) > 5 && os.Args[1] == "--apply-session" {
		os.Exit(applySession(os.Args[2], os.Args[3], os.Args[4], os.Args[5]))
	}
	if len(os.Args) > 1 && os.Args[1] == "--stay" {
		time.Sleep(time.Minute)
		os.Exit(0)
	}
	if len(os.Args) > 3 && os.Args[1] == "--session" {
		os.Exit(fakeSession(os.Args[3]))
	}
	if len(os.Args) > 3 && os.Args[1] == "--check-session" {
		os.Exit(checkSession(os.Args[3]))
	}
	os.Exit(run(m))
}

func run(m *testing.M) int {
	// Junto a las instalaciones de prueba, para poder enlazarla.
	directory, err := os.MkdirTemp(os.Getenv("GOTMPDIR"), "vantare-updates-")
	if err == nil {
		sessionImage, err = copySelf(directory)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	code := m.Run()
	if err := os.RemoveAll(directory); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return code
}

// checkSession atiende --session con esta copia como imagen instalada.
func checkSession(root string) int {
	installer := &Installer{
		Engine: &engine{view: Installed{
			Generation: firstGeneration, Data: filepath.Join(root, "generations", firstGeneration, "data"),
			Version: installedVersion, Channel: "beta", Engine: 2,
		}},
		Channel: "beta",
		Session: func(root string, args []string, bin string) (int, error) {
			fmt.Print(strings.Join(append([]string{root, bin}, args...), "\n"))
			return 7, nil
		},
	}
	code, err := installer.Run([]string{"--session", "-Root", root})
	if err != nil {
		fmt.Print(err)
	}
	return code
}

// fakeSession ejecuta la siguiente orden de root/script.
func fakeSession(root string) int {
	raw, err := os.ReadFile(filepath.Join(root, "script"))
	if err != nil {
		return 90
	}
	step, rest, _ := strings.Cut(string(raw), " ")
	if err := os.WriteFile(filepath.Join(root, "script"), []byte(rest), 0o600); err != nil {
		return 91
	}
	environment := strings.Join([]string{
		strings.Join(os.Args[1:], " "), os.Getenv("VANTARE_BETA_ROOT"), os.Getenv("VANTARE_NATIVE_DATA_ROOT"),
		os.Getenv("VANTARE_APPEARANCE_FILE"), os.Getenv("VANTARE_INTERACTIVE_STARTUP"), os.Getenv("VANTARE_BACKGROUND_STARTUP"),
	}, "\n")
	if err := os.WriteFile(filepath.Join(root, "seen"), []byte(environment), 0o600); err != nil {
		return 92
	}
	token := os.Getenv("VANTARE_BOOT_TOKEN")
	publish := func(value string) {
		if err := os.WriteFile(filepath.Join(root, "session-ready"), []byte(value), 0o600); err != nil {
			os.Exit(93)
		}
	}
	switch step {
	case "open", "open10":
		publish(token)
		// Sigue viva hasta que la raíz la haya confirmado, como una sesión real.
		for range 500 {
			if _, err := os.Stat(filepath.Join(root, "boot-pending.json")); errors.Is(err, os.ErrNotExist) {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		if step == "open10" {
			return 10
		}
		return 0
	case "ok":
		return 0
	case "restart":
		return 10
	case "die":
		publish("otro arranque")
		return 1
	case "hang", "wrong-token":
		if step == "wrong-token" {
			publish(strings.Repeat("0", len(token)))
		}
		time.Sleep(time.Minute)
		return 94
	}
	return 1
}

// sessionImage es una copia de la prueba; cada instalación la enlaza. La propia
// prueba no sirve: un enlace a un ejecutable en marcha no se puede borrar.
var sessionImage string

func copySelf(directory string) (string, error) {
	self, err := os.Executable()
	if err != nil {
		return "", err
	}
	source, err := os.Open(self)
	if err != nil {
		return "", err
	}
	defer source.Close()
	target := filepath.Join(directory, "session.exe")
	copied, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY, 0o700)
	if err != nil {
		return "", err
	}
	_, err = io.Copy(copied, source)
	return target, errors.Join(err, copied.Close())
}

func (i installation) executable(t *testing.T, generation string) string {
	t.Helper()
	target := i.path("generations", generation, "bin", "vantare.exe")
	if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(sessionImage, target); err != nil {
		t.Fatal(err)
	}
	return target
}

func bootable(t *testing.T, script string) installation {
	t.Helper()
	i := install(t)
	i.executable(t, firstGeneration)
	write(t, i.path("script"), []byte(script))
	i.confirmWait, i.stopWait = 20*time.Second, 100*time.Millisecond
	return i
}

// trial deja una generación nueva por confirmar sobre la que había.
func (i installation) trial(t *testing.T) {
	t.Helper()
	next := strings.Repeat("b", 32)
	i.executable(t, next)
	i.engine.previous = i.engine.view
	i.engine.view.Generation, i.engine.view.Version = next, nextVersion
	write(t, i.path("boot-pending.json"), []byte("{}"))
}

func (i installation) launch(args ...string) (int, error) {
	return i.Run(append([]string{"--root", "-Root", i.root}, args...))
}

func (i installation) left(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile(i.path("script"))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestLauncherStartsTheActiveSession(t *testing.T) {
	for _, tc := range []struct {
		background []string
		startup    string
	}{{nil, "1\n"}, {[]string{"--background"}, "\n1"}} {
		i := bootable(t, "ok")
		write(t, i.path("hub-ready"), []byte("viejo"))
		write(t, i.path("session-ready"), []byte("viejo"))
		if code, err := i.launch(tc.background...); code != 0 || err != nil {
			t.Fatal(code, err)
		}
		requireAbsent(t, i.path("hub-ready"))
		requireAbsent(t, i.path("session-ready"))
		seen, err := os.ReadFile(i.path("seen"))
		if err != nil {
			t.Fatal(err)
		}
		data := i.path("generations", firstGeneration, "data")
		args := strings.Join(append([]string{"--session", "-Root", i.root}, tc.background...), " ")
		want := strings.Join([]string{args, i.root, data, filepath.Join(data, "hub", "appearance.json"), tc.startup}, "\n")
		if string(seen) != want {
			t.Fatalf("%q\n%q", seen, want)
		}
		if !slices.Equal(i.engine.calls, []string{"recover", "register"}) {
			t.Fatal(i.engine.calls)
		}
	}
}

func TestLauncherExitCodes(t *testing.T) {
	for _, tc := range []struct {
		script string
		code   int
		fails  bool
		left   string
	}{
		{"ok resto", 0, false, "resto"},
		{"die resto", 1, false, "resto"},
		{"restart ok resto", 0, false, "resto"},
		{"restart restart restart resto", 1, true, "resto"},
	} {
		i := bootable(t, tc.script)
		code, err := i.launch()
		if code != tc.code || (err != nil) != tc.fails || i.left(t) != tc.left {
			t.Errorf("%q: %d %v %q", tc.script, code, err, i.left(t))
		}
	}
}

func TestLauncherConfirmsOrRollsBack(t *testing.T) {
	for _, tc := range []struct {
		name, script string
		confirm      error
		rejected     []bool
		version      string
		code         int
	}{
		{name: "abre", script: "open", version: nextVersion},
		{name: "abre y reinicia", script: "open10 ok", version: nextVersion},
		{name: "sale sin abrir", script: "die ok", rejected: []bool{true}, version: installedVersion},
		{name: "no abre a tiempo", script: "hang ok", rejected: []bool{false}, version: installedVersion},
		{name: "publica otro token", script: "wrong-token ok", rejected: []bool{false}, version: installedVersion},
		{name: "no se puede confirmar", script: "open ok", confirm: errors.New("cerrojo"), rejected: []bool{false}, version: installedVersion},
	} {
		t.Run(tc.name, func(t *testing.T) {
			i := bootable(t, tc.script)
			i.trial(t)
			i.engine.errConfirm = tc.confirm
			if strings.HasPrefix(tc.script, "hang") || strings.HasPrefix(tc.script, "wrong") {
				i.confirmWait = 300 * time.Millisecond
			}
			var signals []string
			i.Signal = func(kind, instance string) error {
				signals = append(signals, kind+" "+instance)
				return nil
			}
			start := time.Now()
			code, err := i.launch()
			if code != tc.code || err != nil {
				t.Fatal(code, err)
			}
			if time.Since(start) > 30*time.Second {
				t.Fatal("esperó a una sesión colgada")
			}
			if !slices.Equal(i.engine.rejected, tc.rejected) || i.engine.view.Version != tc.version {
				t.Fatal(i.engine.rejected, i.engine.view.Version)
			}
			if tc.rejected != nil && !slices.Equal(signals, []string{"launcher-stop native-beta"}) {
				t.Fatal(signals)
			}
			requireAbsent(t, i.path("boot-pending.json"))
		})
	}
}

// Con la anterior ocupada el motor no toca nada: ese arranque termina sin
// reintentar en bucle y el siguiente llega a la versión anterior.
func TestLauncherRollsBackAtTheNextStartAfterAFailedRollback(t *testing.T) {
	i := bootable(t, "die die ok resto")
	i.trial(t)
	i.engine.restored, i.engine.errRollback = true, errors.New("ocupada")
	if code, err := i.launch(); code != 1 || err == nil || !slices.Contains(i.engine.calls, "repair") {
		t.Fatal(code, err, i.engine.calls)
	}
	if i.left(t) != "die ok resto" || i.engine.view.Version != nextVersion {
		t.Fatal(i.left(t), i.engine.view.Version)
	}
	i.engine.errRollback = nil
	if code, err := i.launch(); code != 0 || err != nil {
		t.Fatal(code, err)
	}
	if i.left(t) != "resto" || i.engine.view.Version != installedVersion {
		t.Fatal(i.left(t), i.engine.view.Version)
	}
	requireAbsent(t, i.path("boot-pending.json"))
}

func TestLauncherAsksForRepair(t *testing.T) {
	// Sin versión a la que volver.
	i := bootable(t, "die")
	i.trial(t)
	i.engine.restored = false
	if code, err := i.launch(); code != 1 || err == nil || !slices.Contains(i.engine.calls, "repair") {
		t.Fatal(code, err, i.engine.calls)
	}
	// El lanzador raíz no se puede recuperar.
	i = bootable(t, "ok")
	i.engine.errRecover = errors.New("lanzador")
	if code, err := i.launch(); code != 1 || err == nil || !slices.Contains(i.engine.calls, "repair") || i.left(t) != "ok" {
		t.Fatal(code, err, i.engine.calls)
	}
}

func TestLauncherRollsBackASessionThatCannotStart(t *testing.T) {
	i := bootable(t, "ok")
	i.trial(t)
	if err := os.Remove(i.path("generations", strings.Repeat("b", 32), "bin", "vantare.exe")); err != nil {
		t.Fatal(err)
	}
	if code, err := i.launch(); code != 0 || err != nil || !slices.Equal(i.engine.rejected, []bool{true}) {
		t.Fatal(code, err, i.engine.rejected)
	}
}

func TestLauncherAppliesPendingAndDropsABadOne(t *testing.T) {
	verify, key := authority(t)
	offer := hubOffer(nextVersion, []byte("zip"))
	for _, archive := range []string{"zip", "zop"} {
		i := bootable(t, "open")
		i.Feed = Feed{verify: verify}
		i.executable(t, strings.Repeat("b", 32))
		pending := i.path("staging", "pending.json")
		write(t, pending, envelope(t, key, encode(t, offer)))
		write(t, i.path("staging", offer.SHA256+".zip"), []byte(archive))
		if code, err := i.launch(); code != 0 || err != nil {
			t.Fatal(code, err)
		}
		requireAbsent(t, pending)
		want := installedVersion
		if archive == "zip" {
			want = nextVersion
		}
		if i.engine.view.Version != want {
			t.Fatal(archive, i.engine.view.Version)
		}
	}
}

func TestSecondLauncherOnlyAsksToOpenTheHub(t *testing.T) {
	i := bootable(t, "ok")
	held, err := ExclusiveFile(i.path(".bootstrap.lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	var signals []string
	i.Signal = func(kind, instance string) error {
		signals = append(signals, kind+" "+instance)
		return errors.New("nadie escucha")
	}
	if code, err := i.launch(); code != 0 || err != nil || i.left(t) != "ok" {
		t.Fatal(code, err)
	}
	if !slices.Equal(signals, []string{"launcher-open-hub native-beta"}) || len(i.engine.calls) != 0 {
		t.Fatal(signals, i.engine.calls)
	}
}

func TestRegistrationWarningIsPublishedAndCleared(t *testing.T) {
	i := bootable(t, "ok")
	i.engine.errRegistration = errors.New("registro denegado")
	if code, err := i.launch(); code != 0 || err != nil {
		t.Fatal(code, err)
	}
	raw, err := os.ReadFile(i.path("registration-status.json"))
	if err != nil || !strings.Contains(string(raw), `"state": "warning"`) || !strings.Contains(string(raw), "registro denegado") {
		t.Fatalf("%s %v", raw, err)
	}
	i.engine.errRegistration = nil
	write(t, i.path("script"), []byte("ok"))
	if code, err := i.launch(); code != 0 || err != nil {
		t.Fatal(code, err)
	}
	requireAbsent(t, i.path("registration-status.json"))
}

// ready_marker_must_match_this_boot_token_and_clear_before_spawn y
// failed_ready_child_is_reaped_before_rollback
func TestReadyNeedsThisTokenAndALiveChild(t *testing.T) {
	root := t.TempDir()
	alive := &child{done: make(chan struct{})}
	for marker, want := range map[string]bool{"aabb": true, "aabbcc": false, "aa": false, "": false, "\xff": false, "ccdd": false} {
		write(t, filepath.Join(root, "session-ready"), []byte(marker))
		start := time.Now()
		if got := ready(root, alive, "aabb", 100*time.Millisecond); got != want {
			t.Errorf("%q: %t", marker, got)
		}
		if !want && time.Since(start) < 100*time.Millisecond {
			t.Errorf("%q: no esperó", marker)
		}
	}
	write(t, filepath.Join(root, "session-ready"), []byte("aabb"))
	close(alive.done)
	if ready(root, alive, "aabb", time.Second) {
		t.Fatal("aceptó una sesión ya salida")
	}
}

// Los artefactos de una renovación interrumpida se retiran; lo ajeno se queda.
func TestCleanupLaunchers(t *testing.T) {
	root := t.TempDir()
	id := strings.Repeat("A", 32)
	gone := []string{"Vantare.exe.old", "Vantare-" + id + ".old", "launcher-" + strings.Repeat("a", 32) + ".tmp"}
	kept := []string{"Vantare.exe", "Vantare-x.old", "launcher-ab.tmp", "otro.old"}
	for _, name := range append(slices.Clone(gone), kept...) {
		write(t, filepath.Join(root, name), nil)
	}
	if err := cleanupLaunchers(root); err != nil {
		t.Fatal(err)
	}
	for _, name := range gone {
		requireAbsent(t, filepath.Join(root, name))
	}
	for _, name := range kept {
		if _, err := os.Stat(filepath.Join(root, name)); err != nil {
			t.Error(err)
		}
	}
}

func TestRunRejectsBadArguments(t *testing.T) {
	i := install(t)
	for _, args := range [][]string{
		{"--root"}, {"--root", "-Root", "relativa"}, {"--root", "-root", i.root},
		{"--root", "-Root", i.root, "--otro"}, {"--root", "-Root", i.root, "--background", "x"}, {"--otro", "-Root", i.root},
	} {
		if code, err := i.Run(args); code != 1 || err == nil {
			t.Errorf("%q", args)
		}
	}
	if len(i.engine.calls) != 0 {
		t.Fatal(i.engine.calls)
	}
}

// El canal nombra la instancia: nightly nunca señala a beta.
func TestEachChannelHasItsOwnInstance(t *testing.T) {
	for channel, want := range map[string]string{"beta": "native-beta", "nightly": "native-nightly"} {
		if got := (&Installer{Channel: channel}).instance(); got != want {
			t.Error(got)
		}
	}
}

func TestSessionChecksItsGenerationAndData(t *testing.T) {
	i := install(t)
	i.Session = func(string, []string, string) (int, error) { t.Fatal("arrancó"); return 0, nil }
	write(t, i.path("generations", firstGeneration, "bin", "vantare.exe"), []byte("otra imagen"))
	args := []string{"--session", "-Root", i.root}
	if code, err := i.Run(args); code != 1 || err == nil || !strings.Contains(err.Error(), "generación activa") {
		t.Fatal(code, err)
	}
	// Una copia de la prueba instalada como generación activa sí arranca.
	if err := os.Remove(i.path("generations", firstGeneration, "bin", "vantare.exe")); err != nil {
		t.Fatal(err)
	}
	image := i.executable(t, firstGeneration)
	data := i.engine.view.Data
	for _, tc := range []struct {
		data string
		code int
		out  string
	}{
		{i.root, 1, "Raíz de datos de sesión incompatible"},
		{data, 7, strings.Join([]string{
			i.root, filepath.Dir(image), "--instancia", "native-beta",
			"--launcher-file", filepath.Join(data, "Vantare", "native", "launcher.json"),
			"--", "--live", "--", "--start-hidden",
		}, "\n")},
	} {
		cmd := exec.Command(image, "--check-session", "-Root", i.root)
		cmd.Env = append(os.Environ(), "VANTARE_NATIVE_DATA_ROOT="+tc.data)
		out, err := cmd.Output()
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != tc.code || string(out) != tc.out {
			t.Fatalf("%v %q", err, out)
		}
	}
}

// Ocupado avisa y sale: ni vuelta atrás ni oferta de reparar.
func TestLauncherOnlyWarnsWhenSomethingIsBusy(t *testing.T) {
	i := bootable(t, "open resto")
	i.trial(t)
	i.engine.errRecover = ErrBusy
	warned := 0
	i.NotifyBusy = func() error { warned++; return nil }
	code, err := i.launch()
	if code != 1 || !errors.Is(err, ErrBusy) || warned != 1 {
		t.Fatal(code, err, warned)
	}
	if slices.Contains(i.engine.calls, "repair") || slices.Contains(i.engine.calls, "rollback") {
		t.Fatal(i.engine.calls)
	}
	if i.left(t) != "open resto" {
		t.Fatal("arrancó la sesión:", i.left(t))
	}
}
