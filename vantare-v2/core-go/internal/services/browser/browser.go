// Package browser abre el navegador del usuario. El sistema debe aceptar la
// apertura; no basta con crear un proceso intermediario.
package browser

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"vantare/core/internal/services"
)

func isAssociation(progid string) bool {
	return strings.TrimSpace(progid) != "" && !slices.ContainsFunc(
		[]string{"Unknown", "Undecided", `Applications\OpenWith.exe`},
		func(fallback string) bool { return strings.EqualFold(progid, fallback) })
}

var (
	assocQueryString = windows.NewLazySystemDLL("shlwapi.dll").NewProc("AssocQueryStringW")
	shellExecuteEx   = windows.NewLazySystemDLL("shell32.dll").NewProc("ShellExecuteExW")
)

// handlerAvailable solo consulta: no activa programas ni corrige el registro.
func handlerAvailable(scheme string) bool {
	const flags = 0x1000 | 0x40 | 0x1 | 0x400 // IS_PROTOCOL | VERIFY | NOFIXUPS | INIT_IGNOREUNKNOWN
	const progID = 20                         // ASSOCSTR_PROGID
	name, err1 := windows.UTF16PtrFromString(scheme)
	verb, err2 := windows.UTF16PtrFromString("open")
	if err1 != nil || err2 != nil {
		return false
	}
	var buffer [32768]uint16
	length := uint32(len(buffer))
	status, _, _ := assocQueryString.Call(flags, progID, uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(verb)),
		uintptr(unsafe.Pointer(&buffer[0])), uintptr(unsafe.Pointer(&length)))
	if status != 0 || length < 2 || int(length) > len(buffer) {
		fmt.Fprintf(os.Stderr, "account-login: association-unavailable hresult=%d\n", int32(status))
		return false
	}
	association := windows.UTF16ToString(buffer[:length])
	// "Undecided" activa OpenWith aunque el Shell devuelva éxito.
	if isAssociation(association) {
		if key, err := registry.OpenKey(registry.CLASSES_ROOT, association, registry.QUERY_VALUE); err == nil {
			key.Close()
			return true
		}
	}
	fmt.Fprintln(os.Stderr, "account-login: association-undecided")
	return false
}

type shellExecuteInfo struct {
	size, mask                        uint32
	window                            uintptr
	verb, file, parameters, directory *uint16
	show                              int32
	instance, idList                  uintptr
	class                             *uint16
	classKey                          uintptr
	hotKey                            uint32
	icon, process                     uintptr
}

func openDefault(url string) error {
	// El Shell puede activar extensiones COM: el hilo necesita apartamento.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED|windows.COINIT_DISABLE_OLE1DDE)
	switch {
	case err == nil, errors.Is(err, syscall.Errno(1)): // S_OK o S_FALSE: se equilibra
		defer windows.CoUninitialize()
	case !errors.Is(err, syscall.Errno(0x80010106)): // RPC_E_CHANGED_MODE
		return services.ErrBrowserUnavailable
	}
	scheme, _, _ := strings.Cut(url, ":")
	if !handlerAvailable(scheme) {
		return services.ErrBrowserUnavailable
	}
	file, err1 := windows.UTF16PtrFromString(url)
	verb, err2 := windows.UTF16PtrFromString("open")
	if err1 != nil || err2 != nil {
		return services.ErrBrowserUnavailable
	}
	// Sin interfaz de error del Shell: el mensaje accionable es el del Hub.
	info := shellExecuteInfo{mask: 0x400, verb: verb, file: file, show: windows.SW_SHOWNORMAL}
	info.size = uint32(unsafe.Sizeof(info))
	accepted, _, last := shellExecuteEx.Call(uintptr(unsafe.Pointer(&info)))
	if accepted == 0 {
		var code syscall.Errno
		errors.As(last, &code)
		fmt.Fprintf(os.Stderr, "account-login: shell-rejected win32=%d\n", uintptr(code))
		return services.ErrBrowserUnavailable
	}
	return nil
}

var shells = []string{"cmd.exe", "powershell.exe", "pwsh.exe", "wscript.exe", "cscript.exe", "rundll32.exe",
	"explorer.exe", "openwith.exe", "mshta.exe"}

