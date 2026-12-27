package supervisor

import (
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// previous.rs: anterior falsa con reloj falso que sale a los exits segundos (o nunca).
func TestAwaitPrevious(t *testing.T) {
	const never = time.Duration(1<<63 - 1)
	for _, tc := range []struct {
		name             string
		closing          bool
		exits            time.Duration
		proceed, tooSlow bool
	}{
		{"en marcha: abre el Hub sin esperar", false, time.Second, false, false},
		{"cierra en el acto", true, 0, true, false},
		{"cierra en 1 s", true, time.Second, true, false},
		{"cierra en 5 s", true, 5 * time.Second, true, false},
		{"cierra en 17 s", true, 17 * time.Second, true, false},
		{"cierra en el tope", true, 18 * time.Second, true, false},
		{"cierra tarde", true, 19 * time.Second, false, true},
		{"cierra muy tarde", true, 10 * time.Minute, false, true},
		{"no cierra", true, never, false, true},
	} {
		asked := time.Duration(0)
		instance, tooSlow, err := awaitPrevious(tc.closing, func(limit time.Duration) (windows.Handle, error) {
			asked = limit
			if tc.exits <= limit {
				return 1, nil
			}
			return 0, nil
		})
		if (instance != 0) != tc.proceed || tooSlow != tc.tooSlow || err != nil {
			t.Errorf("%s: %v %t %v", tc.name, instance, tooSlow, err)
		}
		if want := 18 * time.Second; tc.closing && asked != want || !tc.closing && asked != 0 {
			t.Errorf("%s: esperó %v", tc.name, asked)
		}
	}
	if PreviousWait != 18*time.Second || PreviousWait < ProducerClose+2*time.Second {
		t.Error(PreviousWait)
	}
}
