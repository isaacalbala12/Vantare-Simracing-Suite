// El bucle de entrega a storage: órdenes de sesión, bloques, relanzamiento y
// final. Sin proceso ni reloj: los pone storage.

package flows

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"sync/atomic"
	"time"

	"vantare/core/internal/jsonx"
)

const (
	sessionQueue = 64
	idleProbe    = time.Second
	receivePoll  = 20 * time.Millisecond
)

type sessionDelivery struct {
	disabled atomic.Bool // storage no admite metadatos
	dropped  atomic.Uint64
}

type sessionPump struct {
	events        <-chan SessionEvent
	delivery      *sessionDelivery
	pending       *SessionEvent
	confirmedOpen *SessionEvent
	resumed       bool
	warnedReject  bool
	warnedLoss    bool
}

func (s *sessionPump) warnLoss() {
	if !s.warnedLoss && s.delivery.dropped.Load() > 0 {
		log.Print("grabación: eventos de sesión descartados por cola llena/desconectada")
		s.warnedLoss = true
	}
}

func sameJSON(a, b any) bool {
	x, errX := jsonx.Marshal(a)
	y, errY := jsonx.Marshal(b)
	return errX == nil && errY == nil && bytes.Equal(x, y)
}

func (s *sessionPump) drain(pipe *storagePipe) error {
	s.warnLoss()
	limit := sessionQueue
	if s.pending != nil {
		limit++
	}
	for range limit {
		if s.pending == nil {
			select {
			case e := <-s.events:
				s.pending = &e
			default:
				return nil
			}
		}
		event := s.pending
		if s.delivery.disabled.Load() {
			s.pending = nil
			continue
		}
		response, err := pipe.exchange(event.command())
		if err != nil {
			return err
		}
		// Storage confirma tras COMMIT, así que al reanudar ya suele tener la
		// apertura. Si la pide, repetir la orden original (el coche y la hora
		// del tracker pueden haber cambiado).
		if open := s.confirmedOpen; s.resumed && event.Tag != SessionOpen && open != nil && open.sameSession(event) &&
			sameJSON(response, []any{"rejected", "missing"}) {
			if response, err = pipe.exchange(open.command()); err != nil {
				return err
			}
			if !sameJSON(response, open.acknowledgment()) {
				return invalidData("reapertura de sesión rechazada")
			}
			if response, err = pipe.exchange(event.command()); err != nil {
				return err
			}
		}
		if sameJSON(response, event.acknowledgment()) {
			switch {
			case event.Tag == SessionOpen:
				s.confirmedOpen = event
			case event.Tag == SessionClose && s.confirmedOpen != nil && s.confirmedOpen.sameSession(event):
				s.confirmedOpen = nil
			}
			s.pending = nil
			continue
		}
		a := arr(response, 2)
		var kind, reason string
		if a != nil {
			kind, _ = a[0].(string)
			reason, _ = a[1].(string)
		}
		switch {
		case kind == "unsupported" && reason == "meta":
			s.delivery.disabled.Store(true)
		case kind == "rejected":
			// Aviso, también tras relanzar: repetir la orden pendiente nunca da
			// conflicto y uno posterior no pone en duda lo guardado.
			if !s.warnedReject {
				log.Printf("grabación: evento de sesión rechazado: %s", reason)
				s.warnedReject = true
			}
		default:
			return invalidData("ACK de sesión desconocido")
		}
		s.pending = nil
	}
	return nil
}

// relaunchPolicy: tres intentos (250, 500 y 1000 ms; el tope aprobado de 2 s no
// llega a actuar) y solo un minuto escribiendo bien los repone.
type relaunchPolicy struct {
	attempts     int
	writingSince time.Time
}

func (r *relaunchPolicy) delay() (time.Duration, bool) {
	r.writingSince = time.Time{}
	if r.attempts >= 3 {
		return 0, false
	}
	r.attempts++
	return 250 * time.Millisecond << (r.attempts - 1), true
}

