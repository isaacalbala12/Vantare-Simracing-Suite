package supervisor

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"vantare/core/internal/launcher"
)

type scenario struct {
	t                                  *testing.T
	dir, instance, status, access, log string
}

var scenarios int

func newScenario(t *testing.T) *scenario {
	t.Helper()
	scenarios++
	dir := t.TempDir()
	return &scenario{t: t, dir: dir, instance: fmt.Sprintf("test-%d-%d", os.Getpid(), scenarios),
		status: filepath.Join(dir, "status"), access: filepath.Join(dir, "access"), log: filepath.Join(dir, "launcher.log")}
}

type launcherProcess struct {
	cmd  *exec.Cmd
	done chan struct{}
}

// command starts a helper launcher whose data lives only in the scenario folder.
func (s *scenario) command(args ...string) *launcherProcess {
	s.t.Helper()
	program := self("launcher", args...)
	cmd := exec.Command(program.Path, program.Args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: noWindow}
	cmd.Env = append(os.Environ(), "VANTARE_NATIVE_DATA_ROOT="+s.dir, "LOCALAPPDATA="+s.dir, accessEnv+"="+s.access)
	log, err := os.OpenFile(s.log, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		s.t.Fatal(err)
	}
	defer log.Close()
	cmd.Stderr = log
	if err := cmd.Start(); err != nil {
		s.t.Fatal(err)
	}
	p := &launcherProcess{cmd, make(chan struct{})}
	go func() {
		defer close(p.done)
		_ = cmd.Wait()
	}()
	// Killing the launcher is enough: its job takes every child with it.
	s.t.Cleanup(func() {
		_ = cmd.Process.Kill()
		<-p.done
	})
	return p
}

type spec struct {
	launcher, core, overlays, engineer []string
	grace                              string
}

func (s *scenario) launch(sp spec) *launcherProcess {
	s.t.Helper()
	exe := self("").Path
	grace := sp.grace
	if grace == "" {
		grace = "1500"
	}
	args := []string{"--core-bin", exe, "--overlays-bin", exe, "--instancia", s.instance, "--plazo", grace}
	if sp.engineer != nil {
		args = append(args, "--engineer", "cursor.json", "--engineer-bin", exe)
	}
	args = append(args, sp.launcher...)
	args = append(args, "--", "helper:child", s.status, "core")
	args = append(args, sp.core...)
	args = append(args, "--", "helper:child", s.status, "overlays")
	args = append(args, sp.overlays...)
	if sp.engineer != nil {
		args = append(args, "--", "helper:child", s.status, "engineer")
		args = append(args, sp.engineer...)
	}
	return s.command(args...)
}

func (s *scenario) lines(path string) []string {
	raw, _ := os.ReadFile(path)
	return strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
}

func (s *scenario) starts(who string) []uint32 {
	var pids []uint32
	for _, line := range s.lines(s.status) {
		if value, ok := strings.CutPrefix(line, who+" pid="); ok {
			pid, err := strconv.ParseUint(value, 10, 32)
			if err != nil {
				s.t.Fatal(line)
			}
			pids = append(pids, uint32(pid))
		}
	}
	return pids
}

// nth waits for the n-th start (from 1) of a child and keeps its identity.
func (s *scenario) nth(who string, n int) observed {
	s.t.Helper()
	waitFor(s.t, fmt.Sprintf("arranque %d de %s\n%s", n, who, strings.Join(s.lines(s.log), "\n")), func() bool { return len(s.starts(who)) >= n })
	return observe(s.t, s.starts(who)[n-1])
}

func (s *scenario) said(path, text string) bool {
	return slices.ContainsFunc(s.lines(path), func(line string) bool { return strings.Contains(line, text) })
}

func (s *scenario) exitCode(p *launcherProcess) int {
	s.t.Helper()
	select {
	case <-p.done:
	case <-time.After(60 * time.Second):
		s.t.Fatal("el launcher no salió\n" + strings.Join(s.lines(s.log), "\n"))
	}
	return p.cmd.ProcessState.ExitCode()
}

func (s *scenario) stop() {
	s.t.Helper()
	stopper := s.command("--parar", "--instancia", s.instance)
	if code := s.exitCode(stopper); code != 0 {
		s.t.Fatalf("--parar salió con %d", code)
	}
}

