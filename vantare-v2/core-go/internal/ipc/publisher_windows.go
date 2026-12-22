package ipc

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
const heartbeat = time.Second

func DefaultPipeName() (string, error) { return pipe.DefaultPipeName() }

type published struct {
	snapshot  *domain.Snapshot
	recording *RecordingEvent
}
type Publisher struct {
	stop      *pipe.Event
	accept    func(*Peer) bool
	finished  chan struct{}
	closeOnce sync.Once
	mu        sync.Mutex
	closed    bool
	last      Revision
	hasLast   bool
	recording *RecordingEvent
	latest    latestSlot[published]
	demands   demandRegistry
}
type demandRegistry struct {
	masks    [maxClients]atomic.Uint64
	revision atomic.Uint64
}
type DemandSource struct{ registry *demandRegistry }

func (s DemandSource) Revision() uint64 {
	if s.registry == nil {
		return 0
	}
	return s.registry.revision.Load()
}
func (s DemandSource) Mask() uint64 {
	if s.registry == nil {
		return 0
	}
	var mask uint64
	for i := range s.registry.masks {
		mask |= s.registry.masks[i].Load()
	}
	return mask & allSignals
}
func (s DemandSource) Current() Demand          { return DemandFromMask(s.Mask()) }
func (p *Publisher) DemandSource() DemandSource { return DemandSource{&p.demands} }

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
		stop.Close()
		return nil, err
	}
	first, err := listener.Instance()
	if err != nil {
		stop.Close()
		return nil, err
	}
	p := &Publisher{stop: stop, accept: acceptPeer, finished: make(chan struct{})}
	go p.run(listener, first)
	return p, nil
}
func (p *Publisher) SetRecordingEvent(event *RecordingEvent) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.recording = nil
	if event != nil {
		p.recording = pointer(*event)
	}
}
func (p *Publisher) Publish(snapshot *domain.Snapshot) error {
	if snapshot == nil {
		return os.ErrInvalid
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return os.ErrClosed
	}
	rev := RevisionOf(snapshot)
	if p.hasLast && !rev.Follows(p.last) {
		return ErrNotNewer
	}
	p.hasLast = true
	p.last = rev
	p.latest.put(published{snapshot, p.recording})
	return nil
}
func (p *Publisher) Close() error {
	p.closeOnce.Do(func() {
		p.mu.Lock()
		p.closed = true
		p.mu.Unlock()
		p.stop.Set()
		p.latest.close()
		<-p.finished
		_ = p.stop.Close()
	})
	return nil
}
func (p *Publisher) run(listener *pipe.Listener, next *pipe.Pipe) {
	defer close(p.finished)
	var clients sync.WaitGroup
	defer clients.Wait()
	defer func() { _ = next.Close() }()
	var busy [maxClients]atomic.Bool
	for {
		err := next.Accept()
		if p.stop.IsSet() {
			return
		}
		fresh, freshErr := listener.Instance()
		if freshErr != nil {
			log.Printf("IPC: aceptación detenida al crear instancia: %v", freshErr)
			return
		}
		connected := next
		next = fresh
		if err == nil {
			launched := false
			for idx := range busy {
				if !busy[idx].CompareAndSwap(false, true) {
					continue
				}
				clients.Go(func() {
					defer busy[idx].Store(false)
					defer connected.Close()
					_ = p.serve(connected, idx)
				})
				launched = true
				break
			}
			if launched {
				continue
			}
		}
		_ = connected.Close()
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
	var frame []byte
	send := func(m Message) error { return WriteBuffered(client, m, &frame) }
	version, ok := Negotiate(hello.MinVersion, hello.MaxVersion)
	if !ok {
		reason := fmt.Sprintf("versiones %d..=%d no soportadas", hello.MinVersion, hello.MaxVersion)
		return errors.Join(send(Message{Reject: &RejectMessage{reason}}), VersionError{hello.MaxVersion})
	}
	requested := All()
	var generation uint64
	sent := hello.Cursor
	if hello.Demand != nil {
		requested = *hello.Demand
		if err = requested.Validate(); err != nil {
			return err
		}
		previous, seen, _ := p.latest.get()
		generation = seen
		if previous.snapshot != nil {
			sent = pointer(RevisionOf(previous.snapshot))
		}
	}
	p.demands.masks[idx].Store(requested.Mask() | 1<<63)
	p.demands.revision.Add(1)
	defer func() { p.demands.masks[idx].Store(0); p.demands.revision.Add(1) }()
	ready := p.latest.watch(idx)
	defer p.latest.unwatch(idx)
	if err = send(Message{Welcome: &WelcomeMessage{version}}); err != nil {
		return err
	}
	start := time.Now()
	lastMessage := start
	var cadence cadence
	var scope photoScope
	timer := time.NewTimer(heartbeat)
	timer.Stop()
	defer timer.Stop()
	for {
		latest, seen, closed := p.latest.wait(generation, ready, heartbeat, timer)
		if closed {
			return nil
		}
		if seen == generation {
			if err = send(Message{Ping: unitVariant}); err != nil {
				return err
			}
			lastMessage = time.Now()
			continue
		}
		generation = seen
		revision := RevisionOf(latest.snapshot)
		if !revision.IsNewer(sent) {
			continue
		}
		sent = &revision
		if hello.Demand == nil {
			dto := SnapshotToDTO(latest.snapshot, requested)
			err = send(Message{Snapshot: &dto})
		} else {
			reset := scope.update(latest.snapshot)
			delivered := cadence.due(requested, time.Since(start), reset)
			if delivered.IsEmpty() {
				if time.Since(lastMessage) < heartbeat {
					continue
				}
				err = send(Message{Ping: unitVariant})
			} else {
				dto := SnapshotToDTO(latest.snapshot, delivered)
				err = send(Message{DemandSnapshot: &DemandSnapshotMessage{dto, requested, delivered, latest.recording}})
			}
		}
		if err != nil {
			return err
		}
		lastMessage = time.Now()
	}
}

type photoScope struct {
	epoch     uint64
	session   domain.SessionID
	source    domain.SourceState
	situation domain.DrivingSituation
	player    domain.CarID
	hasPlayer bool
	cars      []domain.CarID
	scratch   []domain.CarID
}

func (b *photoScope) update(snapshot *domain.Snapshot) bool {
	s := &snapshot.State
	player := domain.CarID(0)
	if s.Player != nil {
		player = s.Player.Car
	}
	b.scratch = b.scratch[:0]
	for _, c := range s.Cars {
		b.scratch = append(b.scratch, c.ID)
	}
	slices.Sort(b.scratch)
	reset := b.epoch != snapshot.Epoch || b.session != s.Session.ID || b.source != s.SourceState ||
		b.situation != s.DrivingSituation || b.hasPlayer != (s.Player != nil) || b.player != player || !slices.Equal(b.cars, b.scratch)
	b.epoch, b.session, b.source, b.situation = snapshot.Epoch, s.Session.ID, s.SourceState, s.DrivingSituation
	b.player, b.hasPlayer = player, s.Player != nil
	b.cars, b.scratch = b.scratch, b.cars
	return reset
}
