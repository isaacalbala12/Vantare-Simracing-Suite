package supervisor

import (
	"crypto/rand"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"fmt"

	"golang.org/x/sys/windows"
)

func TestJobKillsChildrenAndGrandchildrenWhenParentDies(t *testing.T) {
	pidsFile := filepath.Join(t.TempDir(), "pids")
	parent := self("job", pidsFile)
	cmd := exec.Command(parent.Path, parent.Args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: noWindow}
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { cmd.Process.Kill(); cmd.Wait() }()
	var child, grandchild uint32
	waitFor(t, "nietos", func() bool {
		raw, _ := os.ReadFile(pidsFile)
		count, _ := fmt.Sscan(string(raw), &child, &grandchild)
		return count == 2
	})
	descendants := []observed{observe(t, child), observe(t, grandchild)}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	for _, d := range descendants {
		if !d.dead(4 * time.Second) {
			t.Fatal("sobrevive", d.pid)
		}
	}
}

func service(name, role string, policy Policy, args ...string) Service {
	return Service{Name: name, Program: self(role, args...), Policy: policy}
}

func newDriver(t *testing.T, grace time.Duration, services ...Service) *driver {
	t.Helper()
	policies := make([]Policy, len(services))
	for i, s := range services {
		policies[i] = s.Policy
	}
	d := &driver{machine: NewSession(policies, grace, time.Now()), services: services}
	t.Cleanup(func() {
		for i := range d.services {
			if d.services[i].cmd != nil {
				d.services[i].force(grace)
			}
		}
	})
	d.step(event{kind: tick})
	return d
}

// exits closes and collects the given children before the driver looks once.
func exits(t *testing.T, d *driver, indices ...int) {
	t.Helper()
	for _, i := range indices {
		d.services[i].eof()
		if status, err := windows.WaitForSingleObject(d.services[i].handle, 10_000); err != nil || status != windows.WAIT_OBJECT_0 {
			t.Fatal(status, err)
		}
	}
	d.observe()
}

// untouched: running and never asked to close.
func untouched(t *testing.T, d *driver, i int) {
	t.Helper()
	s := &d.services[i]
	if s.cmd == nil || s.input == nil {
		t.Fatal(s.Name, "cerrado o pedido cerrar")
	}
	if done, err := signaled(s.handle); done || err != nil {
		t.Fatal(s.Name, done, err)
	}
}

const (
	coreAt = iota
	overlaysAt
	hubAt
)

func hubSession(t *testing.T, code string) *driver {
	return newDriver(t, 30*time.Second,
		service("núcleo", "eof", CorePolicy(2), "0"),
		service("overlays", "eof", ConsumerPolicy(2), "0"),
		service("Hub", "eof", ConsumerPolicy(2), code))
}

// #2916: what the real session does with each exit code of the Hub.
func TestHubExitCodes(t *testing.T) {
	later := time.Now().Add(time.Hour)
	t.Run("0 para la sesión", func(t *testing.T) {
		d := hubSession(t, "0")
		exits(t, d, hubAt)
		if !d.machine.stopping || d.machine.reason != Finished || d.services[overlaysAt].input != nil || d.services[coreAt].input == nil {
			t.Fatal("orden de cierre")
		}
		exits(t, d, overlaysAt)
		d.step(event{kind: tick, workersDone: true})
		if d.services[coreAt].input != nil {
			t.Fatal("faltó el EOF del núcleo")
		}
		exits(t, d, coreAt)
		if !d.machine.finished {
			t.Fatal("no terminó")
		}
	})
	t.Run("10 para y conserva la reserva del núcleo", func(t *testing.T) {
		d := hubSession(t, "10")
		exits(t, d, hubAt)
		if !d.machine.stopping || d.machine.reason != Stopped {
			t.Fatal(d.machine.reason)
		}
		exits(t, d, overlaysAt)
		d.step(event{kind: tick, workersDone: true})
		if d.services[coreAt].input == nil {
			t.Fatal("el núcleo no esperó la reserva")
		}
	})
	t.Run("11 deja la sesión y se puede reabrir", func(t *testing.T) {
		d := hubSession(t, "11")
		exits(t, d, hubAt)
		d.machine.step(event{kind: tick}, later)
		if d.machine.stopping || d.services[hubAt].cmd != nil {
			t.Fatal("no debía parar ni relanzar solo")
		}
		untouched(t, d, coreAt)
		untouched(t, d, overlaysAt)
		d.step(event{kind: openHub, index: hubAt})
		untouched(t, d, hubAt)
	})
	t.Run("1 relanza solo el Hub", func(t *testing.T) {
		d := hubSession(t, "1")
		exits(t, d, hubAt)
		if d.machine.stopping || d.services[hubAt].cmd != nil {
			t.Fatal("estado tras la caída")
		}
		waitFor(t, "relanzamiento", func() bool {
			d.step(event{kind: tick})
			return d.services[hubAt].cmd != nil
		})
		untouched(t, d, coreAt)
		untouched(t, d, overlaysAt)
	})
}