func (s *scenario) allow(mode string) {
	s.t.Helper()
	if err := os.WriteFile(s.access, []byte(mode), 0o600); err != nil {
		s.t.Fatal(err)
	}
}

func (s *scenario) closedBefore(first, second string) {
	s.t.Helper()
	lines := s.lines(s.status)
	a, b := slices.Index(lines, "closed "+first), slices.Index(lines, "closed "+second)
	if a < 0 || b < 0 || a > b {
		s.t.Fatalf("%s debía cerrar antes que %s: %q", first, second, lines)
	}
}

// Requirement: if the parent dies abruptly no child survives.
func TestKillingTheLauncherByPIDLeavesNoChild(t *testing.T) {
	s := newScenario(t)
	s.allow("allow")
	p := s.launch(spec{engineer: []string{}})
	children := []observed{s.nth("core", 1), s.nth("overlays", 1), s.nth("engineer", 1)}
	for _, child := range children {
		if child.dead(0) {
			t.Fatal("hijo muerto antes de tiempo", child.pid)
		}
	}
	observe(t, uint32(p.cmd.Process.Pid)).kill(t)
	for _, child := range children {
		if !child.dead(10 * time.Second) {
			t.Fatalf("el hijo %d sobrevivió al launcher", child.pid)
		}
		t.Logf("launcher %d matado por PID: hijo %d muerto", p.cmd.Process.Pid, child.pid)
	}
}

func TestACrashedChildIsRestartedAlone(t *testing.T) {
	for _, victim := range []string{"core", "overlays"} {
		t.Run(victim, func(t *testing.T) {
			s := newScenario(t)
			p := s.launch(spec{})
			other := map[string]string{"core": "overlays", "overlays": "core"}[victim]
			first, survivor := s.nth(victim, 1), s.nth(other, 1)
			first.kill(t)
			s.nth(victim, 2)
			if survivor.dead(0) || len(s.starts(other)) != 1 {
				t.Fatal("se tocó el otro hijo")
			}
			s.stop()
			if code := s.exitCode(p); code != 0 {
				t.Fatal(code)
			}
		})
	}
}

func TestStopClosesOverlaysBeforeTheCore(t *testing.T) {
	s := newScenario(t)
	p := s.launch(spec{grace: "10000"})
	core, overlays := s.nth("core", 1), s.nth("overlays", 1)
	s.stop()
	if code := s.exitCode(p); code != 0 {
		t.Fatal(code)
	}
	s.closedBefore("overlays", "core")
	if !core.dead(0) || !overlays.dead(0) {
		t.Fatal("quedan hijos")
	}
}

// A console close, logoff or Ctrl+C reaches the launcher as a console event.
func TestConsoleEventStopsInOrder(t *testing.T) {
	s := newScenario(t)
	p := s.launch(spec{grace: "10000"})
	s.nth("core", 1)
	s.nth("overlays", 1)
	program := self("ctrl-break", strconv.Itoa(p.cmd.Process.Pid))
	breaker := exec.Command(program.Path, program.Args...)
	breaker.SysProcAttr = &syscall.SysProcAttr{CreationFlags: noWindow}
	_ = breaker.Run() // the event also ends the sender
	if code := s.exitCode(p); code != 0 {
		t.Fatal(code, s.lines(s.log))
	}
	s.closedBefore("overlays", "core")
}

func TestAHungChildIsKilledAtTheDeadlineAndOnlyTheCoreIsAFailure(t *testing.T) {
	for _, who := range []string{"overlays", "engineer", "core"} {
		t.Run(who, func(t *testing.T) {
			s := newScenario(t)
			s.allow("allow")
			sp := spec{engineer: []string{}}
			switch who {
			case "overlays":
				sp.overlays = []string{"--hang"}
			case "engineer":
				sp.engineer = []string{"--hang"}
			case "core":
				if testing.Short() {
					t.Skip("el núcleo tiene 16 s de margen")
				}
				sp.core = []string{"--hang"}
			}
			p := s.launch(sp)
			hung := s.nth(who, 1)
			s.nth("core", 1)
			s.nth("overlays", 1)
			s.nth("engineer", 1)
			start := time.Now()
			s.stop()
			// Solo matar al núcleo es un fallo.
			want := 0
			if who == "core" {
				want = 1
			}
			if code := s.exitCode(p); code != want {
				t.Fatal(code)
			}
			if who == "core" && time.Since(start) < ProducerClose {
				t.Fatal("se mató al núcleo antes de su margen", time.Since(start))
			}
			if !hung.dead(0) || !s.said(s.log, "no terminó") {
				t.Fatal(s.lines(s.log))
			}
		})
	}
}

