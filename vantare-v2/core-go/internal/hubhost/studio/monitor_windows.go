package studio

import (
	"runtime"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32                  = windows.NewLazySystemDLL("user32.dll")
	procEnumDisplayMonitors = user32.NewProc("EnumDisplayMonitors")
	procGetMonitorInfo      = user32.NewProc("GetMonitorInfoW")
	procSetThreadDpi        = user32.NewProc("SetThreadDpiAwarenessContext")
	procGetDpiForMonitor    = windows.NewLazySystemDLL("shcore.dll").NewProc("GetDpiForMonitor")
)

type monitorInfo struct {
	size          uint32
	monitor, work windows.Rect
	flags         uint32
}

// Los callbacks de Windows no se liberan: uno solo, con su resultado bajo cerrojo.
var (
	enumLock sync.Mutex
	found    []Monitor
	collect  = sync.OnceValue(func() uintptr {
		return windows.NewCallback(func(handle, _, _, _ uintptr) uintptr {
			info := monitorInfo{size: uint32(unsafe.Sizeof(monitorInfo{}))}
			if ok, _, _ := procGetMonitorInfo.Call(handle, uintptr(unsafe.Pointer(&info))); ok == 0 {
				return 1
			}
			var x, y uint32
			const effectiveDpi, primary = 0, 1
			result, _, _ := procGetDpiForMonitor.Call(handle, effectiveDpi,
				uintptr(unsafe.Pointer(&x)), uintptr(unsafe.Pointer(&y)))
			if int32(result) < 0 || x == 0 || x != y {
				return 1
			}
			r := info.monitor
			if m, ok := monitorFrom(r.Left, r.Top, r.Right, r.Bottom, x, info.flags&primary != 0); ok && len(found) < monitorLimit {
				found = append(found, m)
			}
			return 1
		})
	})
)

// snapshotMonitors lee los monitores sin cambiar el DPI del proceso: solo el
// del hilo, y lo restaura.
func snapshotMonitors() []Monitor {
	enumLock.Lock()
	defer enumLock.Unlock()
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	const perMonitorAwareV2 = ^uintptr(3) // -4
	previous, _, _ := procSetThreadDpi.Call(perMonitorAwareV2)
	if previous == 0 {
		return nil
	}
	defer procSetThreadDpi.Call(previous)
	found = nil
	procEnumDisplayMonitors.Call(0, 0, collect(), 0)
	return found
}

// lockNow toma sin esperar el cerrojo que comparten quienes guardan path+".lock".
func lockNow(path string) (release func(), busy bool, err error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, false, err
	}
	file, err := windows.CreateFile(name, windows.GENERIC_WRITE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil,
		windows.OPEN_ALWAYS, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, false, err
	}
	err = windows.LockFileEx(file, windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY,
		0, ^uint32(0), ^uint32(0), new(windows.Overlapped))
	if err != nil {
		windows.CloseHandle(file)
		return nil, err == windows.ERROR_LOCK_VIOLATION, err
	}
	return func() { windows.CloseHandle(file) }, false, nil
}
