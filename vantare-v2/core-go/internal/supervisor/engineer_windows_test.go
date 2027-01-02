package supervisor

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"vantare/core/internal/ipc"
	"vantare/core/internal/jsonx"
)

const engineerExe = "vantare-engineer.exe"

func engineerDocument(t *testing.T, enabled bool, restart uint64) string {
	t.Helper()
	settings := ipc.DefaultEngineerSettings().V2()
	settings.Enabled, settings.Restart = enabled, restart
	raw, err := jsonx.Marshal(settings)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// Solo un documento v2 válido lo enciende; roto, deja lo que hubiera.
func TestTheEngineerSwitchIsOffUntilSomeoneTurnsItOn(t *testing.T) {
	path := filepath.Join(t.TempDir(), "engineer-2.json")
	wanted := engineerSwitch(path)
	written := time.Now().Add(-time.Hour)
	check := func(text string, want bool) {
		t.Helper()
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		written = written.Add(time.Second)
		if err := os.Chtimes(path, written, written); err != nil {
			t.Fatal(err)
		}
		if got := wanted(); got != want {
			t.Fatalf("%s: %v", text, got)
		}
	}
	if wanted() {
		t.Fatal("sin archivo, encendido")
	}
	on, off := engineerDocument(t, true, 0), engineerDocument(t, false, 0)
	for _, text := range []string{"", "{", "{}", `{"enabled":true}`, on[:len(on)/2], strings.Replace(on, `"version":2`, `"version":1`, 1), off} {
		check(text, false)
	}
	check(on, true)
	check("{", true)
	check(on+strings.Repeat(" ", 64*1024), true)
	// Otro intento: que no una sola vez.
	check(engineerDocument(t, true, 1), false)
	if !wanted() || !wanted() {
		t.Fatal("«Volver a arrancarlo» lo ha dejado apagado")
	}
	check(engineerDocument(t, false, 2), false)
	check(engineerDocument(t, true, 2), true) // encenderlo no es otro intento
	if err := os.Remove(path); err != nil || wanted() {
		t.Fatal("borrado, sigue encendido", err)
	}
}

func (i *installed) engineer(text string) {
	i.t.Helper()
	path := filepath.Join(i.dir, "Vantare", "native", "engineer-2.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		i.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		i.t.Fatal(err)
	}
}

func newInstalledEngineer(t *testing.T) *installed {
	i := newInstalled(t)
	copySelf(t, filepath.Join(filepath.Dir(i.image), engineerExe))
	return i
}

// Instalado corre solo encendido y con derecho, y perder uno u otro lo para sin
// tocar a nadie más.
func TestInstalledEngineerNeedsItsSwitchAndItsRight(t *testing.T) {
	i := newInstalledEngineer(t)
	i.allow("allow")
	// Un v1 que nació encendido no lo enciende.
	i.engineer("{")
	v1 := filepath.Join(i.dir, "Vantare", "native", "engineer.json")
	if err := os.WriteFile(v1, []byte(`{"version":1,"enabled":true,"locale":"es","voice":true,"families":{"fuel":true,"flags":true,"pitstops":true,"laps":true}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	p := i.start(bootToken, accessEnv+"="+i.access)
	i.hub(1)
	core, overlays := i.nth("core", 1), i.nth("overlays", 1)
	never := func(n int, why string) {
		t.Helper()
		time.Sleep(600 * time.Millisecond)
		if len(i.starts("engineer")) != n {
			t.Fatal(why, i.lines(i.log))
		}
	}
	never(0, "corre sin que nadie lo encienda")
	i.engineer(engineerDocument(t, true, 0))
	first := i.nth("engineer", 1)
	native := filepath.Join(i.dir, "Vantare", "native")
	waitFor(t, "argumentos", func() bool { return i.said(i.status, "engineer args=") })
	for _, want := range []string{"--pipe|--cursor|" + filepath.Join(native, "engineer-cursor.json"), "--settings|" + v1,
		"--pipe-name|", "--core-image|" + i.image} {
		if !i.said(i.status, want) {
			t.Fatal("falta", want, i.lines(i.status))
		}
	}
	i.engineer(engineerDocument(t, false, 0))
	if !first.dead(10 * time.Second) {
		t.Fatal("apagarlo no lo paró")
	}
	never(1, "apagado, vuelve")
	i.engineer(engineerDocument(t, true, 0))
	second := i.nth("engineer", 2)
	i.allow("deny")
	if !second.dead(10 * time.Second) {
		t.Fatal("perder el derecho en marcha no lo paró")
	}
	never(2, "sin derecho, vuelve")
	i.allow("allow")
	third := i.nth("engineer", 3)
	if core.dead(0) || overlays.dead(0) || len(i.starts("core")) != 1 || len(i.starts("overlays")) != 1 {
		t.Fatal("se tocaron los demás")
	}
	i.hubExits("0")
	if code := i.exitCode(p); code != 0 || !third.dead(0) {
		t.Fatal(code, i.lines(i.log))
	}
}

// Agotados sus tres reinicios se queda parado hasta que se pide otro intento.
func TestInstalledEngineerGivesUpUntilAskedAgain(t *testing.T) {
	i := newInstalledEngineer(t)
	i.allow("allow")
	i.engineer(engineerDocument(t, true, 0))
	p := i.start(bootToken, accessEnv+"="+i.access, relativeMode+"=crash")
	i.hub(1)
	waitFor(t, "rendido", func() bool { return i.said(i.log, "Engineer: reinicios agotados") })
	time.Sleep(600 * time.Millisecond)
	if got := len(i.starts("engineer")); got != 1+engineerRestarts {
		t.Fatal(got)
	}
	i.engineer(engineerDocument(t, true, 1))
	waitFor(t, "otro intento", func() bool { return len(i.starts("engineer")) == 2*(1+engineerRestarts) })
	i.hubExits("0")
	if code := i.exitCode(p); code != 0 {
		t.Fatal(code, i.lines(i.log))
	}
}

// Un engineer-2.json de antes del efecto de radio sigue encendiéndolo.
func TestTheEngineerSwitchReadsADocumentWithoutRadioEffect(t *testing.T) {
	path := filepath.Join(t.TempDir(), "engineer-2.json")
	old := `{"version":2,"enabled":true,"locale":"es","families":{"fuel":true,"flags":true,"pitstops":true,"laps":true},` +
		`"spotter":true,"strategy":true,"volume":70,"mute_key":"","restart":0}`
	if err := os.WriteFile(path, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	if !engineerSwitch(path)() {
		t.Fatal("apagado")
	}
}
