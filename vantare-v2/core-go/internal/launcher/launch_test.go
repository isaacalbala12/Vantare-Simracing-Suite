package launcher

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"vantare/core/internal/ipc"

	"golang.org/x/sys/windows"
)

// launch arranca, espera y devuelve los argumentos que recibió el ayudante.
func launch(t *testing.T, executable string, args []string) ([]string, error) {
	t.Helper()
	out := filepath.Join(t.TempDir(), "argv.json")
	t.Setenv("VANTARE_ARGV_OUT", out)
	cmd, err := command(executable, args)
	if err != nil {
		return nil, err
	}
	_, err = cmd.Wait()
	check(t, err)
	data, err := os.ReadFile(out)
	if err != nil {
		return nil, err
	}
	var got []string
	check(t, json.Unmarshal(data, &got))
	return got, nil
}

// echoScript reenvía sus argumentos a una copia de este binario.
func echoScript(t *testing.T, root, name string) string {
	t.Helper()
	self, err := os.Executable()
	check(t, err)
	return file(t, root, name, "@echo off\r\n\""+self+"\" helper-argv %*\r\n")
}

// Los .bat y .cmd reciben los argumentos con el escapado de la biblioteca de Rust.
func TestScriptArguments(t *testing.T) {
	for _, name := range []string{"x.cmd", "con espacios (x86)/R&D !^/mi script.bat"} {
		script := echoScript(t, t.TempDir(), name)
		for _, args := range [][]string{
			{},
			{"", "uno dos", `C:\Archivos de programa (x86)\R&D`, "¡ya! !PATH!", "año €"},
			{`a"b`, `"`, `a\"b`, `fin\`, `con espacio\`, `\\s\c`},
			{"uno&echo>INJ", "a|b<c>d^e", "%PATH%", "100%", "%%cd:~,%", "(x)", "a=b;c,d", "tab\there", `#$*+-./:?@\_`},
		} {
			got, err := launch(t, script, args)
			check(t, err)
			if !slices.Equal(got, args) {
				t.Errorf("%s: %q, enviados %q", name, got, args)
			}
		}
		for _, args := range [][]string{{"a\nb"}, {"a\rb"}, {"a\x00b"}} {
			if _, err := launch(t, script, args); err == nil {
				t.Errorf("%q admitido", args)
			}
		}
		if _, err := os.Stat(filepath.Join(filepath.Dir(script), "INJ")); err == nil {
			t.Error("se ejecutó otra orden")
		}
	}
}

// Windows ignora puntos y espacios finales: el script sigue siéndolo.
func TestScriptAliasesAreScripts(t *testing.T) {
	script := echoScript(t, t.TempDir(), "x.bat")
	for _, path := range []string{script, script + ".", script + " ", script + ". ."} {
		if !IsExecutable(path) {
			continue
		}
		args := []string{"uno&echo>INJ"}
		got, err := launch(t, path, args)
		if err != nil {
			t.Error(err)
		}
		if _, statErr := os.Stat(filepath.Join(filepath.Dir(script), "INJ")); statErr == nil || !slices.Equal(got, args) {
			t.Errorf("%q: %q inyectado=%v", path, got, statErr == nil)
		}
	}
}

// Se arranca el archivo revisado, sin probar extensiones.
func TestLaunchesExactlyTheReviewedFile(t *testing.T) {
	for _, neighbour := range []string{"app.bat", "app.cmd", "app.exe", "app.com"} {
		root := t.TempDir()
		marker := filepath.Join(root, "OTRO")
		file(t, root, neighbour, "@echo off\r\necho x>\""+marker+"\"\r\n")
		app := filepath.Join(root, "app")
		content, err := os.ReadFile(helperCopy(t, root))
		check(t, err)
		check(t, os.WriteFile(app, content, 0o755))
		got, err := launch(t, app, []string{"helper-argv", "a b"})
		check(t, err)
		if _, err := os.Stat(marker); err == nil || !slices.Equal(got, []string{"a b"}) {
			t.Error(neighbour, got)
		}
		// Si el archivo revisado no arranca, no se sustituye por el vecino.
		check(t, os.WriteFile(app, []byte("no es un programa"), 0o755))
		if _, err := launch(t, app, nil); err == nil {
			t.Error(neighbour, "arrancó algo")
		}
		if _, err := os.Stat(marker); err == nil {
			t.Error(neighbour, "arrancó el vecino")
		}
	}
}

// La app arranca en su carpeta, sin consola y fuera del Job.
func TestLaunchEnvironment(t *testing.T) {
	root := t.TempDir()
	app := helperCopy(t, root)
	out := filepath.Join(t.TempDir(), "cwd")
	t.Setenv("VANTARE_ARGV_OUT", out)
	process, err := command(app, []string{"helper-cwd"})
	check(t, err)
	_, err = process.Wait()
	check(t, err)
	dir, err := os.ReadFile(out)
	check(t, err)
	if !equalASCII(string(dir), filepath.Clean(root)) {
		t.Error("carpeta de trabajo", string(dir), root)
	}
	if productFlags != windows.CREATE_NO_WINDOW|windows.CREATE_BREAKAWAY_FROM_JOB {
		t.Errorf("banderas %#x", productFlags)
	}
	// Y son las que se usan: una combinación imposible no arranca nada.
	previous := createFlags
	t.Cleanup(func() { createFlags = previous })
	createFlags = windows.CREATE_NEW_CONSOLE | windows.DETACHED_PROCESS
	if _, err := command(app, []string{"helper-exit", "0"}); err == nil {
		t.Error("ignora las banderas")
	}
}

// Lo que se revisa y se ejecuta para cada app.
func TestEffectiveCommand(t *testing.T) {
	found := &Discovery{SteamExecutable: `C:\s\steam.exe`, Apps: []Detected{
		{ID: "lmu", Executable: `C:\g\LMU.exe`}, {ID: "discord", Executable: `C:\d\update.EXE`}, {ID: "obs", Executable: `C:\o\obs64.exe`}}}
	for name, c := range map[string]struct {
		app, program string
		args         []string
		override     *List[string]
		want         []string
		steam        bool
	}{
		"steam":                  {app: "lmu", program: `C:\s\steam.exe`, args: []string{"-a"}, want: []string{"-applaunch", "2399420", "-a"}, steam: true},
		"discord sin argumentos": {app: "discord", program: `C:\d\update.EXE`, want: []string{"--processStart", "Discord.exe"}},
		"discord con ellos":      {app: "discord", program: `C:\d\update.EXE`, args: []string{"-x"}, want: []string{"-x"}},
		"el paso manda":          {app: "obs", program: `C:\o\obs64.exe`, args: []string{"-a"}, override: &List[string]{"-b"}, want: []string{"-b"}},
		"sin argumentos":         {app: "obs", program: `C:\o\obs64.exe`, want: []string{}},
	} {
		program, args, steam, err := effectiveCommand(&App{ID: c.app, Args: c.args}, &Step{ArgsOverride: c.override}, found)
		if err != nil || program != c.program || !slices.Equal(args, c.want) || steam != c.steam {
			t.Error(name, program, args, steam, err)
		}
	}
	if _, _, _, err := effectiveCommand(&App{ID: "lmu"}, &Step{}, &Discovery{Apps: found.Apps}); err == nil {
		t.Error("juego sin Steam")
	}
}

// Ni Steam ni el juego que abre son nuestros.
func TestSteamAndItsGameAreNeverOwned(t *testing.T) {
	root := t.TempDir()
	steam := helperCopy(t, t.TempDir())
	game := filepath.Join(root, "LMU.exe")
	content, err := os.ReadFile(steam)
	check(t, err)
	check(t, os.WriteFile(game, content, 0o755))
	r, document, profile := fixture(false)
	found := &Discovery{SteamExecutable: steam, Apps: []Detected{{ID: "lmu", Executable: game}}}
	// El juego aparece cuando Steam ya se ha lanzado y ha salido con 0.
	running := make(chan uint32, 1)
	go func() {
		time.Sleep(time.Second)
		running <- uint32(external(t, game).Process.Pid)
	}()
	pid, err := r.launch(document.app("lmu"), &Step{AppID: "lmu"}, &profile, found, 0)
	check(t, err)
	if want := <-running; pid != want || alive(t, r.processes, profile.ID) {
		t.Fatal("Steam o el juego constan como propios", pid, want)
	}
}

// Confiar solo desde el editor y nunca mientras se cancela.
func TestTrustNeedsTheEditorAndALiveChain(t *testing.T) {
	r, _, _ := fixture(true)
	chain := &Chain{run: r}
	r.pending.open(&question{id: 1, actions: []ipc.LauncherAction{ipc.LauncherActionTrust, ipc.LauncherActionCancel}, clock: func() time.Duration { return 0 }})
	if err := chain.AnswerChecked(1, ipc.LauncherActionTrust); err != ErrTrustRequiresEditor {
		t.Fatal(err)
	}
	r.cancel.Cancel()
	if err := chain.AnswerReviewed(1); err != ErrStaleQuestion {
		t.Fatal("confió mientras se cancelaba", err)
	}
}

// Un nombre real acabado en punto o espacio no es el que Windows abriría sin
// `\\?\`: ni se le quita el prefijo ni se arranca.
func TestNamesThatWindowsWouldRewrite(t *testing.T) {
	root, err := Canonicalize(t.TempDir())
	check(t, err)
	content, err := os.ReadFile(helperCopy(t, t.TempDir()))
	check(t, err)
	for _, name := range []string{"app.exe.", "app.exe ", "app.bat."} {
		path := root + `\` + name
		check(t, os.WriteFile(path, content, 0o755))
		if got, err := userPath(path); err != nil || got != path {
			t.Errorf("%q: %q %v", name, got, err)
		}
		if got, err := launch(t, path, []string{"helper-argv"}); err == nil {
			t.Errorf("%q arrancó: %q", name, got)
		}
	}
	// En una carpeta así se arranca ese archivo, no el de la carpeta vecina.
	check(t, os.Mkdir(root+`\carpeta.`, 0o755))
	check(t, os.WriteFile(root+`\carpeta.\app.exe`, content, 0o755))
	check(t, os.Mkdir(root+`\carpeta`, 0o755))
	check(t, os.WriteFile(root+`\carpeta\app.exe`, []byte("no es un programa"), 0o755))
	if got, err := userPath(root + `\carpeta.\app.exe`); err != nil || got != root+`\carpeta.\app.exe` {
		t.Error("quitó el prefijo", got, err)
	}
}
