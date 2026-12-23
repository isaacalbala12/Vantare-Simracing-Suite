package supervisor

// El Relative es opcional: con programas falsos, nada de lo que le pase para
// Vantare, cambia el código de salida ni impide actualizar.

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

const (
	relativeExe  = "vantare-relativo.exe"
	relativeMode = "VANTARE_TEST_RELATIVE"
)

// relativeHelper is this binary copied as vantare-relativo.exe.
func relativeHelper() {
	status := os.Getenv("VANTARE_TEST_STATUS")
	note(status, fmt.Sprintf("relative pid=%d", os.Getpid()))
	note(status, "relative args="+strings.Join(os.Args[1:], "|"))
	switch os.Getenv(relativeMode) {
	case "exit0":
		os.Exit(0)
	case "crash":
		os.Exit(3)
	case "hang":
		hang()
	}
	drainStdin()
	note(status, "closed relative")
	os.Exit(0)
}

func TestNothingTheRelativeDoesReachesTheSession(t *testing.T) {
	// starts is how many processes the fake leaves behind; said, the log line
	// that tells the mode has played out.
	modes := []struct {
		mode, said string
		starts     int
	}{
		{"eof", "Relative en marcha", 1},
		{"exit0", "Relative salió: no se reinicia", 1},
		{"crash", "Relative: reinicios agotados", 3},
		{"missing", "Relative: reinicios agotados", 0},
		{"hang", "Relative en marcha", 1},
	}
	for _, m := range modes {
		for _, ending := range []string{"normal", "núcleo caído", "actualización"} {
			t.Run(m.mode+"/"+ending, func(t *testing.T) {
				i := newInstalled(t) // antes de Parallel: numera los escenarios
				t.Parallel()
				if m.mode != "missing" {
					copySelf(t, filepath.Join(filepath.Dir(i.image), relativeExe))
				}
				p := i.start(bootToken, "VANTARE_RELATIVE_ENGINE=nuevo", relativeMode+"="+m.mode)
				hub, core, overlays := i.hub(1), i.nth("core", 1), i.nth("overlays", 1)
				var relative []observed
				if m.mode == "eof" || m.mode == "hang" {
					relative = append(relative, i.nth("relative", 1))
				}
				waitFor(t, m.said+"\n"+strings.Join(i.lines(i.log), "\n"), func() bool { return i.said(i.log, m.said) })
				if hub.dead(0) || core.dead(0) || overlays.dead(0) || len(i.starts("core"))+len(i.starts("overlays")) != 2 || len(i.hubLines()) != 1 {
					t.Fatal("el Relative tocó la sesión", i.lines(i.log))
				}
				switch ending {
				case "núcleo caído":
					core.kill(t)
					core = i.nth("core", 2)
				case "actualización":
					if err := os.WriteFile(filepath.Join(i.root, "staging", "pending.json"), nil, 0o600); err != nil {
						t.Fatal(err)
					}
				}
				i.hubExits("10")
				if code := i.exitCode(p); code != 0 {
					t.Fatal("código", code, i.lines(i.log))
				}
				if i.said(i.status, "applied") != (ending == "actualización") {
					t.Fatal("actualización", i.lines(i.log))
				}
				for _, child := range append(relative, hub, core, overlays) {
					if !child.dead(0) {
						t.Fatal("queda vivo", child.pid)
					}
				}
				if len(i.starts("relative")) != m.starts {
					t.Fatal("arranques del Relative", i.starts("relative"))
				}
				switch m.mode {
				case "eof":
					i.closedBefore("relative", "core")
				case "hang":
					lines := i.lines(i.log)
					eof := func(name string) int {
						return slices.IndexFunc(lines, func(l string) bool { return strings.HasSuffix(l, "EOF solicitado: "+name) })
					}
					if !i.said(i.log, "Relative no terminó en") || eof("Relative") < 0 || eof("Relative") > eof("núcleo") {
						t.Fatal("cierre del Relative colgado", lines)
					}
				}
			})
		}
	}
}

