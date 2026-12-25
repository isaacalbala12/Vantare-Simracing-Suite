package analysis

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Un PID reutilizado nace después de la época de la grabación: esa no la
// escribe nadie. Contra el reloj atrasado responde el núcleo, que fecha cada
// toma desde su arranque (runtimeservice, TestEveryRecordingIsDated...).
func TestAProcessBornLaterDoesNotOwnARecording(t *testing.T) {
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
	if own(now.Add(-time.Hour)) {
		t.Fatal("un proceso nacido después pasa por quien grababa")
	}
}
