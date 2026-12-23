package updates

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"golang.org/x/sys/windows"
)

// Registro y accesos con el contexto aislado de las pruebas de Rust: claves bajo
// HKCU\Software\VantareInstallerMatrix\<id> (se borran al acabar) y carpetas
// bajo D:\VantareServer\qa, que la build TEST exige.
func TestEngineRegistrationAndAutostart(t *testing.T) {
	realMotor(t)
	const area = `D:\VantareServer\qa`
	if _, err := os.Stat(area); err != nil {
		t.Skip("sin " + area)
	}
	id := randomID()
	base := filepath.Join(area, "isa-3049-motor", id)
	key := `HKCU\Software\VantareInstallerMatrix\` + id
	reg := func(args ...string) (string, error) {
		cmd := exec.Command("reg.exe", args...)
		cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	for _, folder := range []string{"local", "shell/Programs", "shell/DesktopDirectory", "shell/Startup"} {
		if err := os.MkdirAll(filepath.Join(base, folder), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		if out, err := reg("delete", key, "/f"); err != nil {
			t.Log("sin claves que borrar:", out)
		}
		if err := os.RemoveAll(base); err != nil {
			t.Error(err)
		}
	})
	context := filepath.Join(base, "context.json")
	write(t, context, encode(t, map[string]string{
		"localAppData":   filepath.Join(base, "local"),
		"registryPrefix": `Software\VantareInstallerMatrix\` + id,
		"shellRoot":      filepath.Join(base, "shell"),
	}))
	t.Setenv("VANTARE_INSTALLER_QA_CONTEXT", context)
	p := installBuild(t, filepath.Join(base, "root"), newBuild(t, installedVersion, goBuild, nil), 0)
	motor := Motor{}

	if err := motor.SyncRegistration(p.root); err != nil {
		t.Fatal(err)
	}
	registry := func() string {
		out, err := reg("query", key, "/s")
		if err != nil {
			t.Fatal(out, err)
		}
		return out
	}
	if out := registry(); !strings.Contains(out, "DisplayVersion") || !strings.Contains(out, installedVersion) || strings.Contains(out, "--background") {
		t.Fatal(out)
	}
	if enabled, known, err := motor.Autostart(p.root); enabled || known || err != nil {
		t.Fatal(enabled, known, err)
	}
	for _, want := range []bool{true, false} {
		if err := motor.SetAutostart(p.root, want); err != nil {
			t.Fatal(err)
		}
		if enabled, known, err := motor.Autostart(p.root); enabled != want || !known || err != nil {
			t.Fatal(want, enabled, known, err)
		}
		links, err := filepath.Glob(filepath.Join(base, "shell", "Startup", "*.lnk"))
		if err != nil {
			t.Fatal(err)
		}
		if on := len(links) > 0 || strings.Contains(registry(), "--background"); on != want {
			t.Fatal(want, links, registry())
		}
	}
}
