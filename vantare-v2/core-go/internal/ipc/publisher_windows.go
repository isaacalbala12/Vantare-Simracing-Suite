package ipc

// Lado del núcleo (ipc/src/publisher.rs): acepta suscriptores y les sirve siempre
// la última foto.

import (
	"errors"
	"fmt"
	"log"
	"os"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"vantare/core/internal/domain"
	"vantare/core/internal/ipc/pipe"
)

type Peer = pipe.Peer

const IOTimeout = pipe.IOTimeout

// heartbeat: sin fotos nuevas, cada cuánto se envía un latido (así un par muerto
// se nota por el fallo de escritura y uno mudo por el plazo de lectura).
const heartbeat = time.Second

// DefaultPipeName es la tubería de fotos del núcleo de este usuario.
func DefaultPipeName() (string, error) { return pipe.DefaultPipeName() }

// published: una foto y el aviso de grabación vigente al publicarla viajan
// juntos, así ningún suscriptor mezcla el aviso de una foto con otra.
type published struct {
	snapshot  *domain.Snapshot
	recording *RecordingEvent
}

type Publisher struct {
	stop      *pipe.Event
	accept    func(*Peer) bool
	finished  chan struct{}
	closeOnce sync.Once
	mu        sync.Mutex // protege closed, last y recording
	closed    bool
	last      *Revision
	recording *RecordingEvent
	latest    latestSlot[published]
	demands   demandRegistry
}

type demandRegistry struct {
	masks    [maxClients]atomic.Uint64 // bit 63: plaza ocupada
	revision atomic.Uint64
}

// DemandSource es la unión de los consumidores conectados. Leer primero la
// revisión y después la máscara; aplicar cada revisión aunque la máscara no
// haya cambiado.
type DemandSource struct{ registry *demandRegistry }

func (s DemandSource) Revision() uint64 { return s.registry.revision.Load() }

func (s DemandSource) Mask() uint64 {
	var mask uint64
	for i := range s.registry.masks {
		mask |= s.registry.masks[i].Load()
	}
	return mask & allSignals
}

func (s DemandSource) Current() Demand { return DemandFromMask(s.Mask()) }

func (p *Publisher) DemandSource() DemandSource { return DemandSource{&p.demands} }

// NewPublisher abre la tubería name, solo para el usuario actual. acceptPeer
// decide por identidad (PID, imagen) si se atiende a un suscriptor. Falla si
// otro proceso ya tiene el nombre.
func NewPublisher(name string, acceptPeer func(*Peer) bool) (*Publisher, error) {
	if acceptPeer == nil {
		return nil, ErrPeer
	}
	stop, err := pipe.NewEvent()
	if err != nil {
		return nil, err
	}
	listener, err := pipe.NewListener(name, stop, IOTimeout)
	if err != nil {
		return nil, errors.Join(err, stop.Close())
	}
	first, err := listener.Instance()
	if err != nil {
		return nil, errors.Join(err, stop.Close())
	}
	p := &Publisher{stop: stop, accept: acceptPeer, finished: make(chan struct{})}
	go p.run(listener, first)
	return p, nil
}

// SetRecordingEvent fija el aviso de grabación vigente; nil lo retira. Acompaña a
// cada foto publicada desde ahora en las entregas con demanda, nunca en las
// completas. Sin una foto nueva no se envía nada.
func (p *Publisher) SetRecordingEvent(event *RecordingEvent) {
	p.mu.Lock()
	defer p.mu.Unlock()
	switch {
	case event == nil:
		p.recording = nil
	case p.recording == nil || *p.recording != *event:
		p.recording = pointer(*event)
	}
}

// Publish deja la foto más reciente, que desde aquí no se modifica. No espera a
// nadie: los suscriptores lentos se saltan las intermedias. ErrNotNewer si
// (epoch, sequence) no supera a la última publicada.
func (p *Publisher) Publish(snapshot *domain.Snapshot) error {
	if snapshot == nil {
		return os.ErrInvalid
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return os.ErrClosed
	}
	revision := RevisionOf(snapshot)
	if p.last == nil {
		p.last = new(Revision)
	} else if !revision.Follows(*p.last) {
		return ErrNotNewer
	}
	*p.last = revision
	p.latest.put(published{snapshot, p.recording})
	return nil
}

// Close cancela la E/S y espera a todas las goroutines.
func (p *Publisher) Close() error {
	var err error
	p.closeOnce.Do(func() {
		p.mu.Lock()
		p.closed = true
		p.mu.Unlock()
		p.stop.Set()
		p.latest.close()
		<-p.finished
		err = p.stop.Close()
	})
	return err
}

