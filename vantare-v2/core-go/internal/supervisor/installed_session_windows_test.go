package supervisor

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

type installed struct {
	*scenario
	root, image, exit string
}

const bootToken = "0123456789abcdef0123456789abcdef"

func newInstalled(t *testing.T) *installed {
	t.Helper()
	s := newScenario(t)
	i := &installed{scenario: s, root: filepath.Join(s.dir, "install"), image: filepath.Join(s.dir, "bin", "vantare-core.exe"), exit: filepath.Join(s.dir, "hub-exit")}
	for _, dir := range []string{i.root, filepath.Dir(i.image), filepath.Join(i.root, "staging")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	// The launcher takes the Hub from the folder of the core.
	for _, name := range []string{"vantare-core.exe", "vantare-hub.exe"} {
		copySelf(t, filepath.Join(filepath.Dir(i.image), name))
	}
	return i
}

func copySelf(t *testing.T, path string) {
	t.Helper()
	source, err := os.Open(self("").Path)
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	target, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY, 0o700)
	if err != nil {
		t.Fatal(err)
	}
	_, err = io.Copy(target, source)
	if err := errors.Join(err, target.Close()); err != nil {
		t.Fatal(err)
	}
}

func (i *installed) start(token string, env ...string) *launcherProcess {
	i.t.Helper()
	program := self("installed", i.root, i.instance, i.image, i.status)
	cmd := exec.Command(program.Path, program.Args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: noWindow}
	cmd.Env = append(os.Environ(), "VANTARE_NATIVE_DATA_ROOT="+i.dir, "LOCALAPPDATA="+i.dir,
		"VANTARE_BOOT_TOKEN="+token, "VANTARE_TEST_STATUS="+i.status, "VANTARE_TEST_HUB_EXIT="+i.exit)
	cmd.Env = append(cmd.Env, env...)
	log, err := os.OpenFile(i.log, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		i.t.Fatal(err)
	}
	defer log.Close()
	cmd.Stderr = log
	if err := cmd.Start(); err != nil {
		i.t.Fatal(err)
	}
	p := &launcherProcess{cmd, make(chan struct{})}
	go func() {
		defer close(p.done)
		_ = cmd.Wait()
	}()
	i.t.Cleanup(func() {
		_ = cmd.Process.Kill()
		<-p.done
	})
	return p
}

func (i *installed) hub(n int) observed {
	i.t.Helper()
	waitFor(i.t, "Hub\n"+strings.Join(i.lines(i.log), "\n"), func() bool { return len(i.hubLines()) >= n })
	pid, _, _ := strings.Cut(strings.TrimPrefix(i.hubLines()[n-1], "hub pid="), " ")
	var value uint32
	for _, c := range pid {
		value = value*10 + uint32(c-'0')
	}
	return observe(i.t, value)
}

func (i *installed) hubLines() []string {
	var out []string
	for _, line := range i.lines(i.status) {
		if strings.HasPrefix(line, "hub pid=") {
			out = append(out, line)
		}
	}
	return out
}

func (i *installed) hubExits(code string) {
	i.t.Helper()
	if err := os.WriteFile(i.exit, []byte(code), 0o600); err != nil {
		i.t.Fatal(err)
	}
}

