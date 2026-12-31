package flows

import (
	"errors"
	"os"
	"testing"
	"time"

	"vantare/core/internal/domain"
	"vantare/core/internal/ipc/pipe"
)

func dial(t *testing.T, name string, stop *pipe.Event) (*pipe.Pipe, error) {
	t.Helper()
	conn, err := pipe.Connect(name, stop, pipe.IOTimeout)
	if err != nil {
		return nil, err
	}
	t.Cleanup(func() { conn.Close() })
	if err := WriteHello(conn, nil); err != nil {
		return conn, err
	}
	_, err = ReadFrame(conn)
	return conn, err
}

func newStop(t *testing.T) *pipe.Event {
	t.Helper()
	stop, err := pipe.NewEvent()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stop.Close() })
	return stop
}

// Ni el servidor atiende a quien no admite, ni el cliente lee de quien no admite.
func TestEventPeersAreCheckedOnBothSides(t *testing.T) {
	for _, c := range []struct {
		name           string
		server, client bool
	}{{"admitidos", true, true}, {"cliente ajeno", false, true}, {"servidor ajeno", true, false}} {
		t.Run(c.name, func(t *testing.T) {
			name := pipeName("peer")
			host, err := StartEventHost(name, 1, "", func(pipe.Peer) bool { return c.server })
			if err != nil {
				t.Fatal(err)
			}
			defer host.Close()
			client, err := ConnectEvents(name, nil, func(pipe.Peer) bool { return c.client })
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			_, ok, err := client.Next(700 * time.Millisecond)
			if err != nil || ok != (c.server && c.client) {
				t.Errorf("frame: %v %v", ok, err)
			}
		})
	}
}

func TestNoMoreThanEightEventClients(t *testing.T) {
	name := pipeName("tope")
	host, err := StartEventHost(name, 1, "", anyPeer)
	if err != nil {
		t.Fatal(err)
	}
	defer host.Close()
	stop := newStop(t)
	for i := range 9 {
		if _, err := dial(t, name, stop); (err == nil) != (i < 8) {
			t.Fatalf("cliente %d: %v", i+1, err)
		}
	}
}

// El cliente guarda el cursor antes de enviar el ACK: si el envío se pierde, lo
// presenta al reconectar y no se repite un efecto ya confirmado.
func TestAnAckLostOnTheWireIsPresentedOnReconnect(t *testing.T) {
	name, stop := pipeName("ack-perdido"), newStop(t)
	listener, err := pipe.NewListener(name, stop, pipe.IOTimeout)
	if err != nil {
		t.Fatal(err)
	}
	accept := func() (*pipe.Pipe, func() *Cursor) {
		conn, err := listener.Instance()
		if err != nil {
			t.Fatal(err)
		}
		return conn, func() *Cursor {
			if err := conn.Accept(); err != nil {
				t.Fatal(err)
			}
			cursor, err := ReadHello(conn)
			if err != nil {
				t.Fatal(err)
			}
			return cursor
		}
	}
	first, hello := accept()
	client, err := ConnectEvents(name, nil, anyPeer)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if cursor := hello(); cursor != nil {
		t.Fatal(cursor)
	}
	snapshot := domain.DefaultSnapshot()
	snapshot.Epoch, snapshot.Sequence = 1, 1
	frame, err := captureFrame(&snapshot, NewJournal(Cursor{Epoch: 1}), nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := WriteFrame(first, &frame); err != nil {
		t.Fatal(err)
	}
	received := next(t, client)
	second, again := accept()
	defer second.Close()
	first.Close()
	if err := client.Ack(received.Cursor()); err != nil {
		t.Fatal(err)
	}
	if cursor := again(); cursor == nil || *cursor != received.Cursor() {
		t.Fatalf("reconecta con %v, quería %v", cursor, received.Cursor())
	}
	// El primer frame de cada conexión va marcado, y solo él.
	if !received.Resumed {
		t.Fatal("el primero sin marcar")
	}
	for i, want := range []bool{true, false} {
		if err := WriteFrame(second, &frame); err != nil {
			t.Fatal(err)
		}
		got := next(t, client)
		if got.Resumed != want {
			t.Fatal("frame", i, "de la segunda conexión:", got.Resumed)
		}
		if err := client.Ack(got.Cursor()); err != nil {
			t.Fatal(err)
		}
		if _, err := ReadAck(second); err != nil {
			t.Fatal(err)
		}
	}
}

// Las pérdidas viajan una vez, con el primer bloque que sí se entrega.
func TestDroppedChunksAreCountedOnTheNextDeliveredOne(t *testing.T) {
	var s Series
	queue, err := s.Subscribe(1)
	if err != nil {
		t.Fatal(err)
	}
	publish := func() {
		s.block.Samples = []LapSample{{}}
		s.publish()
	}
	for range 3 {
		publish()
	}
	<-queue.C
	publish()
	if chunk := <-queue.C; chunk.LostBefore != 2 {
		t.Errorf("tras dos perdidos: %d", chunk.LostBefore)
	}
	publish()
	if chunk := <-queue.C; chunk.LostBefore != 0 {
		t.Errorf("el siguiente los repite: %d", chunk.LostBefore)
	}
}

// Terminada la entrega, un evento de sesión ni se acepta ni se pierde callado.
func TestAnEventAfterTheWriterEndedIsRefusedAndCounted(t *testing.T) {
	p, w := startFake(t, "healthy", "series-1-1.duckdb", 8)
	p.emit(1)
	waitFor(t, func() bool { return w.Watermark() == 1 })
	w.Abort()
	if w.TrySessionEvent(SessionEvent{}) || w.SessionEventsDropped() != 1 {
		t.Errorf("aceptado con el escritor terminado; perdidos %d", w.SessionEventsDropped())
	}
}

// En reposo se sondea a storage cada segundo, ni antes ni mucho después.
func TestIdleStorageIsProbedEverySecond(t *testing.T) {
	r := newRig(t, fakeStorage{})
	r.script.replacements = []fakeStorage{{answers: readyEmpty + "[\"finished\",0,true,4]\n"}}
	r.script.finishOnReplace, r.script.idleCrash = true, true
	at := time.Unix(1000, 0)
	r.pump.now = func() time.Time { return at }
	r.script.duringReceive = []func(){
		func() { at = at.Add(999 * time.Millisecond) },
		func() {
			if r.script.probes != 0 {
				t.Error("sondeo antes de un segundo")
			}
			at = at.Add(time.Millisecond)
		},
		func() {
			if r.script.probes != 1 {
				t.Error("sin sondeo al segundo")
			}
		},
	}
	if _, err := r.drain(); err != nil {
		t.Fatal(err)
	}
}

func TestRelaunchingClosesTheOldPipes(t *testing.T) {
	p, w := startFake(t, "healthy", "series-1-1.duckdb", 8)
	p.emit(1)
	waitFor(t, func() bool { return w.Watermark() == 1 })
	old := w.current()
	if err := old.cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return w.Relaunches() == 1 })
	for _, end := range []*os.File{old.input, old.output} {
		if err := end.Close(); !errors.Is(err, os.ErrClosed) {
			t.Errorf("la tubería vieja seguía abierta: %v", err)
		}
	}
}
