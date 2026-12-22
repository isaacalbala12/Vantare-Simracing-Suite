package account

// Portapapeles de Windows con un dueño propio: sin historial ni nube, con
// relectura y reintentos cortos.

import (
	"encoding/binary"
	"slices"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"

	"vantare/core/internal/hubhost/module"
)

var (
	user32           = syscall.NewLazyDLL("user32.dll")
	kernel32         = syscall.NewLazyDLL("kernel32.dll")
	createWindow     = user32.NewProc("CreateWindowExW")
	destroyWindow    = user32.NewProc("DestroyWindow")
	openClipboard    = user32.NewProc("OpenClipboard")
	closeClipboard   = user32.NewProc("CloseClipboard")
	emptyClipboard   = user32.NewProc("EmptyClipboard")
	setClipboardData = user32.NewProc("SetClipboardData")
	getClipboardData = user32.NewProc("GetClipboardData")
	registerFormat   = user32.NewProc("RegisterClipboardFormatW")
	globalAlloc      = kernel32.NewProc("GlobalAlloc")
	globalFree       = kernel32.NewProc("GlobalFree")
	globalLock       = kernel32.NewProc("GlobalLock")
	globalUnlock     = kernel32.NewProc("GlobalUnlock")
	globalSize       = kernel32.NewProc("GlobalSize")
	copyMemory       = kernel32.NewProc("RtlMoveMemory")
)

const unicodeText = 13

func openWithRetry(open func() bool, wait func(time.Duration)) bool {
	if open() {
		return true
	}
	for _, ms := range []time.Duration{10, 20, 30} {
		wait(ms * time.Millisecond)
		if open() {
			return true
		}
	}
	return false
}

func copyText(value string) error {
	class, _ := syscall.UTF16PtrFromString("STATIC")
	const messageOnly = ^uintptr(2) // HWND_MESSAGE
	owner, _, _ := createWindow.Call(0, uintptr(unsafe.Pointer(class)), 0, 0, 0, 0, 0, 0, messageOnly, 0, 0, 0)
	if owner == 0 {
		return module.ErrIO
	}
	defer destroyWindow.Call(owner)
	if !openWithRetry(func() bool { ok, _, _ := openClipboard.Call(owner); return ok != 0 }, time.Sleep) {
		return module.ErrIO
	}
	defer closeClipboard.Call()
	if ok, _, _ := emptyClipboard.Call(); ok == 0 {
		return module.ErrIO
	}
	for _, name := range []string{"ExcludeClipboardContentFromMonitorProcessing",
		"CanIncludeInClipboardHistory", "CanUploadToCloudClipboard"} {
		wide, _ := syscall.UTF16PtrFromString(name)
		format, _, _ := registerFormat.Call(uintptr(unsafe.Pointer(wide)))
		if format == 0 || !transfer(format, make([]byte, 4)) {
			return module.ErrIO
		}
	}
	var bytes []byte
	for _, unit := range append(utf16.Encode([]rune(value)), 0) {
		bytes = binary.LittleEndian.AppendUint16(bytes, unit)
	}
	if !transfer(unicodeText, bytes) || !readBack(bytes) {
		return module.ErrIO
	}
	return nil
}

// transfer cede la memoria a Windows solo si SetClipboardData funciona.
func transfer(format uintptr, data []byte) bool {
	const movable = 2
	memory, _, _ := globalAlloc.Call(movable, uintptr(len(data)))
	if memory == 0 {
		return false
	}
	target, _, _ := globalLock.Call(memory)
	if target == 0 {
		globalFree.Call(memory)
		return false
	}
	copyMemory.Call(target, uintptr(unsafe.Pointer(&data[0])), uintptr(len(data)))
	globalUnlock.Call(memory)
	if ok, _, _ := setClipboardData.Call(format, memory); ok == 0 {
		globalFree.Call(memory)
		return false
	}
	return true
}

func readBack(want []byte) bool {
	handle, _, _ := getClipboardData.Call(unicodeText)
	if handle == 0 {
		return false
	}
	if size, _, _ := globalSize.Call(handle); size < uintptr(len(want)) {
		return false
	}
	source, _, _ := globalLock.Call(handle)
	if source == 0 {
		return false
	}
	defer globalUnlock.Call(handle)
	got := make([]byte, len(want))
	copyMemory.Call(uintptr(unsafe.Pointer(&got[0])), source, uintptr(len(want)))
	return slices.Equal(got, want)
}
