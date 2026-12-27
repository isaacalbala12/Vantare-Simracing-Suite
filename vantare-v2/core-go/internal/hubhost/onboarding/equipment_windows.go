package onboarding

import (
	"encoding/binary"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

var (
	kernel32      = windows.NewLazySystemDLL("kernel32.dll")
	memoryStatus  = kernel32.NewProc("GlobalMemoryStatusEx")
	processorInfo = kernel32.NewProc("GetLogicalProcessorInformationEx")
	createFactory = windows.NewLazySystemDLL("dxgi.dll").NewProc("CreateDXGIFactory1")
)

// IID_IDXGIFactory1
var factoryIID = windows.GUID{Data1: 0x770aae78, Data2: 0xf26f, Data3: 0x4dba,
	Data4: [8]byte{0xa8, 0x29, 0x25, 0x3c, 0x83, 0xd1, 0xb3, 0x87}}

// Detect solo lee: sin procesos, WMI ni red.
func Detect() Equipment {
	var e Equipment
	memory := struct {
		Length, Load uint32
		Total        uint64
		_            [6]uint64
	}{Length: 64}
	if ok, _, _ := memoryStatus.Call(uintptr(unsafe.Pointer(&memory))); ok != 0 && memory.Total > 0 {
		e.ramBytes = memory.Total
		gb := uint32((memory.Total + 1<<30 - 1) >> 30)
		e.RAMGb = &gb
	}
	if key, err := registry.OpenKey(registry.LOCAL_MACHINE, `HARDWARE\DESCRIPTION\System\CentralProcessor\0`, registry.QUERY_VALUE); err == nil {
		if name, kind, err := key.GetStringValue("ProcessorNameString"); err == nil && kind == registry.SZ && len(name) < 256 {
			e.CPU = cpuLabel(name)
		}
		key.Close()
	}
	e.Cores = cores()
	e.GPU = gpu()
	return e
}

func cores() *uint32 {
	var size uint32
	processorInfo.Call(0, 0, uintptr(unsafe.Pointer(&size))) // RelationProcessorCore
	if size == 0 || size > 1<<20 {
		return nil
	}
	buffer := make([]byte, size)
	ok, _, _ := processorInfo.Call(0, uintptr(unsafe.Pointer(&buffer[0])), uintptr(unsafe.Pointer(&size)))
	if ok == 0 || int(size) > len(buffer) {
		return nil
	}
	return countCores(buffer[:size])
}

// countCores rechaza registros truncados o que no avanzan.
func countCores(b []byte) *uint32 {
	var n uint32
	for len(b) > 0 {
		if len(b) < 8 || binary.LittleEndian.Uint32(b) != 0 {
			return nil
		}
		size := int(binary.LittleEndian.Uint32(b[4:]))
		if size < 8 || size > len(b) {
			return nil
		}
		b = b[size:]
		n++
	}
	if n == 0 {
		return nil
	}
	return &n
}

// com llama a la función index de la tabla virtual de una interfaz COM.
func com(object unsafe.Pointer, index int, args ...uintptr) uintptr {
	table := *(*unsafe.Pointer)(object)
	method := *(*uintptr)(unsafe.Add(table, index*int(unsafe.Sizeof(uintptr(0)))))
	r, _, _ := syscall.SyscallN(method, append([]uintptr{uintptr(object)}, args...)...)
	return r
}

func gpu() *string {
	const release, enumAdapters1, getDesc1 = 2, 12, 10
	var factory unsafe.Pointer
	r, _, _ := createFactory.Call(uintptr(unsafe.Pointer(&factoryIID)), uintptr(unsafe.Pointer(&factory)))
	if int32(r) < 0 || factory == nil {
		return nil
	}
	defer com(factory, release)
	for i := range 32 {
		var adapter unsafe.Pointer
		if int32(com(factory, enumAdapters1, uintptr(i), uintptr(unsafe.Pointer(&adapter)))) < 0 || adapter == nil {
			break
		}
		var desc struct {
			Name                  [GPUUTF16Limit]uint16
			IDs                   [4]uint32
			Video, System, Shared uintptr
			LUID                  [2]uint32
			Flags                 uint32
		}
		ok := int32(com(adapter, getDesc1, uintptr(unsafe.Pointer(&desc)))) >= 0
		com(adapter, release)
		if ok {
			if name := gpuLabel(desc.Flags, desc.Name[:]); name != nil {
				return name
			}
		}
	}
	return nil
}
