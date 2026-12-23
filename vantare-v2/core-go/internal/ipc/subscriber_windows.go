package ipc

// Lado de overlays y Hub (ipc/src/subscriber.rs): mantiene la conexión con el
// núcleo, reconecta solo y guarda la última foto.

import (
	"errors"
	"log"
	"os"
	"sync/atomic"
	"time"

	"vantare/core/internal/domain"
	"vantare/core/internal/guard"
	"vantare/core/internal/ipc/pipe"
)

// retry es la espera entre intentos de conexión: el núcleo puede no haber
// arrancado.
const retry = 250 * time.Millisecond

const IncompatibleComponents = "Componentes incompatibles. Reinstala la misma versión de Vantare"

// RejectedError es el rechazo del saludo por parte del productor.
type RejectedError struct{ Reason string }

func (e RejectedError) Error() string { return "saludo rechazado: " + e.Reason }

// ConnectionStatus es el diagnóstico compartido de una conexión; los reintentos
// no lo borran.
type ConnectionStatus struct{ incompatible *atomic.Bool }

func NewConnectionStatus() ConnectionStatus { return ConnectionStatus{new(atomic.Bool)} }

func (c ConnectionStatus) Incompatible() bool { return c.incompatible.Load() }

func (c ConnectionStatus) failed(err error) {
	var version VersionError
	var rejected RejectedError
	if errors.As(err, &version) || errors.As(err, &rejected) {
		c.incompatible.Store(true)
	}
}

// Subscriber lo usa una sola goroutine; Close lo libera.
type Subscriber struct {
	name       string
	acceptPeer func(*Peer) bool
	demand     *Demand // nil: fotos completas
	connection ConnectionStatus
	feed       *feed
}

// feed es una conexión con su goroutine; cambiar la demanda la sustituye.
type feed struct {
	stop     *pipe.Event
	finished chan struct{}
	photos   chan *Photo // capacidad 1: gana la última
	activity atomic.Uint64
}

// Connect empieza a conectarse en segundo plano. acceptPeer decide por identidad
// (PID, imagen) si se confía en el servidor.
func Connect(name string, acceptPeer func(*Peer) bool) (*Subscriber, error) {
	return ConnectObserved(name, nil, NewConnectionStatus(), acceptPeer)
}

// ConnectRequested es Connect pidiendo solo las señales de demand.
func ConnectRequested(name string, demand Demand, acceptPeer func(*Peer) bool) (*Subscriber, error) {
	return ConnectObserved(name, &demand, NewConnectionStatus(), acceptPeer)
}

// ConnectObserved conecta con un diagnóstico compartido.
func ConnectObserved(name string, demand *Demand, connection ConnectionStatus,
	acceptPeer func(*Peer) bool) (*Subscriber, error) {
	if acceptPeer == nil {
		return nil, ErrPeer
	}
	if demand != nil {
		if err := demand.Validate(); err != nil {
			return nil, err
		}
		demand = pointer(*demand)
	}
	s := &Subscriber{name: name, acceptPeer: acceptPeer, demand: demand, connection: connection}
	feed, err := s.start(demand)
	if err != nil {
		return nil, err
	}
	s.feed = feed
	return s, nil
}

func (s *Subscriber) start(demand *Demand) (*feed, error) {
	stop, err := pipe.NewEvent()
	if err != nil {
		return nil, err
	}
	f := &feed{stop: stop, finished: make(chan struct{}), photos: make(chan *Photo, 1)}
	guard.Go("suscriptor de fotos", func() { s.run(f, demand) })
	return f, nil
}

// SetDemand reconecta con otra demanda: descarta lo pendiente y fuerza una
// entrega completa. El reemplazo se crea antes de cerrar la conexión anterior,
// así que un fallo la conserva.
func (s *Subscriber) SetDemand(demand Demand) error {
	if s.feed == nil {
		return os.ErrClosed
	}
	if err := demand.Validate(); err != nil {
		return err
	}
	if s.demand != nil && *s.demand == demand {
		return nil
	}
	next, err := s.start(&demand)
	if err != nil {
		return err
	}
	old := s.feed
	s.feed, s.demand = next, &demand
	return old.close()
}

// Photos entrega la foto pendiente más reciente; las intermedias se pierden a
// propósito. El canal es el de la demanda actual: se vuelve a pedir tras
// SetDemand. Tras Close es nil.
func (s *Subscriber) Photos() <-chan *Photo {
	if s.feed == nil {
		return nil
	}
	return s.feed.photos
}

// NextPhoto no espera: la foto nueva o nil.
func (s *Subscriber) NextPhoto() *Photo {
	select {
	case photo := <-s.Photos():
		return photo
	default:
		return nil
	}
}

// Next es NextPhoto sin la demanda que la acompaña.
func (s *Subscriber) Next() (*domain.Snapshot, bool) {
	if photo := s.NextPhoto(); photo != nil {
		return photo.Snapshot, true
	}
	return nil, false
}

// Activity cuenta los mensajes válidos, latidos incluidos: distingue un núcleo
// vivo sin fotos nuevas de una tubería muda.
func (s *Subscriber) Activity() uint64 {
	if s.feed == nil {
		return 0
	}
	return s.feed.activity.Load()
}