func (r *relaunchPolicy) written(now time.Time) {
	if r.writingSince.IsZero() {
		r.writingSince = now
	}
	if now.Sub(r.writingSince) >= time.Minute {
		r.attempts = 0
	}
}

type storageHealth struct {
	replacementStarts atomic.Uint64
	relaunches        atomic.Uint64
	down              atomic.Bool
}

// interrupted nunca vuelve a false: los relanzamientos se acumulan.
func (h *storageHealth) interrupted() bool {
	// down primero: quien lo lee ya en false ve el relanzamiento contado.
	return h.down.Load() || h.relaunches.Load() > 0
}

type waitResult uint8

const (
	waitTimeout waitResult = iota
	waitFinish
	waitCancelled
)

// pumpStorage es el proceso visto desde el pump.
type pumpStorage interface {
	// replace arranca otro storage sobre pipe; confirmed es el último bloque
	// confirmado.
	replace(pipe *storagePipe, confirmed uint64) error
	probe() error
	// receive espera un bloque: ok=false sin bloque; closed si no habrá más.
	receive(chunks <-chan *SeriesChunk) (chunk *SeriesChunk, closed bool)
	wait(finish <-chan uint64, cancel <-chan struct{}, delay time.Duration) (uint64, waitResult)
}

type pump struct {
	chunks    <-chan *SeriesChunk
	finish    <-chan uint64
	cancel    <-chan struct{}
	watermark *atomic.Uint64
	sessions  *sessionPump
	health    *storageHealth
	losses    *SeriesLosses
	now       func() time.Time
	// firstData corre una vez, antes de enviar el primer bloque.
	firstData func()

	chunk           *SeriesChunk
	appendStarted   bool
	closing         bool
	attempted       uint64
	closeRelaunched bool
	policy          relaunchPolicy
	nextProbe       time.Time
}

func (p *pump) checkControl() error {
	select {
	case <-p.cancel:
		return ErrInterrupted
	default:
	}
	select {
	case attempted := <-p.finish:
		p.closing, p.attempted = true, attempted
	default:
	}
	return nil
}

// initialize recibe el ready del primer proceso, relanzándolo si cae antes.
func (p *pump) initialize(pipe *storagePipe, storage pumpStorage, ready SeriesStorageState, err error) error {
	if errors.Is(err, ErrBrokenPipe) {
		ready, err = p.recover(pipe, storage, err)
	}
	if err != nil {
		return err
	}
	p.watermark.Store(ready.Watermark)
	return nil
}

func (p *pump) run(pipe *storagePipe, storage pumpStorage, stopLog io.Writer) (SeriesStorageState, error) {
	p.nextProbe = p.now().Add(idleProbe)
	for {
		state, err := p.drive(pipe, storage, stopLog)
		if !errors.Is(err, ErrBrokenPipe) {
			return state, err
		}
		if _, err := p.recover(pipe, storage, err); err != nil {
			return SeriesStorageState{}, err
		}
	}
}

func (p *pump) recover(pipe *storagePipe, storage pumpStorage, cause error) (ready SeriesStorageState, _ error) {
	p.health.down.Store(true)
	p.losses.down()
	for {
		if err := p.checkControl(); err != nil {
			return ready, err
		}
		if !p.closing {
			delay, ok := p.policy.delay()
			if !ok {
				return ready, cause
			}
			attempted, result := storage.wait(p.finish, p.cancel, delay)
			switch result {
			case waitFinish:
				p.closing, p.attempted = true, attempted
			case waitCancelled:
				return ready, ErrInterrupted
			default:
				if err := p.checkControl(); err != nil {
					return ready, err
				}
			}
		}
		if p.closing {
			if p.closeRelaunched {
				return ready, cause
			}
			p.closeRelaunched = true
		}
		err := storage.replace(pipe, p.watermark.Load())
		if err == nil {
			// El reemplazo ya arrancó. Su primera respuesta solo llega tras
			// reabrir la base; el tope absoluto del cierre sigue corriendo.
			p.health.replacementStarts.Add(1)
			ready, err = pipe.state("ready")
		}
		switch {
		case err == nil:
			if ready.Finished || ready.Watermark < p.watermark.Load() {
				return ready, invalidData("ready contradice el prefijo de grabación confirmado")
			}
			p.sessions.resumed = true
			p.nextProbe = p.now().Add(idleProbe)
			p.losses.resumed()
			p.health.relaunches.Add(1)
			p.health.down.Store(false)
			log.Printf("grabación: storage relanzado; bloques perdidos hasta ahora: %d", p.losses.count())
			return ready, nil
		case !errors.Is(err, ErrBrokenPipe):
			return ready, err
		}
		cause = err
	}
}

