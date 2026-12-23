package calendar

// La hora local se pregunta a Windows en cada cálculo: time.Local la lee una sola
// vez y un cambio de zona con la app abierta movería avisos y lanzamientos.

import (
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// zone es el desfase (ms) de la hora local en un instante.
type zone func(ms int64) int64

func zoneOf(location *time.Location) zone {
	return func(ms int64) int64 {
		_, offset := time.UnixMilli(ms).In(location).Zone()
		return int64(offset) * 1000
	}
}

// wall es la hora de pared de un instante, escrita como si fuera UTC.
func (z zone) wall(ms int64) time.Time { return utc(ms + z(ms)) }

var (
	kernel32 = windows.NewLazySystemDLL("kernel32.dll")
	forYear  = kernel32.NewProc("GetTimeZoneInformationForYear")
	toLocal  = kernel32.NewProc("SystemTimeToTzSpecificLocalTime")
)

// readZone rellena las reglas de ese año de la zona que Windows tiene puesta ahora.
var readZone = func(year uint16, info *windows.Timezoneinformation) bool {
	ok, _, _ := forYear.Call(uintptr(year), 0, uintptr(unsafe.Pointer(info)))
	return ok != 0
}

// systemZone hace las mismas dos llamadas que chrono; si fallan, UTC.
func systemZone(ms int64) int64 {
	t := utc(ms)
	var info windows.Timezoneinformation
	if !readZone(uint16(t.Year()), &info) {
		return 0
	}
	in := windows.Systemtime{Year: uint16(t.Year()), Month: uint16(t.Month()), Day: uint16(t.Day()),
		Hour: uint16(t.Hour()), Minute: uint16(t.Minute()), Second: uint16(t.Second()),
		Milliseconds: uint16(t.Nanosecond() / 1e6)}
	var out windows.Systemtime
	if ok, _, _ := toLocal.Call(uintptr(unsafe.Pointer(&info)), uintptr(unsafe.Pointer(&in)), uintptr(unsafe.Pointer(&out))); ok == 0 {
		return 0
	}
	return time.Date(int(out.Year), time.Month(out.Month), int(out.Day), int(out.Hour), int(out.Minute),
		int(out.Second), int(out.Milliseconds)*1e6, time.UTC).UnixMilli() - ms
}

var localZone zone = systemZone
