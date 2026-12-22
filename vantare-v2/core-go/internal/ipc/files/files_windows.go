package files

import (
	"errors"
	"fmt"
	"os"
	"syscall"
	"unsafe"
)

var kernel32 = syscall.NewLazyDLL("kernel32.dll")
var lockFileEx = kernel32.NewProc("LockFileEx")
var moveFileEx = kernel32.NewProc("MoveFileExW")

func openLock(path, base string, nonBlocking bool) (*os.File, error) {
	if err := checkPath(base); err != nil {
		return nil, err
	}
	lock, err := os.OpenFile(base+".lock", os.O_CREATE|os.O_RDWR, 0666)
	if err != nil {
		return nil, fmt.Errorf("crear bloqueo para %s: %w", path, err)
	}
	const exclusive = 2
	const failImmediately = 1
	flags := uintptr(exclusive)
	if nonBlocking {
		flags |= failImmediately
	}
	var overlapped syscall.Overlapped
	result, _, errno := lockFileEx.Call(lock.Fd(), flags, 0, 0xffffffff, 0xffffffff, uintptr(unsafe.Pointer(&overlapped)))
	if result != 0 {
		return lock, nil
	}
	lock.Close()
	if nonBlocking && errors.Is(errno, syscall.Errno(33)) {
		return nil, ErrBusy
	}
	return nil, fmt.Errorf("bloquear %s: %w", path, errno)
}
func replaceFile(from, to string) error {
	a, err := syscall.UTF16PtrFromString(from)
	if err != nil {
		return err
	}
	b, err := syscall.UTF16PtrFromString(to)
	if err != nil {
		return err
	}
	const replaceExisting = 1
	result, _, errno := moveFileEx.Call(uintptr(unsafe.Pointer(a)), uintptr(unsafe.Pointer(b)), replaceExisting)
	if result == 0 {
		return errno
	}
	return nil
}