func (p *Publisher) run(listener *pipe.Listener, next *pipe.Pipe) {
	defer close(p.finished)
	var clients sync.WaitGroup
	defer clients.Wait()
	defer func() { next.Close() }()
	var busy [maxClients]atomic.Bool
	for {
		accepted := next.Accept()
		if p.stop.IsSet() {
			return
		}
		// La siguiente instancia se abre antes de atender a esta, para que otro
		// suscriptor no encuentre la tubería sin instancias libres.
		fresh, err := listener.Instance()
		if err != nil {
			log.Printf("IPC: aceptación detenida al crear instancia: %v", err)
			return
		}
		connected := next
		next = fresh
		idx := 0
		for idx < maxClients && !busy[idx].CompareAndSwap(false, true) {
			idx++
		}
		if accepted != nil || idx == maxClients {
			if idx < maxClients {
				busy[idx].Store(false)
			}
			connected.Close()
			continue
		}
		clients.Go(func() {
			defer busy[idx].Store(false)
			defer connected.Close()
			// Un suscriptor que falla, pánico incluido, solo se pierde a sí
			// mismo: reconectará.
			defer func() {
				if failure := recover(); failure != nil {
					log.Printf("IPC: el suscriptor terminó con pánico: %v", failure)
				}
			}()
			_ = p.serve(connected, idx) // el fallo de un par no es del núcleo
		})
	}
}

func (p *Publisher) serve(client *pipe.Pipe, idx int) error {
	peer, err := client.ClientPeer()
	if err != nil {
		return err
	}
	if !p.accept(&peer) {
		return ErrPeer
	}
	message, err := ReadMessage(client)
	if err != nil {
		return err
	}
	hello := message.Hello
	if hello == nil {
		return protocol("se esperaba Hello")
	}
	version, ok := Negotiate(hello.MinVersion, hello.MaxVersion)
	if !ok {
		reason := fmt.Sprintf("versiones %d..=%d no soportadas", hello.MinVersion, hello.MaxVersion)
		return errors.Join(WriteMessage(client, Message{Reject: &RejectMessage{reason}}), VersionError{hello.MaxVersion})
	}
	// El cursor del suscriptor cuenta como ya enviado. Con demanda, no se sirve
	// una foto anterior a ella.
	requested := All()
	var seen uint64
	sent := hello.Cursor
	if hello.Demand != nil {
		requested = *hello.Demand
		if err = requested.Validate(); err != nil {
			return err
		}
		previous, generation, _ := p.latest.get()
		seen = generation
		if previous.snapshot != nil {
			sent = pointer(RevisionOf(previous.snapshot))
		}
	}
	// Registrar antes de responder.
	p.demands.masks[idx].Store(requested.Mask() | 1<<63)
	p.demands.revision.Add(1)
	defer func() {
		p.demands.masks[idx].Store(0)
		p.demands.revision.Add(1)
	}()
	ready := p.latest.watch(idx)
	defer p.latest.unwatch(idx)

	frame := []byte{}
	ping := Message{Ping: unitVariant}
	if err = WriteBuffered(client, Message{Welcome: &WelcomeMessage{version}}, &frame); err != nil {
		return err
	}
	start := time.Now()
	lastMessage := start
	var cadence cadence
	var previous, current boundary
	var cursor Revision
	if sent != nil {
		cursor = *sent
	}
	known := sent != nil
	timer := time.NewTimer(heartbeat)
	defer timer.Stop()
	for {
		latest, generation, closed := p.latest.wait(seen, ready, heartbeat, timer)
		if closed {
			return nil
		}
		if generation == seen {
			if err = WriteBuffered(client, ping, &frame); err != nil {
				return err
			}
			lastMessage = time.Now()
			continue
		}
		seen = generation
		revision := RevisionOf(latest.snapshot)
		if known && !revision.IsNewer(&cursor) {
			continue
		}
		cursor, known = revision, true
		if hello.Demand == nil {
			err = WriteSnapshot(client, latest.snapshot, &frame)
		} else {
			current.of(latest.snapshot)
			reset := !current.equal(&previous)
			previous, current = current, previous
			delivered := cadence.due(requested, time.Since(start), reset)
			switch {
			case !delivered.IsEmpty():
				err = WriteDemandSnapshot(client, latest.snapshot, requested, delivered, latest.recording, &frame)
			case time.Since(lastMessage) >= heartbeat:
				err = WriteBuffered(client, ping, &frame)
			default:
				continue
			}
		}
		if err != nil {
			return err
		}
		lastMessage = time.Now()
	}
}

// boundary es la frontera de hidratación que comparten emisor y receptor: otra
// época, sesión, estado de fuente, situación, jugador o parrilla invalida la
// caché del suscriptor.
type boundary struct {
	epoch     uint64
	session   uint64
	source    domain.SourceState
	situation domain.DrivingSituation
	player    uint32
	hasPlayer bool
	cars      []uint32
}

// of rellena b reutilizando su lista de coches.
func (b *boundary) of(snapshot *domain.Snapshot) {
	s := &snapshot.State
	b.epoch, b.session, b.source, b.situation = snapshot.Epoch, uint64(s.Session.ID), s.SourceState, s.DrivingSituation
	b.player, b.hasPlayer = 0, s.Player != nil
	if s.Player != nil {
		b.player = uint32(s.Player.Car)
	}
	b.cars = b.cars[:0]
	for i := range s.Cars {
		b.cars = append(b.cars, uint32(s.Cars[i].ID))
	}
	slices.Sort(b.cars)
}

func (b *boundary) equal(o *boundary) bool {
	return b.epoch == o.epoch && b.session == o.session && b.source == o.source && b.situation == o.situation &&
		b.hasPlayer == o.hasPlayer && b.player == o.player && slices.Equal(b.cars, o.cars)
}
