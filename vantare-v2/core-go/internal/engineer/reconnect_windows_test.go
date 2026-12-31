package engineer

import (
	"crypto/rand"
	"path/filepath"
	"testing"
	"time"

	"vantare/core/internal/flows"
	"vantare/core/internal/ipc/pipe"
)

// Con el cliente de eventos de verdad: se corta la tubería, pasa algo en boxes,
// reconecta y el Ingeniero lo recibe. Lo atrasado solo se calla al arrancar.
func TestAPitStopDuringAReconnectReachesTheEngineer(t *testing.T) {
	name := "vantare-reconexion-" + rand.Text()
	stop, err := pipe.NewEvent()
	check(t, err)
	defer stop.Close()
	listener, err := pipe.NewListener(name, stop, pipe.IOTimeout)
	check(t, err)
	// instance crea la siguiente tubería; la función que devuelve espera al
	// cliente y da el cursor con el que saluda.
	instance := func() (*pipe.Pipe, func() *flows.Cursor) {
		conn, err := listener.Instance()
		check(t, err)
		return conn, func() *flows.Cursor {
			check(t, conn.Accept())
			cursor, err := flows.ReadHello(conn)
			check(t, err)
			return cursor
		}
	}
	first, hello := instance()
	client, err := flows.ConnectEvents(name, nil, func(pipe.Peer) bool { return true })
	check(t, err)
	defer client.Close()
	hello()

	path := filepath.Join(t.TempDir(), "cursor.json")
	worker, err := Resume(path)
	check(t, err)
	journal := flows.NewJournal(flows.Cursor{Epoch: 1})
	snapshot := photo()
	// round manda un frame por conn y devuelve lo que Engineer saca de él.
	round := func(conn *pipe.Pipe, f *flows.Frame) Applied {
		t.Helper()
		check(t, flows.WriteFrame(conn, f))
		got, ok, err := client.Next(10 * time.Second)
		if err != nil || !ok {
			t.Fatal("frame fuera de plazo", err)
		}
		applied, err := worker.Apply(&got, path)
		check(t, err)
		check(t, client.Ack(*worker.Cursor()))
		_, err = flows.ReadAck(conn)
		check(t, err)
		return applied
	}
	round(first, frame(t, snapshot, journal, nil))

	second, again := instance()
	defer second.Close()
	first.Close() // el corte
	snapshot = observe(journal, snapshot, true)
	cursor := again()
	if cursor == nil {
		t.Fatal("reconecta sin cursor")
	}
	applied := round(second, frame(t, snapshot, journal, flows.NewConsumer(*cursor)))
	if applied.Event == nil || !applied.Event.InPits {
		t.Fatal("el paso por boxes del corte se ha perdido", applied)
	}
}