func TestTheRestartBudgetRunsOutAndEverythingStops(t *testing.T) {
	s := newScenario(t)
	p := s.launch(spec{launcher: []string{"--reinicios", "2"}, core: []string{"--crash"}, engineer: []string{}})
	if code := s.exitCode(p); code != 1 {
		t.Fatal(code)
	}
	if got := len(s.starts("core")); got != 3 {
		t.Fatalf("arranques = %d: inicial y dos reinicios", got)
	}
	if !s.said(s.log, "presupuesto de reinicios agotado") || !s.said(s.status, "closed overlays") {
		t.Fatal(s.lines(s.log), s.lines(s.status))
	}
}

func TestAnEngineerThatKeepsCrashingIsLeftStopped(t *testing.T) {
	s := newScenario(t)
	s.allow("allow")
	p := s.launch(spec{launcher: []string{"--reinicios", "2"}, engineer: []string{"--crash"}})
	waitFor(t, "Engineer abandonado", func() bool { return s.said(s.log, "Engineer: reinicios agotados") })
	s.stop()
	if code := s.exitCode(p); code != 0 {
		t.Fatal(code, s.lines(s.log))
	}
	if got := len(s.starts("engineer")); got != 3 {
		t.Fatalf("arranques = %d: inicial y dos reinicios", got)
	}
	s.closedBefore("overlays", "core")
}

func TestAChildThatCannotStartExhaustsTheBudget(t *testing.T) {
	s := newScenario(t)
	p := s.command("--instancia", s.instance, "--reinicios", "1",
		"--core-bin", filepath.Join(s.dir, "missing.exe"), "--overlays-bin", self("").Path,
		"--", "--", "helper:child", s.status, "overlays")
	if code := s.exitCode(p); code != 1 {
		t.Fatal(code)
	}
	if !s.said(s.log, "núcleo: no arranca") || !s.said(s.log, "presupuesto de reinicios agotado") {
		t.Fatal(s.lines(s.log))
	}
}

func TestASecondInstanceStartsNothingButDeliversItsProfile(t *testing.T) {
	s := newScenario(t)
	settings := filepath.Join(s.dir, "launcher.json")
	// The resident flushes its final status to disk: not a 1.5 s test budget.
	markProfile(t, settings)
	first := s.launch(spec{launcher: []string{"--launcher-file", settings}, grace: "10000"})
	s.nth("core", 1)
	s.nth("overlays", 1)
	before := s.lines(s.status)
	second := s.launch(spec{launcher: []string{"--launcher-file", settings, "--launch", "marca"}})
	if code := s.exitCode(second); code != 0 {
		t.Fatal(code)
	}
	// The resident of the first instance consumes the request and runs it. Its
	// progress stays in every later status; an error would be cleared by the next
	// reload, maybe before a slow disk ever wrote it.
	waitFor(t, "respuesta del residente", func() bool {
		return s.said(filepath.Join(s.dir, "launcher.resident-status.json"), "Cadena terminada con errores")
	})
	if !s.said(s.log, "ya hay una instancia en marcha") || !slices.Equal(before, s.lines(s.status)) {
		t.Fatal("la segunda instancia arrancó algo", s.lines(s.log))
	}
	s.stop()
	if code := s.exitCode(first); code != 0 {
		t.Fatal(code, s.lines(s.log))
	}
	if !s.said(filepath.Join(s.dir, "launcher.resident-status.json"), `"updated_ms":0`) {
		t.Fatal("el residente no publicó su cierre")
	}
}

