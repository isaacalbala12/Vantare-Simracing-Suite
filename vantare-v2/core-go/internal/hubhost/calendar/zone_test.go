package calendar

import (
	"testing"
	"time"
	_ "time/tzdata"

	"vantare/core/internal/hubhost/localtime"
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
		if got := causeOf(p, hourly, at.UnixMilli(), alerts, localtime.Of(location)); got != c.want {
			t.Error(c.name, got)
		}
	}
}
