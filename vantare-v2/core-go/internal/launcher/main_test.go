package launcher

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"vantare/core/internal/services"
	"vantare/core/internal/services/diagnostics"

	"golang.org/x/sys/windows"
)

// Los procesos de prueba son copias de este binario: salen con un código o
// esperan (con tope) a que su dueño los cierre.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "helper-exit":
			code, _ := strconv.Atoi(os.Args[2])
			os.Exit(code)
		case "helper-argv":
			data, _ := json.Marshal(crtArgs()[2:])
			if os.WriteFile(os.Getenv("VANTARE_ARGV_OUT"), data, 0o600) != nil {
				os.Exit(1)
			}
			os.Exit(0)
		case "helper-cwd":
			dir, _ := os.Getwd()
			if os.WriteFile(os.Getenv("VANTARE_ARGV_OUT"), []byte(dir), 0o600) != nil {
				os.Exit(1)
			}
			os.Exit(0)
		case "-applaunch": // hace de Steam
			time.Sleep(200 * time.Millisecond)
			os.Exit(0)
		case "helper-wait":
			time.Sleep(60 * time.Second)
			os.Exit(0)
		}
	}
	if root := os.Getenv("VANTARE_LOCK_HELPER"); root != "" {
		lockHelper(root)
		os.Exit(0)
	}
	productFlags = createFlags
	allowTestHostJob()
	os.Exit(m.Run())
}

// crtArgs lee la línea de órdenes como el runtime de C de Windows, para el que
// escapa Rust: dentro de comillas, `""` es una comilla y no las cierra (Go sí).
func crtArgs() []string {
	ucrt := windows.NewLazySystemDLL("ucrtbase.dll")
	ucrt.NewProc("_configure_wide_argv").Call(1)
	count, _, _ := ucrt.NewProc("__p___argc").Call()
	list, _, _ := ucrt.NewProc("__p___wargv").Call()
	n := **(**int32)(unsafe.Pointer(&count))
	var args []string
	for _, arg := range unsafe.Slice(**(***(*uint16))(unsafe.Pointer(&list)), n) {
		args = append(args, windows.UTF16PtrToString(arg))
	}
	return args
}

var productFlags uint32

// El Job de un agente o de CI puede prohibir el breakaway: CreateProcess
// devuelve entonces acceso denegado. El producto lo pide siempre.
func allowTestHostJob() {
	self, err := os.Executable()
	if err != nil {
		return
	}
	cmd, err := command(self, []string{"helper-exit", "0"})
	if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		fmt.Println("aviso: el Job anfitrión prohíbe CREATE_BREAKAWAY_FROM_JOB; las pruebas lanzan sin él")
		createFlags = windows.CREATE_NO_WINDOW
		return
	}
	if err == nil {
		_, _ = cmd.Wait()
	}
}

func lockHelper(root string) {
	lease, err := AcquireLease(filepath.Join(root, "launcher.json"))
	if err != nil || os.WriteFile(filepath.Join(root, "ready"), nil, 0o600) != nil {
		os.Exit(1)
	}
	defer lease.Close()
	// EOF libera también si el padre muere.
	_, _ = io.ReadFull(os.Stdin, make([]byte, 1))
}

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func file(t *testing.T, root, relative string, data string) string {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(relative))
	check(t, os.MkdirAll(filepath.Dir(path), 0o755))
	check(t, os.WriteFile(path, []byte(data), 0o644))
	return path
}

func helperCopy(t *testing.T, root string) string {
	t.Helper()
	self, err := os.Executable()
	check(t, err)
	content, err := os.ReadFile(self)
	check(t, err)
	path := filepath.Join(root, "vantare helper.exe")
	check(t, os.WriteFile(path, content, 0o755))
	return path
}

// external arranca un proceso propio de la prueba, ajeno al registro.
func external(t *testing.T, executable string) *exec.Cmd {
	t.Helper()
	cmd := exec.Command(executable, "helper-wait")
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createNoWindow}
	check(t, cmd.Start())
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	return cmd
}

// crashReports consiente los informes de fallo y cuenta los guardados.
func crashReports(t *testing.T) func() int {
	t.Helper()
	t.Setenv("VANTARE_NATIVE_DATA_ROOT", t.TempDir())
	previous := services.PostHogKey
	services.PostHogKey = "test"
	t.Cleanup(func() { services.PostHogKey = previous })
	root, err := diagnostics.DataRoot()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	data := []byte(`{"crashes":true,"usage":false,"crashes_decided":true}`)
	if err := os.WriteFile(filepath.Join(root, diagnostics.PrivacyFile), data, 0o600); err != nil {
		t.Fatal(err)
	}
	return func() int {
		reports, _ := os.ReadDir(filepath.Join(root, "crashes"))
		return len(reports)
	}
}