func TestInstalledSessionWithTheHub(t *testing.T) {
	t.Run("cerrar la ventana y reabrirla", func(t *testing.T) {
		i := newInstalled(t)
		p := i.start(bootToken)
		first := i.hub(1)
		core, overlays := i.nth("core", 1), i.nth("overlays", 1)
		line := i.hubLines()[0]
		data := filepath.Join(i.dir, "hub")
		for _, want := range []string{"token=" + bootToken, "--control-stdin|--pipe|", "--data-dir|" + data,
			"--recordings-dir|" + filepath.Join(i.root, "recordings")} {
			if !strings.Contains(line, want) {
				t.Fatalf("falta %q en %q", want, line)
			}
		}
		i.hubExits("11")
		if !first.dead(soon()) {
			t.Fatal("el Hub no salió")
		}
		// A second copy asks the running one to open the Hub and leaves.
		if code := i.exitCode(i.start(bootToken)); code != 0 {
			t.Fatal(code)
		}
		second := i.hub(2)
		if core.dead(0) || overlays.dead(0) || len(i.starts("core")) != 1 {
			t.Fatal("reabrir el Hub tocó la sesión")
		}
		i.hubExits("0")
		if code := i.exitCode(p); code != 0 || !second.dead(0) || !core.dead(0) || !overlays.dead(0) {
			t.Fatal(code, i.lines(i.log))
		}
	})
	for _, tc := range []struct {
		name, request, content string
		code                   int
		applied                bool
	}{
		{"salida 10 sin petición", "", "", 0, false},
		{"reinicio pedido", "restart-request", "", 10, false},
		{"actualización pendiente", filepath.Join("staging", "pending.json"), "", 0, true},
		// No se cierra sin más: el lanzador vuelve a abrir Vantare.
		{"actualización cortada", filepath.Join("staging", "pending.json"), "falla", 10, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			i := newInstalled(t)
			p := i.start(bootToken)
			i.hub(1)
			i.nth("core", 1)
			i.nth("overlays", 1)
			if tc.request != "" {
				if err := os.WriteFile(filepath.Join(i.root, tc.request), []byte(tc.content), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			i.hubExits("10")
			if code := i.exitCode(p); code != tc.code {
				t.Fatal(code, i.lines(i.log))
			}
			if i.said(i.status, "applied") != tc.applied {
				t.Fatal("aplicación de la actualización")
			}
			if _, err := os.Stat(filepath.Join(i.root, "restart-request")); err == nil {
				t.Fatal("la petición de reinicio no se consumió")
			}
		})
	}
	// La que dejó un cierre forzado no relanza en el siguiente cierre normal.
	t.Run("petición de reinicio de otra sesión", func(t *testing.T) {
		i := newInstalled(t)
		request := filepath.Join(i.root, "restart-request")
		if err := os.WriteFile(request, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		p := i.start(bootToken)
		i.hub(1)
		i.nth("core", 1)
		i.nth("overlays", 1)
		i.hubExits("10")
		if code := i.exitCode(p); code != 0 {
			t.Fatal(code, i.lines(i.log))
		}
	})
	for _, token := range []string{"", "0123456789ABCDEF0123456789ABCDEF"} {
		t.Run("token inválido "+token, func(t *testing.T) {
			i := newInstalled(t)
			if code := i.exitCode(i.start(token)); code != 1 || !i.said(i.log, "Token de arranque inválido") || len(i.starts("core")) != 0 {
				t.Fatal(code, i.lines(i.log))
			}
		})
	}
}

// El envío de diagnóstico que no acaba a tiempo se corta sin perder la
// actualización que se pidió aplicar al reiniciar.
func TestAHalfSentDiagnosticDoesNotLoseTheUpdate(t *testing.T) {
	// El lanzador busca los servicios junto a su propio ejecutable.
	services := filepath.Join(filepath.Dir(self("").Path), servicesExe)
	copySelf(t, services)
	t.Cleanup(func() {
		if err := os.Remove(services); err != nil {
			t.Log(err)
		}
	})
	i := newInstalled(t)
	p := i.start(bootToken, diagnosticsEnv+"=1")
	i.hub(1)
	i.nth("core", 1)
	i.nth("overlays", 1)
	waitFor(t, "diagnóstico", func() bool { return i.said(i.status, "envío a medias") })
	if err := os.WriteFile(filepath.Join(i.root, "staging", "pending.json"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	i.hubExits("10")
	if code := i.exitCode(p); code != 0 || !i.said(i.status, "applied") {
		t.Fatal(code, i.lines(i.log))
	}
}