// Sin reinicios del núcleo su caída para la sesión con 1: igual con un
// Relative colgado.
func TestAHungRelativeDoesNotChangeTheExitCodeOfAFailedSession(t *testing.T) {
	s := newScenario(t)
	bin := t.TempDir()
	core := filepath.Join(bin, "vantare-core.exe")
	copySelf(t, core)
	copySelf(t, filepath.Join(bin, relativeExe))
	t.Setenv("VANTARE_TEST_STATUS", s.status)
	t.Setenv(relativeMode, "hang")
	p := s.command("--core-bin", core, "--overlays-bin", core, "--instancia", s.instance, "--reinicios", "0", "--plazo", "1500",
		"--relative", "nuevo", "--", "helper:child", s.status, "core", "--", "helper:child", s.status, "overlays")
	first, overlays, relative := s.nth("core", 1), s.nth("overlays", 1), s.nth("relative", 1)
	first.kill(t)
	if code := s.exitCode(p); code != 1 || !s.said(s.log, "núcleo: presupuesto de reinicios agotado") {
		t.Fatal(code, s.lines(s.log))
	}
	if !overlays.dead(0) || !relative.dead(0) {
		t.Fatal("queda un proceso")
	}
}

func TestKillingTheLauncherTakesTheRelativeWithIt(t *testing.T) {
	i := newInstalled(t)
	copySelf(t, filepath.Join(filepath.Dir(i.image), relativeExe))
	p := i.start(bootToken, "VANTARE_RELATIVE_ENGINE=nuevo", relativeMode+"=hang")
	children := []observed{i.hub(1), i.nth("core", 1), i.nth("overlays", 1), i.nth("relative", 1)}
	observe(t, uint32(p.cmd.Process.Pid)).kill(t)
	for _, child := range children {
		if !child.dead(10 * time.Second) {
			t.Fatal("sobrevive", child.pid)
		}
	}
}

// «actual» es lo de hoy: los mismos procesos y argumentos. «nuevo» solo añade
// el Relative al final.
func TestTheRelativeOptionOnlyAddsItsProcess(t *testing.T) {
	bin, data := t.TempDir(), t.TempDir()
	t.Setenv("VANTARE_NATIVE_DATA_ROOT", data)
	t.Setenv("VANTARE_BOOT_TOKEN", bootToken)
	services := func(installation string, args ...string) []Service {
		t.Helper()
		config, err := parse(append([]string{"--instancia", "t"}, args...), bin, "", false)
		if err != nil {
			t.Fatal(err)
		}
		config.Installation = installation
		out, _, _, err := Wiring{}.setup(config)
		if err != nil {
			t.Fatal(err)
		}
		for i := range out {
			out[i].Bootstrap = nil // lleva un número al azar
		}
		return out
	}
	text := func(list []Service) string { return fmt.Sprintf("%+v", list) }
	for _, installation := range []string{"", data} {
		today := services(installation, "--", "--pipe", "foto")
		if got := services(installation, "--relative", "actual", "--", "--pipe", "foto"); text(got) != text(today) {
			t.Fatal(text(got))
		}
		got := services(installation, "--relative", "nuevo", "--", "--pipe", "foto")
		if len(got) != len(today)+1 || text(got[:len(today)]) != text(today) {
			t.Fatal(text(got))
		}
		core := filepath.Join(bin, "vantare-core.exe")
		want := Service{Name: "Relative", Policy: OptionalPolicy(2), Program: Program{filepath.Join(bin, relativeExe),
			[]string{"--fuente", "pipe:foto", "--control-stdin", "--nucleo", core, "--producto"}}}
		if last := got[len(got)-1]; text([]Service{last}) != text([]Service{want}) {
			t.Fatal(text([]Service{last}))
		}
		names := []string{"núcleo", "overlays"}
		if installation != "" {
			names = append(names, "Hub")
		}
		for i, s := range today {
			if len(today) != len(names) || s.Name != names[i] || s.Policy.SessionBudget {
				t.Fatal(text(today))
			}
		}
	}
}

func TestRelativeOption(t *testing.T) {
	const env = "VANTARE_RELATIVE_ENGINE"
	t.Setenv(env, "")
	os.Unsetenv(env)
	check := func(want string, args ...string) {
		t.Helper()
		config, err := Parse(args, "bin")
		if want == "error" {
			if err == nil {
				t.Fatalf("aceptado: %q", args)
			}
		} else if err != nil || config.Relative != want {
			t.Fatal(args, config.Relative, err)
		}
	}
	check("")
	check("actual", "--relative", "actual")
	check("nuevo", "--relative", "nuevo")
	for _, bad := range [][]string{{"--relative"}, {"--relative", ""}, {"--relative", "Nuevo"}, {"--relative", "gpui"}} {
		check("error", bad...)
	}
	for _, bad := range []string{"", "x", "NUEVO", "nuevo "} {
		os.Setenv(env, bad)
		check("error")
		check("actual", "--relative", "actual") // la opción manda
	}
	os.Setenv(env, "nuevo")
	check("nuevo")
	check("actual", "--relative", "actual")
	os.Setenv(env, "actual")
	check("actual")
}
