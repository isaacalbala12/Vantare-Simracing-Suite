// Named pipe real; datos sintéticos, sin simulador.

package flows

import (
	"bytes"
	"crypto/rand"
	"fmt"
	"os"
	"testing"
	"time"

	"vantare/core/internal/domain"
	"vantare/core/internal/ipc/pipe"
)

func pipeName(tag string) string {
	return fmt.Sprintf("vantare-events-go-%s-%d-%s", tag, os.Getpid(), rand.Text())
}

// hostCore es el núcleo mínimo: journal volátil y fotos inmutables.
type hostCore struct {
	host    *EventHost
	journal *Journal
	last    domain.Snapshot
}

func (c *hostCore) advance(tick uint32) {
	next := domain.DefaultSnapshot()
	next.Epoch, next.Sequence = c.journal.Tail().Epoch, c.last.Sequence+1
	next.State = domain.State{
		SourceState: domain.SourceStateLive,
		Cars:        []domain.Car{{ID: 7, Laps: domain.Reliable(tick - 1)}},
		Player:      &domain.Player{Car: 7},
	}
	c.journal.Observe(&c.last, &next)
	c.last = next
	c.host.Publish(&next, c.journal)
}

func next(t *testing.T, c *EventClient) Frame {
	t.Helper()
	frame, ok, err := c.Next(10 * time.Second)
	if err != nil || !ok {
		t.Fatal("frame fuera de plazo", err)
	}
	return frame
}

func anyPeer(pipe.Peer) bool { return true }

func TestServerRejectsAckAheadAndCancelsAPeerWaitingWithoutAck(t *testing.T) {
	name := pipeName("ack")
	host, err := StartEventHost(name, 1, "", anyPeer)
	if err != nil {
		t.Fatal(err)
	}
	defer host.Close()
	stop, _ := pipe.NewEvent()
	defer stop.Close()
	connect := func() (*pipe.Pipe, Frame) {
		conn, err := pipe.Connect(name, stop, pipe.IOTimeout)
		if err != nil {
			t.Fatal(err)
		}
		if err := WriteHello(conn, nil); err != nil {
			t.Fatal(err)
		}
		frame, err := ReadFrame(conn)
		if err != nil {
			t.Fatal(err)
		}
		return conn, frame
	}
	conn, frame := connect()
	WriteAck(conn, Cursor{Epoch: frame.Tail.Epoch, Index: frame.Tail.Index + 1})
	if _, err := ReadFrame(conn); err == nil {
		t.Fatal("un ACK adelantado cierra la conexión")
	}
	conn.Close()
	conn, _ = connect()
	defer conn.Close()
	began := time.Now()
	host.Close()
	if time.Since(began) > 2*time.Second {
		t.Fatal("Close esperó al plazo de E/S")
	}
}

func TestShutdownPersistsTheLastPublishedCut(t *testing.T) {
	for range 20 {
		path := tempFile(t)
		host, err := StartEventHost(pipeName("last"), 1, path, anyPeer)
		if err != nil {
			t.Fatal(err)
		}
		core := &hostCore{host: host, journal: NewJournal(host.Base())}
		core.advance(1)
		core.advance(2)
		tail := core.journal.Tail()
		host.Close()
		recovered, err := OpenJournal(2, 256, path)
		if err != nil {
			t.Fatal(err)
		}
		if got, _ := recovered.DurableCursor(); got != tail || tail.Index != 1 {
			t.Fatal(got, tail)
		}
		recovered.Close()
	}
}

func TestRealPipeCheckpointsReconnectsSwitchesRecordingAndDeclaresTheGap(t *testing.T) {
	name := pipeName("integration")
	path := tempFile(t)
	image, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	own := func(p pipe.Peer) bool { return p.IsImage(image) }
	host, err := StartEventHost(name, 1, "", own)
	if err != nil {
		t.Fatal(err)
	}
	defer host.Close()
	core := &hostCore{host: host, journal: NewJournal(host.Base())}
	core.advance(1)
	client, err := ConnectEvents(name, &Cursor{Epoch: 1}, own)
	if err != nil {
		t.Fatal(err)
	}
	frame := next(t, client)
	if _, err := os.Stat(path); err == nil || frame.Recording.State != RecordingDisabled || frame.Delivery.Tag != DeliveryNone {
		t.Fatal(frame)
	}
	client.Ack(frame.Tail)
	if err := host.SetRecording(path); err != nil {
		t.Fatal(err)
	}
	core.advance(2)
	var saved Cursor
	for deadline := time.Now().Add(10 * time.Second); saved.Index != 1; {
		if time.Now().After(deadline) {
			t.Fatal("el evento 1 no llegó")
		}
		frame = next(t, client)
		if frame.Delivery.Tag == DeliveryEvent {
			saved = frame.Delivery.Cursor()
			if saved.Index != 1 || frame.Recording.State != RecordingActive || !frame.HasDurable || frame.Durable != saved {
				t.Fatal(frame)
			}
		}
		client.Ack(frame.Cursor())
	}
	time.Sleep(20 * time.Millisecond) // deja salir el ACK antes de cerrar
	client.Close()
	prefix := read(t, path)
	if err := host.SetRecording(""); err != nil {
		t.Fatal(err)
	}
	core.advance(3)
	client, err = ConnectEvents(name, &saved, own)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	for frame = next(t, client); frame.Delivery.Tag == DeliveryNone; frame = next(t, client) {
		client.Ack(frame.Tail)
	}
	if frame.Delivery.Cursor().Index != 2 || frame.Recording.State != RecordingDisabled || !bytes.Equal(read(t, path), prefix) {
		t.Fatal(frame)
	}
	// Sin ACK el servidor no adelanta la entrega y la adquisición sigue.
	for tick := uint32(4); tick <= 600; tick++ {
		core.advance(tick)
	}
	client.Ack(Cursor{Epoch: 1, Index: 2})
	frame = next(t, client)
	if frame.Delivery.Tag != DeliveryGap || frame.Delivery.Reason != GapRetention || frame.Delivery.ResumeAt != frame.Tail {
		t.Fatalf("%+v", frame.Delivery)
	}
	client.Ack(frame.Tail)
}
