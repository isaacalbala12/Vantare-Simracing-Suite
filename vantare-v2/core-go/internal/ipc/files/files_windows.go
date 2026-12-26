package files

import (
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

// OpenShared abre para leer cualquier archivo que otro proceso pueda sustituir,
// borrar o rotar mientras se lee. Es la única forma de hacerlo: os.Open no
// comparte el borrado y bloquea al escritor.
func OpenShared(path string) (*os.File, error) { return open(path) }

// open comparte también el borrado, como std de Rust: os.Open no lo hace y
// mientras un lector tiene el documento abierto nadie puede reemplazarlo.
func open(path string) (*os.File, error) {
	handle, err := createFile(path, windows.GENERIC_READ)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	return os.NewFile(uintptr(handle), path), nil
}

func createFile(path string, access uint32) (windows.Handle, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, err
	}
	const share = windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE | windows.FILE_SHARE_DELETE
	return windows.CreateFile(name, access, share, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
}

func openLock(path, base string, nonBlocking bool) (*os.File, error) {
	if err := checkPath(base); err != nil {
		return nil, err
	}
	lock, err := os.OpenFile(base+".lock", os.O_CREATE|os.O_RDWR, 0666)
	if err != nil {
		return nil, fmt.Errorf("crear bloqueo para %s: %w", path, err)
	}
	flags := uint32(windows.LOCKFILE_EXCLUSIVE_LOCK)
	if nonBlocking {
		flags |= windows.LOCKFILE_FAIL_IMMEDIATELY
	}
	err = windows.LockFileEx(windows.Handle(lock.Fd()), flags, 0, ^uint32(0), ^uint32(0), new(windows.Overlapped))
	if err == nil {
		return lock, nil
	}
	closeErr := lock.Close()
	if nonBlocking && errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
		return nil, ErrBusy
	}
	return nil, fmt.Errorf("bloquear %s: %w", path, errors.Join(err, closeErr))
}

// held: otro programa tiene abierto el archivo.
func held(err error) bool {
	return errors.Is(err, windows.ERROR_ACCESS_DENIED) || errors.Is(err, windows.ERROR_SHARING_VIOLATION) ||
		errors.Is(err, windows.ERROR_LOCK_VIOLATION)
}

// replaceFile es el rename de std: MoveFileEx y, si el destino está abierto,
// renombrado con semántica POSIX.
func replaceFile(from, to string) error {
	a, err := windows.UTF16PtrFromString(from)
	if err != nil {
		return err
	}
	b, err := windows.UTF16PtrFromString(to)
	if err != nil {
		return err
	}
	err = windows.MoveFileEx(a, b, windows.MOVEFILE_REPLACE_EXISTING)
	if !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		return err
	}
	if posix := renamePOSIX(from, to); posix != nil {
		return errors.Join(err, posix)
	}
	return nil
}

func renamePOSIX(from, to string) error {
	full, err := windows.FullPath(to)
	if err != nil {
		return err
	}
	name, err := windows.UTF16FromString(full)
	if err != nil {
		return err
	}
	handle, err := createFile(from, windows.DELETE|windows.SYNCHRONIZE)
	if err != nil {
		return err
	}
	// FILE_RENAME_INFO: Flags, RootDirectory (alineado), FileNameLength en
	// bytes sin el cero final y el nombre.
	const header = 20
	info := make([]byte, header+2*len(name))
	const replaceIfExists, posixSemantics = 1, 2
	binary.LittleEndian.PutUint32(info, replaceIfExists|posixSemantics)
	binary.LittleEndian.PutUint32(info[16:], uint32(2*(len(name)-1)))
	for i, unit := range name {
		binary.LittleEndian.PutUint16(info[header+2*i:], unit)
	}
	err = windows.SetFileInformationByHandle(handle, windows.FileRenameInfoEx, unsafe.SliceData(info), uint32(len(info)))
	return errors.Join(err, windows.CloseHandle(handle))
}
