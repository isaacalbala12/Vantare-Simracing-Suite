package license

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"vantare/core/internal/services"
)

var regGetValue = windows.NewLazySystemDLL("advapi32.dll").NewProc("RegGetValueW")

func longPath(path string) (string, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return "", services.ErrStorage
	}
	if !strings.HasPrefix(path, `\\?\`) {
		if strings.HasPrefix(path, `\\`) {
			path = `\\?\UNC\` + path[2:]
		} else {
			path = `\\?\` + path
		}
	}
	return path, nil
}

func privateName(path string) (*uint16, error) {
	path, err := longPath(path)
	if err != nil {
		return nil, err
	}
	return windows.UTF16PtrFromString(path)
}

func PrivateACL(path string) error {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return services.ErrStorage
	}
	sid := user.User.Sid.String()
	if sid == "" {
		return services.ErrStorage
	}
	descriptor, err := windows.SecurityDescriptorFromString("D:P(A;OICI;FA;;;" + sid + ")")
	if err != nil {
		return services.ErrStorage
	}
	dacl, _, err := descriptor.DACL()
	if err != nil || dacl == nil {
		return services.ErrStorage
	}
	name, err := longPath(path)
	if err != nil {
		return err
	}
	const flags = windows.DACL_SECURITY_INFORMATION | windows.PROTECTED_DACL_SECURITY_INFORMATION
	if windows.SetNamedSecurityInfo(name, windows.SE_FILE_OBJECT, flags, nil, nil, dacl, nil) != nil {
		return services.ErrStorage
	}
	return nil
}

func exclusive(path string) (func() error, error) {
	name, err := privateName(path)
	if err != nil {
		return nil, services.ErrStorage
	}
	handle, err := windows.CreateFile(name, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_ALWAYS, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
		return nil, services.ErrBusy
	}
	if err != nil {
		return nil, services.ErrStorage
	}
	return func() error { return windows.CloseHandle(handle) }, nil
}

// busyRetry repite con espera corta (unos 130 ms en total) lo que otro programa
// impide un momento: un antivirus o una copia con el archivo abierto.
func busyRetry(op func() error) error {
	for wait := time.Millisecond; ; wait *= 2 {
		err := op()
		busy := errors.Is(err, windows.ERROR_ACCESS_DENIED) || errors.Is(err, windows.ERROR_SHARING_VIOLATION) ||
			errors.Is(err, windows.ERROR_LOCK_VIOLATION)
		if !busy || wait > 64*time.Millisecond {
			return err
		}
		time.Sleep(wait)
	}
}

// openShared opens for reading like Rust's File::open. os.Open asks for backup
// semantics, which lets a privileged process read past another owner's share
// mode and would turn an I/O failure into readable data.
func openShared(path string) (*os.File, error) {
	name, err := privateName(path)
	if err != nil {
		return nil, err
	}
	const share = windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE | windows.FILE_SHARE_DELETE
	var handle windows.Handle
	err = busyRetry(func() (err error) {
		handle, err = windows.CreateFile(name, windows.GENERIC_READ, share, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
		return err
	})
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(handle), path), nil
}

// removeFile never removes a directory, unlike os.Remove.
func removeFile(path string) error {
	name, err := privateName(path)
	if err != nil {
		return err
	}
	return busyRetry(func() error { return windows.DeleteFile(name) })
}

func move(from, to string, flags uint32) error {
	source, e1 := privateName(from)
	target, e2 := privateName(to)
	if e1 != nil || e2 != nil || busyRetry(func() error { return windows.MoveFileEx(source, target, flags) }) != nil {
		return services.ErrStorage
	}
	return nil
}

func protect(bytes []byte, context string) ([]byte, error) {
	return crypt(bytes, context, false)
}

func unprotect(bytes []byte, context string) ([]byte, error) {
	return crypt(bytes, context, true)
}

func crypt(bytes []byte, context string, decrypt bool) ([]byte, error) {
	if uint64(len(bytes)) > 1<<32-1 {
		return nil, services.ErrTooLarge
	}
	if uint64(len(context)) > 1<<32-1 {
		return nil, services.ErrStorage
	}
	input := windows.DataBlob{Size: uint32(len(bytes)), Data: unsafe.SliceData(bytes)}
	entropy := windows.DataBlob{Size: uint32(len(context)), Data: unsafe.StringData(context)}
	var output windows.DataBlob
	var err error
	if decrypt {
		err = windows.CryptUnprotectData(&input, nil, &entropy, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &output)
	} else {
		err = windows.CryptProtectData(&input, nil, &entropy, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &output)
	}
	if err != nil || output.Data == nil {
		return nil, dpapiFailure(decrypt, err)
	}
	native := unsafe.Slice(output.Data, int(output.Size))
	result := append([]byte{}, native...)
	clear(native)
	_, _ = windows.LocalFree(windows.Handle(uintptr(unsafe.Pointer(output.Data))))
	return result, nil
}

// dpapiFailure separa lo que está dañado, y se puede apartar, de un fallo
// pasajero, tras el que lo guardado debe seguir en su sitio.
func dpapiFailure(decrypt bool, err error) error {
	if decrypt {
		switch err {
		case syscall.Errno(13), syscall.Errno(86), syscall.Errno(87), syscall.Errno(0x80090005), syscall.Errno(0x8009000b):
			return services.ErrCorrupt
		}
	}
	return services.ErrStorage
}

func LegacyFingerprint() (string, error) {
	path, _ := windows.UTF16PtrFromString(`SOFTWARE\Microsoft\Cryptography`)
	name, _ := windows.UTF16PtrFromString("MachineGuid")
	var buffer [256]uint16
	defer clear(buffer[:])
	size := uint32(unsafe.Sizeof(buffer))
	const rtRegSZ = 2
	status, _, _ := regGetValue.Call(uintptr(windows.HKEY_LOCAL_MACHINE), uintptr(unsafe.Pointer(path)), uintptr(unsafe.Pointer(name)), rtRegSZ, 0, uintptr(unsafe.Pointer(&buffer)), uintptr(unsafe.Pointer(&size)))
	if status != 0 || size < 4 || size > 512 || size%2 != 0 || buffer[size/2-1] != 0 {
		return "", services.ErrStorage
	}
	return fingerprint(buffer[:size/2-1])
}
