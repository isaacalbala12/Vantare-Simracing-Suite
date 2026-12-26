// Package process: la frontera Win32 del anfitrión. El hijo nace ya dentro de un
// job no heredado que lo mata al cerrarse, y solo cruzan sus tres handles.
package process

import (
	"errors"
	"os"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

var errExit = errors.New("hub: child is still running")

// Child es un proceso dentro de su job. Cerrar el job mata a sus descendientes.
type Child struct {
	process, job windows.Handle
	pid          uint32
	exit         *uint32
}

func newJob() (windows.Handle, error) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return 0, err
	}
	limits := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits))); err != nil {
		windows.CloseHandle(job)
		return 0, err
	}
	return job, nil
}

// Spawn arranca executable con exactamente env como entorno y sin consola; su
// entrada y salida van a NUL y sus errores a stderr.
func Spawn(executable string, args, env []string, stderr *os.File) (*Child, error) {
	nul, err := os.OpenFile(os.DevNull, os.O_RDWR, 0)
	if err != nil {
		return nil, err
	}
	defer nul.Close()
	job, err := newJob()
	if err != nil {
		return nil, err
	}
	child, err := spawn(executable, args, env, nul, stderr, job)
	if err != nil {
		windows.CloseHandle(job)
		return nil, err
	}
	return child, nil
}

const (
	procThreadAttributeHandleList = 0x00020002
	procThreadAttributeJobList    = 0x0002000D
)

func spawn(executable string, args, env []string, nul, stderr *os.File, job windows.Handle) (*Child, error) {
	var line strings.Builder
	for i, arg := range append([]string{executable}, args...) {
		if i > 0 {
			line.WriteByte(' ')
		}
		line.WriteString(syscall.EscapeArg(arg))
	}
	application, err := windows.UTF16PtrFromString(executable)
	if err != nil {
		return nil, err
	}
	command, err := windows.UTF16PtrFromString(line.String())
	if err != nil {
		return nil, err
	}
	// El bloque de entorno va ordenado sin mirar mayúsculas y con doble cero.
	env = slices.Clone(env)
	slices.SortFunc(env, func(a, b string) int { return strings.Compare(strings.ToUpper(a), strings.ToUpper(b)) })
	var block []uint16
	for _, entry := range env {
		if strings.ContainsRune(entry, 0) {
			return nil, syscall.EINVAL
		}
		block = append(block, utf16.Encode([]rune(entry))...)
		block = append(block, 0)
	}
	block = append(block, 0)
	if len(env) == 0 {
		block = []uint16{0, 0}
	}
	handles := []windows.Handle{windows.Handle(nul.Fd()), windows.Handle(stderr.Fd())}
	if handles[1] == handles[0] {
		handles = handles[:1]
	}
	for _, h := range handles {
		if err := windows.SetHandleInformation(h, windows.HANDLE_FLAG_INHERIT, windows.HANDLE_FLAG_INHERIT); err != nil {
			return nil, err
		}
		defer windows.SetHandleInformation(h, windows.HANDLE_FLAG_INHERIT, 0)
	}
	attributes, err := windows.NewProcThreadAttributeList(2)
	if err != nil {
		return nil, err
	}
	defer attributes.Delete()
	jobs := []windows.Handle{job}
	if err := attributes.Update(procThreadAttributeJobList, unsafe.Pointer(&jobs[0]), unsafe.Sizeof(jobs[0])); err != nil {
		return nil, err
	}
	if err := attributes.Update(procThreadAttributeHandleList, unsafe.Pointer(&handles[0]), uintptr(len(handles))*unsafe.Sizeof(handles[0])); err != nil {
		return nil, err
	}
	startup := windows.StartupInfoEx{ProcThreadAttributeList: attributes.List()}
	startup.Cb = uint32(unsafe.Sizeof(startup))
	startup.Flags = windows.STARTF_USESTDHANDLES
	startup.StdInput = windows.Handle(nul.Fd())
	startup.StdOutput = windows.Handle(nul.Fd())
	startup.StdErr = windows.Handle(stderr.Fd())
	var info windows.ProcessInformation
	// El job va en los atributos: no hay ventana entre crear y asignar.
	err = windows.CreateProcess(application, command, nil, nil, true,
		windows.EXTENDED_STARTUPINFO_PRESENT|windows.CREATE_UNICODE_ENVIRONMENT|windows.CREATE_NO_WINDOW,
		&block[0], nil, &startup.StartupInfo, &info)
	runtime.KeepAlive(jobs)
	runtime.KeepAlive(handles)
	if err != nil {
		return nil, err
	}
	windows.CloseHandle(info.Thread)
	return &Child{process: info.Process, job: job, pid: info.ProcessId}, nil
}

// PID del hijo.
func (c *Child) PID() uint32 { return c.pid }

// Exited devuelve el código de salida si ya ha salido.
func (c *Child) Exited(wait time.Duration) (code uint32, exited bool, err error) {
	if c.exit != nil {
		return *c.exit, true, nil
	}
	state, err := windows.WaitForSingleObject(c.process, uint32(wait.Milliseconds()))
	if state == uint32(windows.WAIT_TIMEOUT) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	if err := windows.GetExitCodeProcess(c.process, &code); err != nil {
		return 0, false, err
	}
	c.exit = &code
	return code, true, nil
}

// Close deja que Electron termine su cierre y después recoge incluso a un hijo
// atascado, con sus descendientes.
func (c *Child) Close() error {
	_, exited, _ := c.Exited(250 * time.Millisecond)
	var err error
	if !exited {
		if err = windows.TerminateJobObject(c.job, 1); err == nil {
			if _, exited, _ = c.Exited(5 * time.Second); !exited {
				err = errExit
			}
		}
	}
	return errors.Join(err, windows.CloseHandle(c.job), windows.CloseHandle(c.process))
}

// ControlClosed mira, sin bloquear ni dejar un hilo esperando, si el dueño ha
// soltado la entrada de control.
func ControlClosed() bool {
	handle, err := windows.GetStdHandle(windows.STD_INPUT_HANDLE)
	if err != nil {
		return true
	}
	return closedPipe(handle)
}

var peekNamedPipe = windows.NewLazySystemDLL("kernel32.dll").NewProc("PeekNamedPipe")

func closedPipe(handle windows.Handle) bool {
	if handle == 0 || handle == windows.InvalidHandle {
		return true
	}
	var available uint32
	if ok, _, _ := peekNamedPipe.Call(uintptr(handle), 0, 0, 0, uintptr(unsafe.Pointer(&available)), 0); ok == 0 {
		return true
	}
	if available == 0 {
		return false
	}
	// Un solo dueño vacía lo que ya está disponible.
	var buffer [256]byte
	var read uint32
	err := windows.ReadFile(handle, buffer[:min(available, 256)], &read, nil)
	return err != nil || read == 0
}
