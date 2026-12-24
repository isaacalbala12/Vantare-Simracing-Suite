//go:build windows

package hubhost

import (
	"errors"
	"io"
	"testing"
	"time"

	"vantare/core/internal/ipc/pipe"
)

// pair es una tubería como la de Run, con la interfaz al otro lado.
func pair(t *testing.T) (conn, ui *pipe.Pipe) {
	t.Helper()
	stop, err := pipe.NewEvent()
	if err != nil {
		t.Fatal(err)
	}
	name, err := randomID()
	if err != nil {
		t.Fatal(err)
	}
	listener, err := pipe.NewListener("vantare-test-"+name, stop, ioSlice)
	if err != nil {
		t.Fatal(err)
	}
	if conn, err = listener.Instance(); err != nil {
		t.Fatal(err)
	}
	if ui, err = pipe.Connect("vantare-test-"+name, stop, 5*time.Second); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ui.Close(); _ = conn.Close(); _ = stop.Close() })
	if err := conn.Accept(); err != nil {
		t.Fatal(err)
	}
	return conn, ui
}

func stalled(t *testing.T, o *outbox) error {
	t.Helper()
	select {
	case <-o.done:
		return o.failed()
	case <-time.After(5 * time.Second):
		t.Fatal("la escritura sigue esperando")
		return nil
	}
}

var big = make([]byte, 256<<10) // no cabe en la tubería

func TestAHungUIEndsTheSessionWithAReason(t *testing.T) {
	conn, _ := pair(t)
	o := newOutbox(conn, 200*time.Millisecond, outLimit)
	if err := WriteFrame(o, big); err != nil {
		t.Fatal(err)
	}
	if err := stalled(t, o); !errors.Is(err, ErrUIStalled) {
		t.Fatal(err)
	}
	// La vuelta de la sesión lo dice aunque no haya nada más que escribir.
	s := &Session{outbox: o}
	if alive, err := s.Tick(time.Now(), nil); alive || !errors.Is(err, ErrUIStalled) {
		t.Fatal(alive, err)
	}
	if err := WriteFrame(o, big); !errors.Is(err, ErrUIStalled) {
		t.Fatal(err)
	}
}

func TestTheOutputQueueHasALimit(t *testing.T) {
	conn, _ := pair(t)
	o := newOutbox(conn, time.Minute, 3*len(big))
	var err error
	for i := 0; i < 4 && err == nil; i++ {
		_, err = o.Write(big)
	}
	if !errors.Is(err, ErrUIStalled) {
		t.Fatal(err)
	}
	if err := stalled(t, o); !errors.Is(err, ErrUIStalled) {
		t.Fatal(err)
	}
}

// Con la interfaz sin leer se sigue leyendo lo suyo, y cerrar no espera al plazo.
func TestABlockedWriteNeitherStopsReadingNorClosing(t *testing.T) {
	conn, ui := pair(t)
	o := newOutbox(conn, time.Minute, outLimit)
	if err := WriteFrame(o, big); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond) // la escritura ya espera sitio
	if err := WriteFrame(ui, []byte("orden")); err != nil {
		t.Fatal(err)
	}
	reader := &Reader{}
	start := time.Now()
	for {
		message, err := reader.Next(conn)
		if err != nil || time.Since(start) > time.Second {
			t.Fatal("no se lee mientras se escribe", err)
		}
		if message != nil {
			break
		}
	}
	start = time.Now()
	o.close(50 * time.Millisecond)
	if took := time.Since(start); took > time.Second {
		t.Fatal("cerrar espera", took)
	}
}

// Lo encolado sale entero y en orden antes de cerrar, y si la interfaz se va no
// se espera a nada.
func TestTheQueueLeavesInOrderAndEndsWithTheUI(t *testing.T) {
	conn, ui := pair(t)
	o := newOutbox(conn, time.Minute, outLimit)
	message := []byte{'a'}
	for range 3 {
		if err := WriteFrame(o, message); err != nil {
			t.Fatal(err)
		}
		message[0]++
	}
	o.close(5 * time.Second)
	reader := &Reader{}
	var got []byte
	for len(got) < 3 {
		m, err := reader.Next(ui)
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, m...)
	}
	if string(got) != "abc" {
		t.Fatal(string(got))
	}

	conn, ui = pair(t)
	o = newOutbox(conn, time.Minute, outLimit)
	if _, err := o.Write(big); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	_ = ui.Close()
	if err := stalled(t, o); err == nil || errors.Is(err, ErrUIStalled) || errors.Is(err, io.ErrShortWrite) {
		t.Fatal(err)
	}
}
