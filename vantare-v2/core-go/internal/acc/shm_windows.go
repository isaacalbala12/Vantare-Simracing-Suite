package acc

// Mappings de solo lectura y carpeta Documentos.

import (
	"bytes"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

var openFileMapping = windows.NewLazySystemDLL("kernel32.dll").NewProc("OpenFileMappingW")

var pageNames = [3]string{`Local\acpmf_physics`, `Local\acpmf_graphics`, `Local\acpmf_static`}

// NewAcc lee ACC en vivo. No abre el juego ni toca su configuración.
func NewAcc() *Acc {
	return newLive(func(kind int) (pageSource, error) {
		return openPage(pageNames[kind], pageSizes[kind])
	}, ConfigPath)
}

// ConfigPath es broadcasting.json dentro de la carpeta Documentos real de
// Windows (OneDrive la mueve).
func ConfigPath() (string, error) {
	documents, err := windows.KnownFolderPath(windows.FOLDERID_Documents, 0)
	if err != nil {
		return "", invalid("no se pudo localizar Documentos")
	}
	return filepath.Join(documents, "Assetto Corsa Competizione", "Config", "broadcasting.json"), nil
}

type mappedPage struct {
	mapping      windows.Handle
	address      uintptr
	view         []byte
	first, again []byte
}

func openPage(name string, size int) (pageSource, error) {
	wideName, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return nil, err
	}
	handle, _, err := openFileMapping.Call(windows.FILE_MAP_READ, 0, uintptr(unsafe.Pointer(wideName)))
	if handle == 0 {
		return nil, err
	}
	p := &mappedPage{mapping: windows.Handle(handle), first: make([]byte, size), again: make([]byte, size)}
	p.address, err = windows.MapViewOfFile(p.mapping, windows.FILE_MAP_READ, 0, 0, uintptr(size))
	if err != nil {
		_ = p.Close()
		return nil, err
	}
	// El mapping garantiza la extensión pedida hasta Close; el GC no la toca.
	p.view = unsafe.Slice(*(**byte)(unsafe.Pointer(&p.address)), size)
	return p, nil
}

// stable: con packetId, debe ser el mismo antes, durante y después de copiar;
// sin él (static), dos copias iguales.
func (p *mappedPage) stable(numbered bool) ([]byte, error) {
	for range 4 {
		var before [4]byte
		copy(before[:], p.view)
		copy(p.first, p.view)
		if numbered {
			if bytes.Equal(before[:], p.view[:4]) && bytes.Equal(before[:], p.first[:4]) {
				return p.first, nil
			}
		} else if copy(p.again, p.view); bytes.Equal(p.first, p.again) {
			return p.first, nil
		}
	}
	return nil, errUnstable
}

func (p *mappedPage) Close() error {
	var view, mapping error
	if p.address != 0 {
		p.view = nil
		view = windows.UnmapViewOfFile(p.address)
		p.address = 0
	}
	if p.mapping != 0 {
		mapping = windows.CloseHandle(p.mapping)
		p.mapping = 0
	}
	if view != nil {
		return view
	}
	return mapping
}
