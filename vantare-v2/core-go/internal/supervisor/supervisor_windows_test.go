package supervisor

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func helper(t *testing.T, name string, args ...string) Program {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return Program{exe, append([]string{"-test.run=^TestProcessHelper$", "--", name}, args...)}
}

func TestProcessHelper(t *testing.T) {
	if len(os.Args) < 4 || os.Args[2] != "--" {
		return
	}
	switch os.Args[3] {
	case "eof":
		if _, err := io.Copy(io.Discard, os.Stdin); err != nil {
			os.Exit(100)
		}
		code, _ := strconv.Atoi(os.Args[4])
		os.Exit(code)
	case "sleep":
		time.Sleep(30 * time.Second)
	case "job":
		if err := adoptSelfInJob(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(101)
		}
		child := helper(t, "descendant", os.Args[4])
		cmd := exec.Command(child.Path, child.Args...)
		cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: noWindow}
		if err := cmd.Start(); err != nil {
			os.Exit(102)
		}
		time.Sleep(30 * time.Second)
	case "descendant":
		child := helper(t, "sleep")
		cmd := exec.Command(child.Path, child.Args...)
		cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: noWindow}
		if err := cmd.Start(); err != nil {
			os.Exit(103)
		}
		if err := os.WriteFile(os.Args[4], fmt.Appendf(nil, "%d %d", os.Getpid(), cmd.Process.Pid), 0600); err != nil {
			os.Exit(104)
		}
		time.Sleep(30 * time.Second)
	}
	os.Exit(105)
}

func TestJobKillsChildrenAndGrandchildrenWhenParentDies(t *testing.T) {
	pidsFile := filepath.Join(t.TempDir(), "pids")
	parent := helper(t, "job", pidsFile)
	cmd := exec.Command(parent.Path, parent.Args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: noWindow}
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { cmd.Process.Kill(); cmd.Wait() }()
	var child, grandchild uint32
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		raw, _ := os.ReadFile(pidsFile)
		if count, _ := fmt.Sscan(string(raw), &child, &grandchild); count == 2 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	handles := make([]windows.Handle, 0, 2)
	for _, pid := range []uint32{child, grandchild} {
		h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, pid)
		if err != nil {
			t.Fatal(err)
		}
		defer windows.CloseHandle(h)
		handles = append(handles, h)
		if err := waitStatus(h, 0, windows.WAIT_TIMEOUT); err != nil {
			t.Fatal(err)
		}
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()
	for _, h := range handles {
		if err := waitStatus(h, 4000, windows.WAIT_OBJECT_0); err != nil {
			t.Fatal(err)
		}
	}
}

func waitStatus(handle windows.Handle, ms uint32, want syscall.Errno) error {
	status, err := windows.WaitForSingleObject(handle, ms)
	if err != nil {
		return err
	}
	if status != uint32(want) {
		return fmt.Errorf("espera = %d, se esperaba %d", status, want)
	}
	return nil
}

func TestSupervisorHubExitCodes(t *testing.T) {
	for _, tc := range []struct {
		exit  string
		grace time.Duration
	}{
		{"0", 2 * time.Second}, {"10", 350 * time.Millisecond},
	} {
		t.Run(tc.exit, func(t *testing.T) {
			services := []Service{
				{Name: "núcleo", Program: helper(t, "eof", "0"), Policy: CorePolicy(0)},
				{Name: "overlays", Program: helper(t, "eof", "0"), Policy: ConsumerPolicy(0)},
				{Name: "Hub", Program: helper(t, "eof", tc.exit), Policy: ConsumerPolicy(0)},
			}
			d := driver{machine: NewSession([]Policy{services[0].Policy, services[1].Policy, services[2].Policy}, tc.grace, time.Now()), services: services}
			defer func() {
				for i := range d.services {
					if d.services[i].cmd != nil {
						d.services[i].force(tc.grace)
					}
				}
			}()
			d.step(event{kind: tick})
			hub := &d.services[2]
			hub.eof()
			if err := waitStatus(hub.handle, 5000, windows.WAIT_OBJECT_0); err != nil {
				t.Fatal(err)
			}
			d.observe()
			if !d.machine.stopping || d.services[1].input != nil || d.services[0].input == nil {
				t.Fatal("orden de cierre incorrecto")
			}
			if err := waitStatus(d.services[1].handle, 5000, windows.WAIT_OBJECT_0); err != nil {
				t.Fatal(err)
			}
			d.observe()
			d.step(event{kind: tick, workersDone: true})
			if tc.exit == "0" && d.services[0].input != nil {
				t.Fatal("faltó EOF del núcleo")
			}
			if tc.exit == "10" && time.Now().Before(d.machine.coreAt) && d.services[0].input == nil {
				t.Fatal("el núcleo no esperó la reserva")
			}
		})
	}
}

func TestSupervisorExhausted(t *testing.T) {
	service := Service{Name: "overlays", Program: Program{Path: filepath.Join(t.TempDir(), "missing.exe")}, Policy: ConsumerPolicy(1)}
	start := time.Now()
	code, err := supervise([]Service{service}, nil, 0, 0, 0, time.Second, nil, nil)
	if code != 1 || err != nil || time.Since(start) < 250*time.Millisecond {
		t.Fatalf("code=%d error=%v demora=%v", code, err, time.Since(start))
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
		if strings.Join(tc.got, "|") != strings.Join(tc.want, "|") {
			t.Fatalf("%q != %q", tc.got, tc.want)
		}
	}
	if _, err := parse(nil, dir, "rune", true); err == nil || !strings.Contains(err.Error(), "Falta el ejecutable") {
		t.Fatal(err)
	}
}
