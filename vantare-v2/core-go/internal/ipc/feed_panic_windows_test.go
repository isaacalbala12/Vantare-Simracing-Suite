package ipc

import (
	"testing"
	"time"

	"vantare/core/internal/ipc/pipe"
)

// Un pánico en un lector del Feed lo recoge quien arranca: ni cierra el proceso
// ni deja Close esperando.
func TestAPanickingFeedReaderIsCaught(t *testing.T) {
	caught := make(chan string, 1)
	previous := FeedCatch
	t.Cleanup(func() { FeedCatch = previous })
	FeedCatch = func(name string, _ func()) {
		if recover() != nil {
			caught <- name
		}
	}
	granted := func(*pipe.Event) (Policy, error) { return active(1, 1, wallOrNever()), nil }
	for want, readers := range map[string]struct {
		policy  func(*pipe.Event) (Policy, error)
		account func(*pipe.Event) (*AccountObservation, error)
	}{
		"lector de derechos": {policy: func(*pipe.Event) (Policy, error) { panic("derechos") }},
		"lector de cuenta":   {granted, func(*pipe.Event) (*AccountObservation, error) { panic("cuenta") }},
	} {
		f, err := startFeed(readers.policy, readers.account)
		if err != nil {
			t.Fatal(err)
		}
		select {
		case name := <-caught:
			if name != want {
				t.Fatal(name, want)
			}
		case <-time.After(10 * time.Second):
			t.Fatal(want, "sin recoger")
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
	}
}