// markProfile saves a profile whose only app is gone: its chain fails without
// launching anything.
func markProfile(t *testing.T, settings string) {
	t.Helper()
	gone := filepath.Join(t.TempDir(), "gone.exe")
	if err := os.WriteFile(gone, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	document := launcher.DefaultDocument()
	id, err := document.AddApp("Ya no está", gone)
	if err != nil {
		t.Fatal(err)
	}
	profile := launcher.NewProfile("marca", "Marca")
	profile.Steps = []launcher.Step{{AppID: id}}
	document.Profiles = append(document.Profiles, profile)
	raw, err := document.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(os.WriteFile(settings, raw, 0o600), os.Remove(gone)); err != nil {
		t.Fatal(err)
	}
}

// #2873: a copy opened while the previous one is closing waits for it.
func TestANewInstanceWaitsForTheClosingOne(t *testing.T) {
	s := newScenario(t)
	first := s.launch(spec{overlays: []string{"--hang"}, grace: "3000"})
	old := s.nth("overlays", 1)
	s.nth("core", 1)
	s.stop()
	second := s.launch(spec{})
	s.nth("core", 2)
	if !old.dead(0) {
		t.Fatal("la nueva instancia arrancó con la anterior viva")
	}
	// Matar unos overlays colgados no es un fallo de la sesión.
	if code := s.exitCode(first); code != 0 {
		t.Fatal(code)
	}
	s.stop()
	if code := s.exitCode(second); code != 0 {
		t.Fatal(code, s.lines(s.log))
	}
}

func TestEngineerFollowsItsPermission(t *testing.T) {
	s := newScenario(t)
	s.allow("deny")
	p := s.launch(spec{engineer: []string{}})
	core, overlays := s.nth("core", 1), s.nth("overlays", 1)
	time.Sleep(600 * time.Millisecond)
	if len(s.starts("engineer")) != 0 {
		t.Fatal("sin permiso no nace")
	}
	s.allow("allow")
	engineer := s.nth("engineer", 1)
	s.allow("deny")
	if !engineer.dead(10 * time.Second) {
		t.Fatal("la revocación no lo cerró")
	}
	s.allow("allow")
	s.nth("engineer", 2).kill(t)
	s.nth("engineer", 3)
	if core.dead(0) || overlays.dead(0) || len(s.starts("core")) != 1 || len(s.starts("overlays")) != 1 {
		t.Fatal("se tocaron los demás")
	}
	s.stop()
	if code := s.exitCode(p); code != 0 {
		t.Fatal(code)
	}
	s.closedBefore("engineer", "core")
}

func TestAFailedRevocationKeepsTheSession(t *testing.T) {
	for _, tc := range []struct{ flag, diagnostic string }{
		{"--exit-failure", "Engineer cerró con"},
		{"--hang", "Engineer revocado: cierre fallido"},
	} {
		t.Run(tc.flag, func(t *testing.T) {
			s := newScenario(t)
			s.allow("allow")
			p := s.launch(spec{engineer: []string{tc.flag}})
			engineer, core := s.nth("engineer", 1), s.nth("core", 1)
			s.nth("overlays", 1)
			s.allow("deny")
			waitFor(t, "cierre revocado", func() bool { return s.said(s.log, tc.diagnostic) })
			if !engineer.dead(0) || core.dead(0) {
				t.Fatal("la revocación tocó la sesión")
			}
			s.stop()
			if code := s.exitCode(p); code != 0 {
				t.Fatal(code, s.lines(s.log))
			}
		})
	}
}

func TestARequestedStopAcceptsANonzeroExit(t *testing.T) {
	s := newScenario(t)
	s.allow("allow")
	p := s.launch(spec{engineer: []string{"--exit-failure"}})
	s.nth("engineer", 1)
	s.nth("core", 1)
	s.nth("overlays", 1)
	s.stop()
	if code := s.exitCode(p); code != 0 {
		t.Fatal(code)
	}
	if !s.said(s.log, "Engineer cerró con") || !s.said(s.status, "closed core") {
		t.Fatal(s.lines(s.log))
	}
}

func TestBadArgumentsExitWithTwoAndStopWithoutSessionFails(t *testing.T) {
	s := newScenario(t)
	if code := s.exitCode(s.command("--nada")); code != 2 || !s.said(s.log, "uso: vantare") {
		t.Fatal(code, s.lines(s.log))
	}
	if code := s.exitCode(s.command("--parar", "--instancia", s.instance)); code != 1 {
		t.Fatal(code)
	}
	if code := s.exitCode(s.command("--version")); code != 0 {
		t.Fatal(code)
	}
}