// executable toma solo el ejecutable registrado; nunca se ejecuta su línea.
func executable(command string) string {
	if strings.TrimSpace(command) == "" || len(command) > 32768 {
		return ""
	}
	args, err := windows.DecomposeCommandLine(strings.TrimSpace(command))
	if err != nil || len(args) == 0 {
		return ""
	}
	path := args[0]
	if !filepath.IsAbs(path) || !strings.EqualFold(filepath.Ext(path), ".exe") ||
		slices.Contains(shells, strings.ToLower(filepath.Base(path))) {
		return ""
	}
	return path
}

func priority(name string) int {
	name = strings.ToLower(name)
	for rank, brand := range []string{"chrome", "edge", "firefox", "brave", "opera"} {
		if strings.Contains(name, brand) {
			return rank
		}
	}
	return 5
}

type installed struct {
	name, executable string
	hive             int
}

// registered lee el registro estándar de clientes de Internet, usuario primero.
func registered() []installed {
	var found []installed
	for hive, root := range []registry.Key{registry.CURRENT_USER, registry.LOCAL_MACHINE} {
		for _, view := range []uint32{registry.WOW64_64KEY, registry.WOW64_32KEY} {
			parent, err := registry.OpenKey(root, `SOFTWARE\Clients\StartMenuInternet`, registry.READ|view)
			if err != nil {
				continue
			}
			names, _ := parent.ReadSubKeyNames(4096) // recorrido acotado
			for _, name := range names {
				key, err := registry.OpenKey(parent, name+`\shell\open\command`, registry.QUERY_VALUE|view)
				if err != nil {
					continue
				}
				command, kind, err := key.GetStringValue("")
				key.Close()
				if err == nil && kind == registry.EXPAND_SZ {
					command, err = registry.ExpandString(command)
				}
				if err != nil {
					continue
				}
				path := executable(command)
				info, err := os.Stat(path)
				if path == "" || err != nil || !info.Mode().IsRegular() ||
					slices.ContainsFunc(found, func(b installed) bool { return b.executable == path }) {
					continue
				}
				found = append(found, installed{name, path, hive})
			}
			parent.Close()
		}
	}
	slices.SortStableFunc(found, func(a, b installed) int {
		return cmp.Or(cmp.Compare(a.hive, b.hive), cmp.Compare(priority(a.name), priority(b.name)),
			cmp.Compare(strings.ToLower(a.name), strings.ToLower(b.name)))
	})
	return found
}

// spawnBreakaway: el navegador es del usuario y no debe morir con el Job.
func spawnBreakaway(spawn func(breakaway bool) error) error {
	err := spawn(true)
	if !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		return err
	}
	fmt.Fprintln(os.Stderr, "account-login: breakaway-denied; retry-with-inherited-job")
	if err = spawn(false); err == nil {
		fmt.Fprintln(os.Stderr, "account-login: browser-inherited-job")
	}
	return err
}

// launch pasa la URL como un único argumento literal, sin %1, flags ni cmd.
func launch(path, url string, breakaway bool) *exec.Cmd {
	command := exec.Command(path, url)
	if breakaway {
		command.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_BREAKAWAY_FROM_JOB}
	}
	return command
}

func tryRegistered(browsers []installed, start func(installed) error) error {
	for _, b := range browsers {
		if err := start(b); err != nil {
			fmt.Fprintln(os.Stderr, "account-login: fallback-launch-failed")
			continue
		}
		// El nombre viene del registro: fuera líneas inyectadas y rutas.
		name := strings.Map(func(r rune) rune {
			if r == '-' || r == '_' || r == '.' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' {
				return r
			}
			return -1
		}, b.name)
		fmt.Fprintln(os.Stderr, "account-login: fallback-browser="+name[:min(len(name), 96)])
		return nil
	}
	fmt.Fprintln(os.Stderr, "account-login: no-browser; manual-link-available")
	return services.ErrBrowserUnavailable
}

func withFallback(primary, fallback func() error) error {
	if primary() == nil {
		return nil
	}
	return fallback()
}

// Open usa el navegador predeterminado y, si no puede, uno registrado.
func Open(url string) error {
	return withFallback(func() error { return openDefault(url) }, func() error {
		return tryRegistered(registered(), func(b installed) error {
			return spawnBreakaway(func(breakaway bool) error {
				command := launch(b.executable, url, breakaway)
				if err := command.Start(); err != nil {
					return err
				}
				return command.Process.Release()
			})
		})
	})
}
