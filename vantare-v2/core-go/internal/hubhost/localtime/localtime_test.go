package localtime

import (
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// Cambiar la zona de Windows con la app abierta cambia el siguiente cálculo.
func TestZoneIsReadOnEveryCalculation(t *testing.T) {
	at := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC).UnixMilli()
	_, offset := time.UnixMilli(at).In(time.Local).Zone()
	if got := System(at); got != int64(offset)*1000 {
		t.Fatal("zona del equipo", got, offset)
	}
	real := readZone
	t.Cleanup(func() { readZone = real })
	for _, bias := range []int32{-300, 240} {
		readZone = func(_ uint16, info *windows.Timezoneinformation) bool {
			*info = windows.Timezoneinformation{Bias: bias}
			return true
		}
		if got := System(at); got != int64(-bias)*60_000 {
			t.Error(bias, got)
		}
	}
}