// fakeWorker stands for the resident: it lives until the session asks it to end.
type fakeWorker struct {
	asked, forced chan struct{}
	stuck         bool
}

func newWorker(stuck bool) *fakeWorker {
	return &fakeWorker{make(chan struct{}, 8), make(chan struct{}, 8), stuck}
}
func (w *fakeWorker) RequestShutdown() { w.asked <- struct{}{} }
func (w *fakeWorker) ForceOnExit()     { w.forced <- struct{}{} }
func (w *fakeWorker) PollShutdown() (bool, error) {
	return !w.stuck && len(w.asked) > 0, nil
}

func namedEvent(t *testing.T, kind string, manual bool) windows.Handle {
	t.Helper()
	handle, err := createEvent(fmt.Sprintf(`Local\vantare-test-%s-%d-%s`, kind, os.Getpid(), rand.Text()), manual)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { windows.CloseHandle(handle) })
	return handle
}

// Closing the Hub window keeps the resident and the rest; the open-Hub event
// brings back only the Hub.
func TestTheResidentOutlivesTheHubWindow(t *testing.T) {
	dir := t.TempDir()
	starts := filepath.Join(dir, "status")
	hub := Service{Name: "Hub", Program: self("exit", "11"), Policy: ConsumerPolicy(0)}
	services := []Service{service("núcleo", "child", CorePolicy(0), starts, "core"), hub}
	stop, open, closing := namedEvent(t, "stop", true), namedEvent(t, "open", false), namedEvent(t, "closing", true)
	worker := newWorker(false)
	result := make(chan error, 1)
	go func() {
		runtime.LockOSThread()
		code, err := supervise(services, []Worker{worker}, stop, closing, open, 5*time.Second, nil, nil)
		if code != 0 && err == nil {
			err = fmt.Errorf("código %d", code)
		}
		result <- err
	}()
	waitFor(t, "núcleo", func() bool { raw, _ := os.ReadFile(starts); return len(raw) > 0 })
	time.Sleep(300 * time.Millisecond)
	if len(worker.asked) != 0 {
		t.Fatal("cerrar el Hub pidió cerrar el residente")
	}
	if err := windows.SetEvent(open); err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	if err := windows.SetEvent(stop); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-result:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("no terminó")
	}
	if len(worker.asked) == 0 || len(worker.forced) != 0 {
		t.Fatal("el residente no se cerró con orden")
	}
	if done, err := signaled(closing); !done || err != nil {
		t.Fatal("no avisó del cierre", done, err)
	}
}

// A stuck session worker is abandoned at the deadline, with every child
// collected, and the session fails.
func TestAStuckWorkerIsAbandonedAtTheDeadline(t *testing.T) {
	for _, role := range []string{"eof", "sleep"} {
		t.Run(role, func(t *testing.T) {
			services := []Service{
				service("núcleo", role, Policy{Producer: true, StopOnSuccess: true, CloseOrder: 1}, "0"),
				service("overlays", role, ConsumerPolicy(0), "0"),
				service("diagnóstico", role, ObserverPolicy(), "0"),
			}
			stop := namedEvent(t, "stop", true)
			if err := windows.SetEvent(stop); err != nil {
				t.Fatal(err)
			}
			// Spawn first, then let the loop see the stop.
			worker := newWorker(true)
			start := time.Now()
			code, err := supervise(services, []Worker{worker}, stop, 0, 0, time.Second, nil, nil)
			if code != 1 || err == nil || time.Since(start) < time.Second {
				t.Fatal(code, err, time.Since(start))
			}
			if len(worker.forced) != 1 {
				t.Fatal("no se forzó el worker")
			}
			for _, s := range services {
				if s.cmd != nil {
					t.Fatal(s.Name, "sin recoger")
				}
			}
		})
	}
}

func TestSetupFailureWinsOverCloseErrors(t *testing.T) {
	want := errors.New("montaje")
	code, err := supervise(nil, []Worker{newWorker(true)}, 0, 0, 0, 10*time.Millisecond, nil, want)
	if code != 1 || !errors.Is(err, want) {
		t.Fatal(code, err)
	}
}

// Collecting a child: a nonzero exit before the kill is not a kill.
func TestForceTellsAnExitFromAKill(t *testing.T) {
	for _, code := range []string{"0", "7"} {
		s := service("fixture", "exit", ConsumerPolicy(0), code)
		if err := s.spawn(); err != nil {
			t.Fatal(err)
		}
		if _, err := windows.WaitForSingleObject(s.handle, 10_000); err != nil {
			t.Fatal(err)
		}
		if done, err := s.force(0); !done || err != nil {
			t.Fatal(code, done, err)
		}
	}
	s := service("fixture", "sleep", ConsumerPolicy(0))
	if err := s.spawn(); err != nil {
		t.Fatal(err)
	}
	done, err := s.force(time.Second)
	if !done || err == nil || !strings.Contains(err.Error(), "cierre forzado de fixture") || s.cmd != nil {
		t.Fatal(done, err)
	}
}