func (p *pump) append(pipe *storagePipe) error {
	if p.chunk == nil {
		return nil
	}
	p.appendStarted = true
	if p.firstData != nil {
		p.firstData()
		p.firstData = nil
	}
	// El motivo se calcula en cada envío, también al reenviar tras relanzar.
	confirmed, err := pipe.append(p.chunk, p.losses.before(p.chunk.Index))
	if err != nil {
		return err
	}
	p.losses.answered()
	p.watermark.Store(confirmed)
	p.chunk, p.appendStarted = nil, false
	p.policy.written(p.now())
	return nil
}

func (p *pump) drive(pipe *storagePipe, storage pumpStorage, stopLog io.Writer) (none SeriesStorageState, _ error) {
	for {
		if err := p.checkControl(); err != nil {
			return none, err
		}
		// Las órdenes de sesión en cola no adelantan al append sin ACK.
		if p.appendStarted {
			if err := p.append(pipe); err != nil {
				return none, err
			}
		}
		if err := p.sessions.drain(pipe); err != nil {
			return none, err
		}
		if err := p.append(pipe); err != nil {
			return none, err
		}
		if p.closing {
			// El productor se detuvo antes de pedir el cierre.
			for more := true; more; {
				select {
				case chunk, ok := <-p.chunks:
					if more = ok; ok {
						p.chunk = chunk
						if err := p.append(pipe); err != nil {
							return none, err
						}
					}
				default:
					more = false
				}
			}
			// Incluye la cola final: todo lo descartado hasta attempted.
			limit := p.attempted
			if limit != math.MaxUint64 {
				limit++
			}
			return finishStorage(pipe, p.watermark.Load(), p.attempted, p.losses.before(limit), stopLog)
		}
		chunk, closed := storage.receive(p.chunks)
		switch {
		case closed:
			return none, fmt.Errorf("productor terminó sin finish: %w", ErrInterrupted)
		case chunk != nil:
			p.chunk = chunk
		default:
			p.losses.caughtUp()
			if now := p.now(); !now.Before(p.nextProbe) {
				if err := storage.probe(); err != nil {
					return none, err
				}
				p.nextProbe = now.Add(idleProbe)
			}
		}
	}
}

func finishStorage(pipe *storagePipe, watermark, attempted uint64, cause LossCause, stopLog io.Writer) (SeriesStorageState, error) {
	command := []any{"finish", attempted}
	if cause != "" {
		command = append(command, string(cause))
	}
	if err := pipe.send(command); err != nil {
		return SeriesStorageState{}, err
	}
	state, err := pipe.state("finished")
	if err != nil {
		return state, err
	}
	// #2905: lo confirmado no puede quedar detrás del último ACK ni hablar de
	// otros intentos que los pedidos.
	if state.Watermark < watermark || state.Attempted != attempted {
		return SeriesStorageState{}, invalidData("finished contradice lo confirmado o lo pedido")
	}
	// El fallo de stop no invalida la confirmación durable (#2884).
	if err := pipe.send([]any{"stop"}); err != nil {
		if !state.Finished {
			return SeriesStorageState{}, err
		}
		fmt.Fprintf(stopLog, "cierre de grabación: stop no enviado: %v\n", err)
	}
	return state, nil
}