func (s *Subscriber) Incompatible() bool { return s.connection.Incompatible() }

// Close cancela la E/S y espera a la goroutine.
func (s *Subscriber) Close() error {
	f := s.feed
	if f == nil {
		return nil
	}
	s.feed = nil
	return f.close()
}

func (f *feed) close() error {
	f.stop.Set()
	<-f.finished
	return f.stop.Close()
}

func (f *feed) put(photo *Photo) {
	select {
	case <-f.photos:
	default:
	}
	f.photos <- photo // único productor: siempre hay sitio
}

func (s *Subscriber) run(f *feed, demand *Demand) {
	defer close(f.finished)
	// El cursor sobrevive a las reconexiones: evita repeticiones mientras el
	// productor siga en su época.
	var cursor *Revision
	reported := false
	for {
		// Cualquier error (par caído, mudo u hostil) se resuelve reconectando.
		s.connection.failed(s.session(f, demand, &cursor))
		if s.connection.Incompatible() && !reported {
			log.Print(IncompatibleComponents)
			reported = true
		}
		if f.stop.Wait(retry) {
			return
		}
	}
}

func (s *Subscriber) session(f *feed, demand *Demand, cursor **Revision) error {
	client, err := pipe.Connect(s.name, f.stop, IOTimeout)
	if err != nil {
		return err
	}
	defer client.Close()
	server, err := client.ServerPeer()
	if err != nil {
		return err
	}
	if !s.acceptPeer(&server) {
		return ErrPeer
	}
	hello := &HelloMessage{MinVersion: DTOVersion, MaxVersion: DTOVersion, Cursor: *cursor, Demand: demand}
	if demand != nil {
		hello.Cursor = nil
	}
	if err = WriteMessage(client, Message{Hello: hello}); err != nil {
		return err
	}
	answer, err := ReadMessage(client)
	switch {
	case err != nil:
		return err
	case answer.Welcome != nil:
		if !Supports(answer.Welcome.Version) {
			return VersionError{answer.Welcome.Version}
		}
	case answer.Reject != nil:
		return RejectedError{answer.Reject.Reason}
	default:
		return protocol("se esperaba Welcome")
	}
	f.activity.Add(1)
	var previous *domain.Snapshot
	var body []byte
	for {
		message, err := ReadBuffered(client, &body)
		if err != nil {
			return err
		}
		switch {
		case message.Ping != nil:
		case message.Snapshot != nil:
			if demand != nil {
				return protocol("se esperaba foto con demanda")
			}
			w, all := message.Snapshot, All()
			if err = restore(&w.Snapshot, nil, all, all); err != nil {
				return err
			}
			if revision := RevisionOf(&w.Snapshot); revision.IsNewer(*cursor) {
				if err = w.checkVersion(); err != nil {
					return err
				}
				s.connection.incompatible.Store(false)
				f.put(pointer(Full(&w.Snapshot)))
				*cursor = &revision
			}
		case message.DemandSnapshot != nil:
			m := message.DemandSnapshot
			if err = m.Requested.Validate(); err != nil {
				return err
			}
			// La lista entregada es parcial: las identidades pueden quedar retenidas.
			if m.Delivered.Mask()&^m.Requested.Mask() != 0 {
				return protocol("señal no solicitada")
			}
			if demand == nil || *demand != m.Requested || !m.Requested.Covers(m.Delivered) {
				return protocol("entrega fuera de la demanda")
			}
			snapshot := &m.Snapshot.Snapshot
			revision := RevisionOf(snapshot)
			if !revision.IsNewer(*cursor) {
				break
			}
			if previous != nil && !sameScope(snapshot, previous, m.Delivered) {
				previous = nil
			}
			if previous == nil && !m.Delivered.Covers(m.Requested) {
				return protocol("primera entrega sin hidratación completa")
			}
			if err = restore(snapshot, previous, m.Requested, m.Delivered); err != nil {
				return err
			}
			if err = m.Snapshot.checkVersion(); err != nil {
				return err
			}
			s.connection.incompatible.Store(false)
			// La retenida es otra copia: la entregada ya es de quien la recibe.
			previous = pointer(snapshot.Clone())
			f.put(&Photo{Snapshot: snapshot, Demand: m.Requested, Recording: m.RecordingEvent})
			*cursor = &revision
		default:
			return protocol("mensaje inesperado")
		}
		f.activity.Add(1)
	}
}

// sameScope dice si los valores retenidos de old siguen valiendo para next.
func sameScope(next, old *domain.Snapshot, delivered Demand) bool {
	var a, b boundary
	a.received(next, delivered)
	b.received(old, delivered)
	return a.equal(&b)
}

// received es of visto desde el cable: solo cuenta lo entregado.
func (b *boundary) received(snapshot *domain.Snapshot, delivered Demand) {
	b.of(snapshot)
	if !delivered.playerData() {
		b.player, b.hasPlayer = 0, false
	}
	if !delivered.carData() {
		b.cars = b.cars[:0]
	}
}
