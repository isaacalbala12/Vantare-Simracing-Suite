package ipc

import (
	"sync/atomic"
	"testing"
	"time"

	"vantare/core/internal/guard"
	"vantare/core/internal/ipc/pipe"
)

// Un pánico en un lector del Feed no cierra el proceso ni deja Close esperando,
// y se lleva consigo lo que hubiera concedido.
func TestAPanickingFeedReaderIsCaughtAndRevokes(t *testing.T) {
	caught := make(chan any, 1)
	previous := guard.Record
	t.Cleanup(func() { guard.Record = previous })
	var feed atomic.Pointer[Feed]
	guard.Record = func(value any) {
		// Al empezar a anotar, la concesión ya no está.
		for feed.Load() == nil {
			time.Sleep(time.Millisecond)
		}
		if p := feed.Load().Policy(); value == "derechos" && p.State.PermitsAccess() {
			t.Error("se anota con la concesión viva")
		}
		caught <- value
	}
	// El lector concede una vez y cae a la siguiente.
	grantOnce := func() func(*pipe.Event) (Policy, error) {
		calls := 0
		return func(*pipe.Event) (Policy, error) {
			if calls++; calls > 1 {
				panic("derechos")
			}
			return active(1, 1, wallOrNever()), nil
		}
	}
	wait := func(want string, f *Feed) {
		t.Helper()
		select {
		case value := <-caught:
			if value != want {
				t.Fatal(value, want)
			}
		case <-time.After(10 * time.Second):
			t.Fatal(want, "sin recoger")
		}
		if p := f.Policy(); want == "derechos" && p.State.PermitsAccess() || f.AccountObservation() != nil {
			t.Fatal(want, "deja una concesión viva", p)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
	}
	f, err := startFeed(grantOnce(), nil)
	if err != nil {
		t.Fatal(err)
	}
	feed.Store(f)
	if !f.WaitInitial(10*time.Second) || !f.Policy().State.PermitsAccess() {
		t.Fatal("la primera lectura no concede", f.Policy())
	}
	wait("derechos", f)
	steady := func(*pipe.Event) (Policy, error) { return active(1, 1, wallOrNever()), nil }
	f, err = startFeed(steady, func(*pipe.Event) (*AccountObservation, error) { panic("cuenta") })
	if err != nil {
		t.Fatal(err)
	}
	wait("cuenta", f)
}