// Windows niega matar a un proceso que ya está terminando: es un cierre, no un fallo.
func TestForceWaitsForAChildAlreadyDying(t *testing.T) {
	for i := range 20 {
		s := service("fixture", "sleep", ConsumerPolicy(0))
		if err := s.spawn(); err != nil {
			t.Fatal(err)
		}
		if err := s.cmd.Process.Kill(); err != nil {
			t.Fatal(err)
		}
		if done, err := s.force(time.Second); !done || err != nil || s.cmd != nil {
			t.Fatal(i, done, err)
		}
	}
}

func TestOnlyTheHubInheritsTheBootToken(t *testing.T) {
	const token = "0123456789abcdef0123456789abcdef"
	t.Setenv("VANTARE_BOOT_TOKEN", token)
	for _, tc := range []struct{ token, want string }{{"", ""}, {token, token}} {
		out := filepath.Join(t.TempDir(), "token")
		s := Service{Name: "fixture", Program: self("token", out), Policy: ConsumerPolicy(0), BootToken: tc.token}
		if err := s.spawn(); err != nil {
			t.Fatal(err)
		}
		if _, err := s.collect(); err != nil {
			t.Fatal(err)
		}
		raw, err := os.ReadFile(out)
		if err != nil || string(raw) != tc.want {
			t.Fatal(string(raw), err)
		}
	}
}

func TestObjectNames(t *testing.T) {
	t.Setenv("USERNAME", "ana")
	for _, tc := range []struct{ kind, instance, want string }{
		{"launcher", "", `Global\vantare-launcher-ana`},
		{"launcher-stop", "t", `Global\vantare-launcher-stop-ana-t`},
	} {
		if got := ObjectName(tc.kind, tc.instance); got != tc.want {
			t.Fatal(got)
		}
	}
}

func handleCount(t *testing.T) uint32 {
	t.Helper()
	var count uint32
	ok, _, err := windows.NewLazySystemDLL("kernel32.dll").NewProc("GetProcessHandleCount").Call(uintptr(windows.CurrentProcess()), uintptr(unsafe.Pointer(&count)))
	if ok == 0 {
		t.Fatal(err)
	}
	return count
}

// Sessions and residents leave no goroutine or handle behind.
func TestNothingSurvivesASession(t *testing.T) {
	settings := filepath.Join(t.TempDir(), "launcher.json")
	cycle := func() {
		services := []Service{
			service("núcleo", "eof", CorePolicy(0), "0"),
			service("overlays", "exit", ConsumerPolicy(0), "0"),
			service("muerto", "sleep", Policy{Producer: true, CloseOrder: 1}),
		}
		resident, err := StartResident(settings, nil, false, "vantare-test-unused", settings)
		if err != nil {
			t.Fatal(err)
		}
		// The sleeping producer is killed at the deadline: that is a failure.
		if code, err := supervise(services, []Worker{resident}, 0, 0, 0, 200*time.Millisecond, nil, nil); code != 1 || err == nil {
			t.Fatal(code, err)
		}
	}
	for range 3 {
		cycle()
	}
	runtime.GC()
	goroutines := runtime.NumGoroutine()
	// Every cycle is measured. The Go runtime creates threads, and their
	// handles, on demand, in a few cycles; a leak grows in all of them.
	const cycles = 15
	grown := make([]int, cycles)
	handles := int(handleCount(t))
	for i := range grown {
		cycle()
		waitFor(t, "goroutines", func() bool { return runtime.NumGoroutine() <= goroutines })
		runtime.GC()
		now := int(handleCount(t))
		grown[i], handles = now-handles, now
	}
	if sorted := slices.Sorted(slices.Values(grown)); sorted[cycles/2] >= 1 {
		t.Fatalf("handles por ciclo: %v", grown)
	}
}

func TestEngineAndChildArguments(t *testing.T) {
	dir := t.TempDir()
	config, err := parse([]string{"--overlays-bin", "alt.exe", "--engineer", "cursor", "--engineer-bin", "engineer.exe", "--", "--pipe", "foto", "--", "--start-hidden", "--", "--flag", "--"}, dir, "invalid", true)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ got, want []string }{
		{config.Core.Args, []string{"--pipe", "foto", "--engineer-image", "engineer.exe"}},
		{config.Overlays.Args, []string{"--start-hidden"}},
		{config.Engineer.Args, []string{"--pipe", "--cursor", "cursor", "--pipe-name", "foto", "--core-image", filepath.Join(dir, "vantare-core.exe"), "--flag", "--"}},
	} {
		if !slices.Equal(tc.got, tc.want) {
			t.Fatalf("%q != %q", tc.got, tc.want)
		}
	}
	if _, err := parse(nil, dir, "rune", true); err == nil || !strings.Contains(err.Error(), "Falta el ejecutable") {
		t.Fatal(err)
	}
}
