package jsonx

import "testing"

// Las fechas llegan del servidor y de archivos: ningún texto puede tumbar el lector.
func FuzzTimesNeverPanic(f *testing.F) {
	for _, s := range []string{"2026-01-02T03:04:05Z", "2026-01-02T03:04:05−01:00", "2026-01-02T0−00:00", "2026- 1-2T 3:4:60.5 UTC"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		_, _ = ParseRFC3339(s)
		_, _ = ParseDateTime(s)
	})
}
