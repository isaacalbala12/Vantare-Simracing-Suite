package analysis

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Vantare arranca con el reloj adelantado y Windows lo corrige después. La
// época de cada grabación ya no es la del arranque: la de la segunda sesión
// queda antes del nacimiento del proceso y el Hub da por muerto a quien graba.
func TestAClockSetBackDoesNotHideTheRecordingInProgress(t *testing.T) {
	image, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	own := func(at time.Time) bool {
		return processOwns(uint32(os.Getpid()), uint64(at.UnixMilli()), filepath.Base(image))
	}
	if !own(now) {
		t.Fatal("control: el proceso que graba está vivo")
	}
	if !own(now.Add(-time.Hour)) {
		t.Fatal("el proceso está vivo y grabando, y el Hub dice que no")
	}
}
