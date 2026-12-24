package supervisor

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	noWindow       = 0x08000000
	messageBoxYes  = 6
	maxWaitObjects = 64
)

var consoleHandler = windows.NewLazySystemDLL("kernel32.dll").NewProc("SetConsoleCtrlHandler")

func ObjectName(kind, instance string) string {
	user, ok := os.LookupEnv("USERNAME")
	if !ok {
		user = "usuario"
	}
	name := `Global\vantare-` + kind + "-" + user
	if instance != "" {
		name += "-" + instance
	}
	return name
}

func milliseconds(d time.Duration) uint32 {
	return uint32(min(max(0, d.Milliseconds()), int64(windows.INFINITE-1)))
}

func acquireInstance(name string, wait time.Duration) (windows.Handle, error) {
	wide, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return 0, err
	}
	handle, err := windows.CreateMutex(nil, true, wide)
	switch {
	case err == nil:
		return handle, nil
	case errors.Is(err, windows.ERROR_ACCESS_DENIED):
		return 0, nil
	case !errors.Is(err, windows.ERROR_ALREADY_EXISTS):
		return 0, err
	}
	status, err := windows.WaitForSingleObject(handle, milliseconds(wait))
	if err == nil && (status == windows.WAIT_OBJECT_0 || status == windows.WAIT_ABANDONED) {
		return handle, nil
	}
	windows.CloseHandle(handle)
	return 0, err
}

func createEvent(name string, manual bool) (windows.Handle, error) {
	wide, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return 0, err
	}
	var reset uint32
	if manual {
		reset = 1
	}
	return windows.CreateEvent(nil, reset, 0, wide)
}

func Signal(kind, instance string) error {
	wide, err := windows.UTF16PtrFromString(ObjectName(kind, instance))
	if err != nil {
		return err
	}
	handle, err := windows.OpenEvent(windows.EVENT_MODIFY_STATE, false, wide)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(handle)
	return windows.SetEvent(handle)
}

func closingSignaled(instance string) (bool, error) {
	wide, err := windows.UTF16PtrFromString(ObjectName("launcher-closing", instance))
	if err != nil {
		return false, err
	}
	handle, err := windows.OpenEvent(windows.SYNCHRONIZE, false, wide)
	if err != nil {
		return false, nil
	}
	defer windows.CloseHandle(handle)
	return signaled(handle)
}

func signaled(handle windows.Handle) (bool, error) {
	status, err := windows.WaitForSingleObject(handle, 0)
	return status == windows.WAIT_OBJECT_0, err
}

func withConsoleStop(stop windows.Handle) (func(), error) {
	handler := syscall.NewCallback(func(uint32) uintptr {
		_ = windows.SetEvent(stop)
		return 1
	})
	result, _, err := consoleHandler.Call(handler, 1)
	if result == 0 {
		return nil, err
	}
	return func() { consoleHandler.Call(handler, 0) }, nil
}

func adoptSelfInJob() error {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return err
	}
	var limits windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE | windows.JOB_OBJECT_LIMIT_BREAKAWAY_OK
	_, err = windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits)))
	runtime.KeepAlive(&limits)
	if err == nil {
		err = windows.AssignProcessToJobObject(job, windows.CurrentProcess())
	}
	if err != nil {
		windows.CloseHandle(job)
		return err
	}
	// The kernel closes this non-inheritable handle on process exit.
	return nil
}

func defaultPhoto() (string, error) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return "", err
	}
	return "vantare-core-" + user.User.Sid.String(), nil
}

func messageBox(title, message string, flags uint32) (int32, error) {
	text, err := windows.UTF16PtrFromString(message)
	if err != nil {
		return 0, err
	}
	caption, err := windows.UTF16PtrFromString(title)
	if err != nil {
		return 0, err
	}
	return windows.MessageBox(0, text, caption, flags)
}

func previousStillClosing() error {
	_, err := messageBox("Vantare", "Vantare todavía se está cerrando y guardando tu última grabación. Espera unos segundos y vuelve a abrirlo.", windows.MB_ICONINFORMATION|windows.MB_OK)
	return err
}

func notifyBusy() error {
	_, err := messageBox("Vantare", "Otro programa (un antivirus o el instalador) está usando archivos de Vantare. No se ha cambiado nada. Vuelve a abrir Vantare en un momento.", windows.MB_ICONINFORMATION|windows.MB_OK)
	return err
}

func notifyBack(message string) error {
	_, err := messageBox("Vantare · Se ha vuelto a la versión anterior", message, windows.MB_ICONINFORMATION|windows.MB_OK)
	return err
}

// askPrevious: con No o Cancelar, quien llama explica cómo reinstalar.
func askPrevious(version, date string) (bool, error) {
	choice, err := messageBox("Vantare no se abre", fmt.Sprintf("Vantare no se abre. ¿Abrir la versión anterior (%s), con tus datos del %s? Los de ahora se guardan en este equipo.", version, date), windows.MB_ICONWARNING|windows.MB_YESNOCANCEL)
	return choice == messageBoxYes, err
}

// repairNotice dice qué hacer cuando no queda ninguna versión que abra.
const repairNotice = "Vantare no se puede abrir. Tus datos están a salvo en este equipo. Para volver a usarlo, instálalo otra vez con el Setup: los recupera solo. ¿Abrir la página de descargas?"

func offerRepair() error {
	choice, err := messageBox("Vantare · Hay que reinstalar", repairNotice, windows.MB_ICONERROR|windows.MB_YESNO)
	if err != nil {
		return err
	}
	if choice == messageBoxYes {
		cmd := exec.Command("explorer.exe", "https://github.com/isaacalbala12/Vantare-Downloads/releases")
		if err := cmd.Start(); err != nil {
			return err
		}
		return cmd.Process.Release()
	}
	return nil
}

func processHandle(p *os.Process) (windows.Handle, error) {
	var handle windows.Handle
	// Calls that use this handle run on the same thread that calls Wait.
	err := p.WithHandle(func(h uintptr) { handle = windows.Handle(h) })
	return handle, err
}

func waitOn(handles []windows.Handle, timeout time.Duration) (uint32, error) {
	if len(handles) == 0 {
		time.Sleep(timeout)
		return uint32(windows.WAIT_TIMEOUT), nil
	}
	if len(handles) > maxWaitObjects {
		return 0, fmt.Errorf("demasiados procesos supervisados: %d", len(handles))
	}
	return windows.WaitForMultipleObjects(handles, false, milliseconds(timeout))
}
