// El dueño único de E/S del canal de eventos. Adquisición solo le deja un corte
// inmutable acotado.

package flows

import (
	"errors"
	"log"
	"sync"
	"sync/atomic"
	"time"

	"vantare/core/internal/domain"
	"vantare/core/internal/ipc/pipe"
)

const (
	maxEventClients = 8
	idleFrameWait   = 50 * time.Millisecond
)

// EventPipeName es la tubería de eventos de la tubería de fotos.
func EventPipeName(photoPipe string) string { return photoPipe + "-events" }

var (
	errBusy     = errors.New("peticiones de eventos saturadas")
	errTimedOut = errors.New("dueño de eventos no respondió")
)

type frameReply struct {
	frame Frame
	err   error
}

// ownerRequest pide un frame (frame != nil) o cambia la grabación.
type ownerRequest struct {
	cursor    *Cursor
	frame     chan frameReply
	recording string
	done      chan error
}

type eventCut struct {
	mu    sync.Mutex
	photo *domain.Snapshot
	tail  Cursor
	ring  []Event
}

// EventHost sirve el journal a los consumidores (Engineer).
type EventHost struct {
	cut      eventCut
	base     Cursor
	requests chan ownerRequest
	wake     chan struct{}
	stop     *pipe.Event
	stopped  chan struct{}
	closing  sync.Once
	workers  sync.WaitGroup
}

// StartEventHost abre o recupera la grabación antes de adquirir: Base continúa
// el prefijo confirmado. accept decide qué proceso puede conectarse.
func StartEventHost(name string, epoch uint64, recording string, accept func(pipe.Peer) bool) (*EventHost, error) {
	journal, err := OpenJournal(epoch, journalRetention, recording)
	if err != nil {
		return nil, err
	}
	stop, err := pipe.NewEvent()
	if err != nil {
		journal.Close()
		return nil, err
	}
	listener, err := pipe.NewListener(name, stop, pipe.IOTimeout)
	var first *pipe.Pipe
	if err == nil {
		first, err = listener.Instance()
	}
	if err != nil {
		stop.Close()
		journal.Close()
		return nil, err
	}
	photo := domain.DefaultSnapshot()
	photo.Epoch = epoch
	h := &EventHost{
		base:     journal.Tail(),
		requests: make(chan ownerRequest, maxEventClients),
		wake:     make(chan struct{}, 1),
		stop:     stop,
		stopped:  make(chan struct{}),
	}
	h.cut.photo, h.cut.tail = &photo, journal.Tail()
	h.workers.Add(2)
	go h.own(eventOwner{host: h, journal: journal, photo: &photo})
	go h.accept(listener, first, accept)
	return h, nil
}

// Base es el cursor desde el que el núcleo numera sus eventos.
func (h *EventHost) Base() Cursor { return h.base }

// Publish no toca disco ni espera a nadie. photo no puede modificarse después.
func (h *EventHost) Publish(photo *domain.Snapshot, journal *Journal) {
	tail := journal.Tail()
	h.cut.mu.Lock()
	h.cut.photo = photo
	if h.cut.tail != tail {
		h.cut.tail, h.cut.ring = tail, journal.Retained()
	}
	h.cut.mu.Unlock()
	select {
	case h.wake <- struct{}{}:
	default:
	}
}

// SetRecording es control fuera de adquisición, con plazo finito.
func (h *EventHost) SetRecording(path string) error {
	done := make(chan error, 1)
	select {
	case h.requests <- ownerRequest{recording: path, done: done}:
	default:
		return errBusy
	}
	select {
	case err := <-done:
		return err
	case <-time.After(pipe.IOTimeout):
		return errTimedOut
	}
}

// Close persiste el último corte publicado y para las goroutines.
func (h *EventHost) Close() {
	h.closing.Do(func() {
		h.stop.Set()
		close(h.stopped)
		h.workers.Wait()
		h.stop.Close()
	})
}

