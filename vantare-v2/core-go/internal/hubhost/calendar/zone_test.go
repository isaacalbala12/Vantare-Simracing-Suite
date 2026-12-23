package calendar

import (
	"testing"
	"time"
	_ "time/tzdata"

	"golang.org/x/sys/windows"
)

// Donde el cambio de hora cae en medianoche, «primera» cuenta como Rust: la
// primera medianoche si hay dos y la 01:00 si no existe (agenda.rs).
func TestFirstModeAroundAMidnightClockChange(t *testing.T) {
	hourly := &Series{ID: "daily", Recurrence: Recurrence{Kind: "interval", IntervalMinutes: 60}}
	p := &Schedule{ValidFrom: "2026-01-01T00:00:00Z", ValidUntil: "2027-01-01T00:00:00Z"}
	for _, c := range []struct {
		name, zone, at string
		from           uint16
		want           int
	}{
		{"Chile sin medianoche: cuenta desde la 01:00", "America/Santiago", "2026-09-06T04:00:00Z", 0, bandCause},
		{"Chile: franja 01:00, la primera es a las 02:00", "America/Santiago", "2026-09-06T05:00:00Z", 60, bandCause},
		{"Chile: la salida de la 01:00 ya no es la primera", "America/Santiago", "2026-09-06T04:00:00Z", 60, noCause},
		{"Cuba sin medianoche", "America/Havana", "2026-03-08T06:00:00Z", 60, bandCause},
		{"Cuba con dos medianoches: la primera", "America/Havana", "2026-11-01T04:00:00Z", 0, bandCause},
		{"Cuba: la segunda medianoche no", "America/Havana", "2026-11-01T05:00:00Z", 0, noCause},
	} {
		location, err := time.LoadLocation(c.zone)
		if err != nil {
			t.Fatal(err)
		}
		at, _ := time.Parse(time.RFC3339, c.at)
		alerts := &Alerts{Bands: []Band{{"daily", c.from, 1440, "all", "first"}}}
		if got := causeOf(p, hourly, at.UnixMilli(), alerts, zoneOf(location)); got != c.want {
			t.Error(c.name, got)
		}
	}
}

// Cambiar la zona de Windows con la app abierta cambia el siguiente cálculo.
func TestZoneIsReadOnEveryCalculation(t *testing.T) {
	at := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC).UnixMilli()
	_, offset := time.UnixMilli(at).In(time.Local).Zone()
	if got := localZone(at); got != int64(offset)*1000 {
		t.Fatal("zona del equipo", got, offset)
	}
	real := readZone
	t.Cleanup(func() { readZone = real })
	for _, bias := range []int32{-300, 240} {
		readZone = func(_ uint16, info *windows.Timezoneinformation) bool {
			*info = windows.Timezoneinformation{Bias: bias}
			return true
		}
		if got := localZone(at); got != int64(-bias)*60_000 {
			t.Error(bias, got)
		}
	}
}
