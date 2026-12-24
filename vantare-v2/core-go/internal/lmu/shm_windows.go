package lmu

import (
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
	"unsafe"

	"golang.org/x/sys/windows"

	"vantare/core/internal/adapter"
)

var (
	openFileMapping     = windows.NewLazySystemDLL("kernel32.dll").NewProc("OpenFileMappingW")
	errSeveralProcesses = errors.New("hay varios procesos LMU; no se puede elegir una fuente única")
)

type runningSource struct {
	process, mapping windows.Handle
	address          uintptr
	view             []byte
	build, product   string
}

func openRunning() (*runningSource, error) {
	source, err := openSource()
	if err != nil {
		return nil, openError(err)
	}
	if !verifiedBuild(source.build, source.product) {
		_ = source.Close()
		return nil, adapter.RejectedError(fmt.Sprintf("build de LMU %s sin layout verificado", source.build))
	}
	return source, nil
}

// openError: varios LMU es un rechazo con diagnóstico; todo lo demás, que no
// hay juego al que leer.
func openError(err error) error {
	if errors.Is(err, errSeveralProcesses) {
		return adapter.RejectedError(err.Error())
	}
	return adapter.ErrDisconnected
}

func openSource() (*runningSource, error) {
	pid, err := findLMU()
	if err != nil {
		return nil, err
	}
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE, false, pid)
	if err != nil {
		return nil, err
	}
	s := &runningSource{process: handle}
	opened := false
	defer func() {
		if !opened {
			_ = s.Close()
		}
	}()
	var executable [32768]uint16
	size := uint32(len(executable))
	if err = windows.QueryFullProcessImageName(handle, 0, &executable[0], &size); err != nil {
		return nil, err
	}
	path := windows.UTF16ToString(executable[:size])
	if !utf8.ValidString(path) {
		return nil, errors.New("ruta del proceso de LMU inválida")
	}
	file, product, err := readVersion(path)
	if err != nil {
		return nil, err
	}
	if err = s.alive(); err != nil {
		return nil, err
	}
	if err = s.mapReadOnly("LMU_Data"); err != nil {
		return nil, err
	}
	if err = s.alive(); err != nil {
		return nil, err
	}
	s.build, s.product = file, product
	opened = true
	return s, nil
}

func (s *runningSource) mapReadOnly(name string) error {
	wide, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return err
	}
	mapping, _, err := openFileMapping.Call(windows.FILE_MAP_READ, 0, uintptr(unsafe.Pointer(wide)))
	if mapping == 0 {
		return err
	}
	s.mapping = windows.Handle(mapping)
	s.address, err = windows.MapViewOfFile(s.mapping, windows.FILE_MAP_READ, 0, 0, objectOutSize)
	if err != nil {
		return err
	}
	// The Win32 mapping owns this address and guarantees the requested extent
	// until Close unmaps it. GC does not own the mapped bytes.
	s.view = unsafe.Slice(*(**byte)(unsafe.Pointer(&s.address)), objectOutSize)
	return nil
}

func (s *runningSource) alive() error {
	state, err := windows.WaitForSingleObject(s.process, 0)
	if err != nil {
		return err
	}
	if state != uint32(windows.WAIT_TIMEOUT) {
		return adapter.ErrDisconnected
	}
	return nil
}

// read deja en destination solo lo que usa el traductor (eachUsed); el resto es
// de lecturas anteriores.
func (s *runningSource) read(destination, _ []byte) error {
	return whileAlive(s.alive, func() error { return readUsed(destination, s.view) })
}

// readAll copia la imagen entera.
func (s *runningSource) readAll(destination, scratch []byte) error {
	return whileAlive(s.alive, func() error {
		return readStable(destination, scratch, func(target []byte) error {
			copy(target, s.view)
			return nil
		})
	})
}

// whileAlive lee solo con el juego vivo antes y después: lo que queda mapeado de
// un proceso muerto no es una foto.
func whileAlive(alive, read func() error) error {
	if err := alive(); err != nil {
		return err
	}
	if err := read(); err != nil {
		return err
	}
	return alive()
}

func (s *runningSource) Close() error {
	var view, mapping, process error
	if s.address != 0 {
		s.view = nil
		view = windows.UnmapViewOfFile(s.address)
		s.address = 0
	}
	if s.mapping != 0 {
		mapping = windows.CloseHandle(s.mapping)
		s.mapping = 0
	}
	if s.process != 0 {
		process = windows.CloseHandle(s.process)
		s.process = 0
	}
	return firstError(view, mapping, process)
}

// isLMU compara solo letras ASCII: EqualFold plegaría además otras runas, y
// una de esas no mide lo mismo.
func isLMU(name string) bool {
	const executable = "Le Mans Ultimate.exe"
	return len(name) == len(executable) && strings.EqualFold(name, executable)
}

// verifiedBuild: build fijada, con versión de archivo y de producto idénticas.
func verifiedBuild(file, product string) bool { return file == product && supportsBuild(file) }

func formatVersion(ms, ls uint32) string {
	return fmt.Sprintf("%d.%d.%d.%d", ms>>16, ms&65535, ls>>16, ls&65535)
}

func findLMU() (uint32, error) {
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return 0, err
	}
	defer windows.CloseHandle(snapshot)
	entry := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	var pid uint32
	for err = windows.Process32First(snapshot, &entry); err == nil; err = windows.Process32Next(snapshot, &entry) {
		name := windows.UTF16ToString(entry.ExeFile[:])
		if isLMU(name) {
			if pid != 0 {
				return 0, errSeveralProcesses
			}
			pid = entry.ProcessID
		}
	}
	if !errors.Is(err, windows.ERROR_NO_MORE_FILES) {
		return 0, err
	}
	if pid == 0 {
		return 0, adapter.ErrDisconnected
	}
	return pid, nil
}

func readVersion(executable string) (string, string, error) {
	var unused windows.Handle
	size, err := windows.GetFileVersionInfoSize(executable, &unused)
	if err != nil {
		return "", "", err
	}
	if size == 0 {
		return "", "", errors.New("tamaño de versión inválido")
	}
	data := make([]byte, size)
	if err = windows.GetFileVersionInfo(executable, 0, size, unsafe.Pointer(&data[0])); err != nil {
		return "", "", err
	}
	var fixed *windows.VS_FIXEDFILEINFO
	if err = windows.VerQueryValue(unsafe.Pointer(&data[0]), "\\", unsafe.Pointer(&fixed), &size); err != nil {
		return "", "", err
	}
	if fixed == nil || uintptr(size) < unsafe.Sizeof(*fixed) || fixed.Signature != 0xfeef04bd {
		return "", "", errors.New("firma de versión fija inválida")
	}
	return formatVersion(fixed.FileVersionMS, fixed.FileVersionLS), formatVersion(fixed.ProductVersionMS, fixed.ProductVersionLS), nil
}
