package supervisor

// The test binary re-executed with a "helper:<role>" argument is every child of
// these tests, including a whole launcher. No product binary is ever started.

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

const accessEnv = "VANTARE_TEST_ACCESS"

func TestMain(m *testing.M) {
	for i, arg := range os.Args {
		if role, ok := strings.CutPrefix(arg, "helper:"); ok {
			runHelper(role, os.Args[i+1:], os.Args[1:])
		}
	}
	os.Exit(m.Run())
}

func has(args []string, flag string) bool {
	for _, arg := range args {
		if arg == flag {
			return true
		}
	}
	return false
}

// note appends one line in a single write, so that children never interleave.
func note(path, line string) {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err == nil {
		_, err = file.WriteString(line + "\n")
		err = errorsJoin(err, file.Close())
	}
	if err != nil {
		os.Exit(120)
	}
}

func drainStdin() {
	if _, err := io.Copy(io.Discard, os.Stdin); err != nil {
		os.Exit(121)
	}
}

func hang() { time.Sleep(time.Hour) }

func runHelper(role string, args, all []string) {
	switch role {
	case "eof":
		drainStdin()
		code, _ := strconv.Atoi(args[0])
		os.Exit(code)
	case "exit":
		code, _ := strconv.Atoi(args[0])
		os.Exit(code)
	case "token":
		if err := os.WriteFile(args[0], []byte(os.Getenv("VANTARE_BOOT_TOKEN")), 0o600); err != nil {
			os.Exit(125)
		}
		os.Exit(0)
	case "sleep":
		hang()
	case "child":
		// fake-child <status> <name> [--hang] [--exit-failure] [--crash]
		status, name := args[0], args[1]
		note(status, fmt.Sprintf("%s pid=%d", name, os.Getpid()))
		if has(all, "--crash") {
			os.Exit(1)
		}
		if has(all, "--hang") {
			hang()
		}
		drainStdin()
		note(status, "closed "+name)
		if has(all, "--exit-failure") {
			os.Exit(7)
		}
		os.Exit(0)
	case "job":
		if err := adoptSelfInJob(); err != nil {
			os.Exit(101)
		}
		startOwn("descendant", args[0])
		hang()
	case "descendant":
		grandchild := startOwn("sleep")
		if err := os.WriteFile(args[0], fmt.Appendf(nil, "%d %d", os.Getpid(), grandchild), 0o600); err != nil {
			os.Exit(104)
		}
		hang()
	case "launcher":
		wiring := Wiring{Version: "0.0.0", Channel: "test", StartResident: StartResident}
		if access := os.Getenv(accessEnv); access != "" {
			wiring.EngineerAllowed = func(string, string) (func() bool, error) {
				return func() bool {
					raw, err := os.ReadFile(access)
					return err == nil && string(raw) == "allow"
				}, nil
			}
		}
		os.Exit(wiring.Execute(args))
	case "ctrl-break":
		pid, _ := strconv.Atoi(args[0])
		kernel := windows.NewLazySystemDLL("kernel32.dll")
		kernel.NewProc("FreeConsole").Call()
		if ok, _, _ := kernel.NewProc("AttachConsole").Call(uintptr(pid)); ok == 0 {
			os.Exit(122)
		}
		if err := windows.GenerateConsoleCtrlEvent(windows.CTRL_BREAK_EVENT, 0); err != nil {
			os.Exit(123)
		}
		time.Sleep(time.Second)
		os.Exit(0)
	}
	os.Exit(105)
}

func errorsJoin(first, second error) error {
	if first != nil {
		return first
	}
	return second
}

func startOwn(role string, args ...string) int {
	program := self(role, args...)
	cmd := exec.Command(program.Path, program.Args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: noWindow}
	if err := cmd.Start(); err != nil {
		os.Exit(102)
	}
	return cmd.Process.Pid
}

func self(role string, args ...string) Program {
	exe, err := os.Executable()
	if err != nil {
		os.Exit(124)
	}
	return Program{exe, append([]string{"helper:" + role}, args...)}
}

// observed keeps a handle to a process of ours, so a reused PID cannot fool us.
type observed struct {
	pid    uint32
	handle windows.Handle
}

func observe(t *testing.T, pid uint32) observed {
	t.Helper()
	handle, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_TERMINATE, false, pid)
	if err != nil {
		t.Fatalf("OpenProcess(%d): %v", pid, err)
	}
	t.Cleanup(func() { windows.CloseHandle(handle) })
	return observed{pid, handle}
}

func (o observed) dead(wait time.Duration) bool {
	status, err := windows.WaitForSingleObject(o.handle, uint32(wait.Milliseconds()))
	return err == nil && status == windows.WAIT_OBJECT_0
}

func (o observed) kill(t *testing.T) {
	t.Helper()
	if err := windows.TerminateProcess(o.handle, 1); err != nil {
		t.Fatal(err)
	}
	if !o.dead(10 * time.Second) {
		t.Fatalf("el proceso %d no murió", o.pid)
	}
}

func waitFor(t *testing.T, what string, probe func() bool) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for !probe() {
		if time.Now().After(deadline) {
			t.Fatal("tiempo agotado esperando: " + what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
