// Consumidor de eventos: una entrega pendiente, ACK del dueño y reconexión.

package flows

import (
	"bufio"
	"errors"
	"io"
	"log"
	"sync"
	"time"

	"vantare/core/internal/guard"
	"vantare/core/internal/ipc/pipe"
)

const (
	clientRetry = 250 * time.Millisecond
)

// EventClient entrega frames de uno en uno: hasta el Ack no llega el siguiente.
type EventClient struct {
	stop    *pipe.Event
	stopped chan struct{}
	frames  chan Frame
	acks    chan Cursor
	done    chan struct{}
	closing sync.Once
}

// ConnectEvents se reconecta solo; cursor nil empieza desde la cola actual.
func ConnectEvents(name string, cursor *Cursor, accept func(pipe.Peer) bool) (*EventClient, error) {
	stop, err := pipe.NewEvent()
	if err != nil {
		return nil, err
	}
	c := &EventClient{
		stop: stop, stopped: make(chan struct{}), done: make(chan struct{}),
		frames: make(chan Frame, 1), acks: make(chan Cursor, 1),
	}
	if cursor != nil {
		saved := *cursor
		cursor = &saved
	}
	guard.Go("lector de eventos", func() { c.run(name, cursor, accept) })
	return c, nil
}

// Next devuelve false sin frame dentro del plazo.
func (c *EventClient) Next(timeout time.Duration) (Frame, bool, error) {
	select {
	case f := <-c.frames:
		return f, true, nil
	case <-c.done:
		return Frame{}, false, errors.New("lector de eventos terminó")
	case <-time.After(timeout):
		return Frame{}, false, nil
	}
}

// Ack se llama solo después de guardar o procesar; no hace E/S ni espera.
func (c *EventClient) Ack(cursor Cursor) error {
	select {
	case c.acks <- cursor:
		return nil
	default:
		return errors.New("ACK inesperado o lector cerrado")
	}
}

func (c *EventClient) Close() {
	c.closing.Do(func() {
		c.stop.Set()
		close(c.stopped)
		<-c.done
		c.stop.Close()
	})
}

func (c *EventClient) run(name string, cursor *Cursor, accept func(pipe.Peer) bool) {
	defer close(c.done)
	reported := ""
	for !c.stop.IsSet() {
		if err := c.session(name, &cursor, accept); err != nil && !c.stop.IsSet() && err.Error() != reported {
			reported = err.Error()
			log.Printf("events: conexión no disponible: %s", reported)
		}
		if c.stop.Wait(clientRetry) {
			return
		}
	}
}

func (c *EventClient) session(name string, cursor **Cursor, accept func(pipe.Peer) bool) error {
	conn, err := pipe.Connect(name, c.stop, pipe.IOTimeout)
	if err != nil {
		return err
	}
	defer conn.Close()
	peer, err := conn.ServerPeer()
	if err != nil {
		return err
	}
	if !accept(peer) {
		return errors.New("servidor de eventos no admitido")
	}
	if err := WriteHello(conn, *cursor); err != nil {
		return err
	}
	// Cabecera y cuerpo llegan en una lectura, no en dos.
	input := bufio.NewReader(conn)
	var buffer frameBuffer
	resumed := true
	for !c.stop.IsSet() {
		frame, err := buffer.read(input)
		if err != nil {
			if err == io.EOF {
				err = io.ErrUnexpectedEOF
			}
			return err
		}
		expected := frame.Cursor()
		frame.Resumed, resumed = resumed, false
		select {
		case c.frames <- frame:
		case <-c.stopped:
			return nil
		}
		var acknowledged Cursor
		select {
		case acknowledged = <-c.acks:
		case <-c.stopped:
			return nil
		}
		if acknowledged != expected {
			return invalidData("ACK no coincide con evento recibido")
		}
		// El dueño ya guardó este cursor: si se pierde el envío, presentarlo al
		// reconectar evita repetir un efecto ya confirmado.
		*cursor = &acknowledged
		if err := WriteAck(conn, acknowledged); err != nil {
			return err
		}
	}
	return nil
}
