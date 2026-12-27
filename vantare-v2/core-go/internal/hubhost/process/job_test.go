package process

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func TestChildGetsOnlyItsEnvironmentAndDiesWithItsJob(t *testing.T) {
	stderr, err := os.Create(filepath.Join(t.TempDir(), "stderr"))
	if err != nil {
		t.Fatal(err)
	}
	defer stderr.Close()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	child, err := Spawn(self, []string{"-test.run=TestHelper", "-test.v", `with "quotes" and \`},
		[]string{"HUB_HELPER=1", "SystemRoot=" + os.Getenv("SystemRoot")}, stderr)
	if err != nil {
		t.Fatal(err)
	}
	var text []byte
	for deadline := time.Now().Add(10 * time.Second); !strings.Contains(string(text), "ready") && time.Now().Before(deadline); {
		time.Sleep(20 * time.Millisecond)
		text, _ = os.ReadFile(stderr.Name())
	}
	if _, exited, _ := child.Exited(0); exited || !strings.Contains(string(text), `ready PATH="" last=with "quotes" and \`) {
		t.Fatalf("%q", text)
	}
	handle, err := windows.OpenProcess(windows.SYNCHRONIZE, false, child.PID())
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(handle)
	if err := child.Close(); err != nil {
		t.Fatal(err)
	}
	if state, _ := windows.WaitForSingleObject(handle, 0); state != windows.WAIT_OBJECT_0 {
		t.Fatal("still alive")
	}
}

func TestHelper(t *testing.T) {
	if os.Getenv("HUB_HELPER") != "1" {
		t.Skip("helper")
	}
	os.Stderr.WriteString("ready PATH=\"" + os.Getenv("PATH") + "\" last=" + os.Args[len(os.Args)-1] + "\n")
	time.Sleep(time.Minute)
}

func TestControlPipe(t *testing.T) {
	var read, write windows.Handle
	if err := windows.CreatePipe(&read, &write, nil, 0); err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(read)
	if closedPipe(read) {
		t.Fatal("open and silent")
	}
	var n uint32
	if err := windows.WriteFile(write, []byte("x"), &n, nil); err != nil || closedPipe(read) {
		t.Fatal("data is not a close", err)
	}
	windows.CloseHandle(write)
	if !closedPipe(read) {
		t.Fatal("closed")
	}
}
