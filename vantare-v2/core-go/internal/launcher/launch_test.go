package launcher

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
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