func (h *EventHost) own(owner eventOwner) {
	defer h.workers.Done()
	defer owner.journal.Close()
	for {
		var request *ownerRequest
		stopping := false
		select {
		case <-h.stopped:
			stopping = true
		case <-h.wake:
		case r := <-h.requests:
			request = &r
		}
		// Aunque el cierre gane el turno, persistir el último corte publicado.
		if !owner.absorb() || stopping {
			return
		}
		if request != nil {
			owner.answer(request)
		}
	}
}

type eventOwner struct {
	host     *EventHost
	journal  *Journal
	photo    *domain.Snapshot
	reported RecordingCause
}

// absorb copia el último corte al journal del dueño y lo persiste.
func (o *eventOwner) absorb() bool {
	cut := &o.host.cut
	cut.mu.Lock()
	photo, tail, ring := cut.photo, cut.tail, cut.ring
	cut.mu.Unlock()
	if photo.Sequence == o.photo.Sequence && tail == o.journal.Tail() {
		return true
	}
	if err := o.journal.replicate(tail, ring); err != nil {
		log.Printf("events: corte rechazado: %v", err)
		return false
	}
	o.photo = photo
	if err := o.journal.Persist(); err != nil {
		if cause := o.journal.RecordingStatus().Cause; cause != o.reported {
			log.Printf("events: recording degradado: %v", err)
			o.reported = cause
		}
	}
	if o.journal.RecordingStatus().State != RecordingDegraded {
		o.reported = ""
	}
	return true
}

func (o *eventOwner) answer(r *ownerRequest) {
	if r.frame == nil {
		r.done <- o.journal.SetRecording(r.recording)
		return
	}
	var consumer *Consumer
	if r.cursor != nil {
		consumer = NewConsumer(*r.cursor)
	}
	frame, err := captureFrame(o.photo, o.journal, consumer)
	r.frame <- frameReply{frame, err}
}

func (h *EventHost) accept(listener *pipe.Listener, next *pipe.Pipe, accept func(pipe.Peer) bool) {
	defer h.workers.Done()
	var clients sync.WaitGroup
	var live atomic.Int32
	defer func() {
		clients.Wait()
		next.Close()
	}()
	for !h.stop.IsSet() {
		err := next.Accept()
		if h.stop.IsSet() {
			return
		}
		fresh, instanceErr := listener.Instance()
		if instanceErr != nil {
			log.Printf("events: instancia: %v", instanceErr)
			return
		}
		client := next
		next = fresh
		peer, peerErr := client.ClientPeer()
		if err != nil || live.Load() >= maxEventClients || peerErr != nil || !accept(peer) {
			client.Close()
			continue
		}
		live.Add(1)
		clients.Add(1)
		go func() {
			defer clients.Done()
			defer live.Add(-1)
			defer client.Close()
			if err := h.serve(client); err != nil && !h.stop.IsSet() {
				log.Printf("events: consumidor cerrado: %v", err)
			}
		}()
	}
}

func (h *EventHost) serve(client *pipe.Pipe) error {
	cursor, err := ReadHello(client)
	if err != nil {
		return err
	}
	reply := make(chan frameReply, 1)
	timeout := time.NewTimer(pipe.IOTimeout)
	defer timeout.Stop()
	for !h.stop.IsSet() {
		select {
		case h.requests <- ownerRequest{cursor: cursor, frame: reply}:
		default:
			return errBusy
		}
		var r frameReply
		timeout.Reset(pipe.IOTimeout)
		select {
		case r = <-reply:
		case <-h.stopped:
			return nil
		case <-timeout.C:
			return errTimedOut
		}
		if r.err != nil {
			return r.err
		}
		if err := WriteFrame(client, &r.frame); err != nil {
			return err
		}
		acknowledged, err := ReadAck(client)
		if err != nil {
			return err
		}
		if acknowledged != r.frame.Cursor() {
			return invalidData("ACK no coincide con entrega pendiente")
		}
		cursor = &acknowledged
		if r.frame.Delivery.Tag == DeliveryNone && h.stop.Wait(idleFrameWait) {
			break
		}
	}
	return nil
}
