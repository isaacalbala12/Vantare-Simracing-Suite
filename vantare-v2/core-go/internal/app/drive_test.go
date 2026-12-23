package app

import (
	"context"
	"testing"
	"time"

	"vantare/core/internal/core"
	"vantare/core/internal/lmu"
)

// Una escritura atascada del registro de frescura no detiene la adquisición.
func TestStalledFreshnessLogDoesNotStopAcquisition(t *testing.T) {
	release := make(chan struct{})
	written := writeTransition
	writeTransition = func(string) { <-release }
	defer func() { writeTransition = written }()
	defer close(release)
	replay, err := lmu.OpenReplay("../../../testdata/rust-port/lmu47-high-rate-60s.tar.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer replay.Close()
	c := core.New(1)
	defer c.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	photos := 0
	err = Drive(ctx, c, replay, 50, nil, func(err error) { t.Log(err) }, func(_ *core.Core, fresh bool) error {
		if fresh {
			if photos++; photos == 50 {
				cancel()
			}
		}
		return nil
	})
	if err != nil || photos < 50 {
		t.Fatalf("%d fotos, %v", photos, err)
	}
}

// El registro de frescura cae sin tirar el núcleo.
func TestAPanicInTheFreshnessWriterDoesNotTakeTheProcessDown(t *testing.T) {
	previous := writeTransition
	defer func() { writeTransition = previous }()
	writeTransition = func(string) { panic("disco") }
	l := startTransitionLog()
	l.lines <- "x"
	select {
	case <-l.done:
	case <-time.After(10 * time.Second):
		t.Fatal("no terminó")
	}
	l.close()
}
