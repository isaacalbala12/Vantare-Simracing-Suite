package acc

import (
	"errors"
	"io/fs"
	"log"
	"math"
	"net"
	"reflect"
	"strconv"
	"time"

	"vantare/core/internal/adapter"
	"vantare/core/internal/domain"
	"vantare/core/internal/guard"
)

const (
	readInterval  = 5 * time.Millisecond
	idleInterval  = 100 * time.Millisecond // juego abierto, sin datos nuevos
	retryInterval = time.Second            // juego cerrado
	// quietAfter supera todas las caducidades. Pasado sin datos se sueltan las
	// páginas: nuestras propias vistas mantendrían viva la memoria de un juego
	// cerrado.
	quietAfter   = 2 * time.Second
	maxPerPoll   = 256
	logEvery     = time.Minute
	registerWait = 2 * time.Second
	rejectedWait = 10 * time.Second
)

// errUnstable: el juego estaba escribiendo; se lee en la siguiente vuelta.
var errUnstable = errors.New("la página de ACC no se estabilizó")

type pageSource interface {
	// stable devuelve una copia coherente, válida hasta la siguiente lectura.
	stable(numbered bool) ([]byte, error)
	Close() error
}

type datagram struct {
	bytes []byte
	err   error
}

// socket lee en su propia goroutine; el canal acotado deja la espera al búfer
// del sistema.
type socket struct {
	conn     *net.UDPConn
	received chan datagram
	done     chan struct{}
}

func dial(port uint16) (*socket, error) {
	address, err := net.ResolveUDPAddr("udp4", "127.0.0.1:"+strconv.Itoa(int(port)))
	if err != nil {
		return nil, err
	}
	conn, err := net.DialUDP("udp4", nil, address)
	if err != nil {
		return nil, err
	}
	s := &socket{conn: conn, received: make(chan datagram, maxPerPoll), done: make(chan struct{})}
	guard.Go("UDP de ACC", s.read)
	return s, nil
}

func (s *socket) read() {
	buffer := make([]byte, maxDatagram)
	for {
		n, err := s.conn.Read(buffer)
		d := datagram{bytes: append([]byte(nil), buffer[:n]...), err: err}
		select {
		case s.received <- d:
		case <-s.done:
			return
		}
		if err != nil {
			return
		}
	}
}

func (s *socket) send(b []byte) error {
	_, err := s.conn.Write(b)
	return err
}

func (s *socket) close() {
	close(s.done)
	_ = s.conn.Close()
}

// Acc lee ACC en vivo sin abrir ningún proceso: memoria compartida y UDP.
type Acc struct {
	t          *translator
	open       func(kind int) (pageSource, error)
	configPath func() (string, error)
	pages      [3]pageSource
	socket     *socket
	config     string

	retry, nextRead, nextRegister, nextEntries, nextTrack time.Duration

	registration []byte
	lastUDP      *time.Duration
	lastData     *time.Duration
	latest       *domain.Observation
	loggedAt     *time.Duration
	closed       bool
}

var _ adapter.Adapter = (*Acc)(nil)

func newLive(open func(int) (pageSource, error), configPath func() (string, error)) *Acc {
	return &Acc{t: newTranslator(domain.SourceKindLive), open: open, configPath: configPath}
}

func (a *Acc) Close() error {
	a.closed = true
	a.disconnect()
	return a.closePages()
}

func (a *Acc) closePages() error {
	var errs []error
	for i, p := range a.pages {
		if p != nil {
			errs = append(errs, p.Close())
			a.pages[i] = nil
		}
	}
	return errors.Join(errs...)
}

func (a *Acc) present() bool {
	return a.pages[pagePhysics] != nil || a.pages[pageGraphics] != nil || a.pages[pageStatic] != nil
}

func (a *Acc) quiet(now time.Duration) bool {
	return a.lastData == nil || now-*a.lastData >= quietAfter
}

func (a *Acc) FreshnessDetail(s *domain.Snapshot) string { return freshnessDetail(s) }

// NextPoll: con ACC cerrado no hay sondeo rápido.
func (a *Acc) NextPoll() (time.Duration, bool) {
	switch {
	case a.closed:
		return 0, false
	case !a.present():
		return a.retry, true
	}
	return a.nextRead, true
}

func (a *Acc) report(now time.Duration, err error) {
	if a.loggedAt != nil && now-*a.loggedAt < logEvery {
		return
	}
	a.loggedAt = &now
	log.Printf("ACC: %v", err)
}

// connect abre lo que falte, como mucho una vez por segundo.
func (a *Acc) connect(now time.Duration) {
	if now < a.retry {
		return
	}
	a.retry = now + retryInterval
	if a.quiet(now) {
		_ = a.closePages()
	}
	for i := range a.pages {
		if a.pages[i] == nil {
			if p, err := a.open(i); err == nil {
				a.pages[i] = p
			}
		}
	}
	if !a.present() {
		// Juego cerrado: lo siguiente es otra sesión.
		a.disconnect()
		if a.t.pages[pageStatic].ok {
			previous := a.t
			a.t = newTranslator(previous.kind)
			a.t.epoch = previous.epoch + 1
			a.latest, a.lastData = nil, nil
		}
		return
	}
	if a.socket != nil {
		return
	}
	// El broadcasting es una fuente opcional: su fallo nunca omite la memoria.
	if err := a.register(now); err != nil {
		a.report(now, err)
	}
}

func (a *Acc) register(now time.Duration) error {
	if a.config == "" {
		path, err := a.configPath()
		if err != nil {
			return err
		}
		a.config = path
	}
	b, err := readConfig(a.config)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return errors.New("broadcasting.json no se puede leer")
	}
	if len(trimASCII(b)) == 0 {
		return nil
	}
	c, err := parseConfig(b)
	if err != nil {
		return err
	}
	message, err := registrationMessage(c)
	if err != nil {
		return err
	}
	s, err := dial(c.port)
	if err != nil {
		return err
	}
	if err := s.send(message); err != nil {
		s.close()
		return err
	}
	a.socket, a.registration, a.nextRegister = s, message, now+registerWait
	return nil
}

func trimASCII(b []byte) []byte {
	for len(b) > 0 && (b[0] == ' ' || b[0] >= '\t' && b[0] <= '\r') {
		b = b[1:]
	}
	return b
}

func (a *Acc) connectionID() (int32, bool) {
	if a.t.connection == nil {
		return 0, false
	}
	return *a.t.connection, true
}

// receive drena lo llegado. refresh pide revisar la foto aunque lo rechazado no
// sea una muestra.
func (a *Acc) receive(now time.Duration) (changed, refresh bool, err error) {
	if a.socket == nil {
		return false, false, nil
	}
	rejected := 0
drain:
	for range maxPerPoll {
		var d datagram
		select {
		case d = <-a.socket.received:
		default:
			break drain
		}
		if d.err != nil {
			return changed, true, d.err
		}
		before, had := a.connectionID()
		received, err := a.t.udp(d.bytes, now)
		if err != nil {
			refresh = true
			if m, parseErr := parse(d.bytes); parseErr == nil {
				if r, ok := m.(registration); ok && !r.success {
					a.nextRegister = now + rejectedWait
					a.report(now, errors.New("registro UDP rechazado: revisa connectionPassword en broadcasting.json; reintento en 10 s"))
					continue
				}
			}
			rejected++
			continue
		}
		a.lastUDP, a.lastData = &now, &now
		changed = changed || received
		if id, has := a.connectionID(); id != before || has != had {
			changed = true
			a.nextRegister = now + registerWait
		}
	}
	if rejected > 0 {
		a.report(now, errors.New("datagramas UDP inválidos descartados"))
	}
	if now >= a.nextRegister {
		if a.t.connection == nil {
			// La respuesta puede llegar tarde: se conserva el puerto.
			if err := a.socket.send(a.registration); err != nil {
				return changed, refresh, err
			}
			a.nextRegister = now + registerWait
		} else if a.lastUDP == nil || now-*a.lastUDP >= registerWait {
			a.disconnect()
			return changed, refresh, nil
		}
	}
	id, ok := a.connectionID()
	if !ok {
		return changed, refresh, nil
	}
	if a.t.requestEntries && now >= a.nextEntries {
		if err := a.socket.send(request(10, id)); err != nil {
			return changed, refresh, err
		}
		a.nextEntries = now + time.Second
		a.t.requestEntries = false
	}
	if a.t.requestTrack && now >= a.nextTrack {
		if err := a.socket.send(request(11, id)); err != nil {
			return changed, refresh, err
		}
		a.nextTrack = now + time.Second
	}
	return changed, refresh, nil
}

func (a *Acc) disconnect() {
	if a.socket != nil {
		_ = a.socket.send([]byte{9}) // UNREGISTER, mejor esfuerzo
		a.socket.close()
		a.socket = nil
	}
	a.t.connection = nil
}

func (a *Acc) Poll(now time.Duration) (domain.Observation, bool, error) {
	none := domain.Observation{}
	if a.closed {
		return none, false, adapter.ErrDisconnected
	}
	if now < a.nextRead {
		if !a.present() {
			return none, false, adapter.ErrDisconnected
		}
		return none, false, nil
	}
	a.connect(now)
	if !a.present() {
		a.nextRead = a.retry
		return none, false, adapter.ErrDisconnected
	}
	changed, rejectedPage := false, false
	// static primero: no interpretar páginas de una versión sin comprobar.
	for _, i := range [...]int{pageStatic, pagePhysics, pageGraphics} {
		if a.pages[i] == nil {
			continue
		}
		b, err := a.pages[i].stable(i != pageStatic)
		if errors.Is(err, errUnstable) {
			continue
		}
		if err != nil {
			_ = a.pages[i].Close()
			a.pages[i] = nil
			continue
		}
		updated, err := a.t.shm(i, b, now)
		if err != nil {
			rejectedPage = true
			break
		}
		if updated {
			changed = true
			if i != pageStatic {
				a.lastData = &now
			}
		}
	}
	received, refresh, err := a.receive(now)
	changed = changed || received
	if err != nil {
		// La memoria sigue operativa y el UDP envejece por señal.
		a.report(now, errors.New("broadcasting cortado; reconectando"))
		a.disconnect()
		refresh = true
	}
	interval := readInterval
	if a.quiet(now) {
		interval = idleInterval
	}
	a.nextRead = min(now, math.MaxInt64-interval) + interval
	if rejectedPage {
		a.latest = nil // al recuperarse se publica también el UDP recibido
		return none, false, adapter.RejectedError("página ACC sin layout admitido")
	}
	if !changed && !refresh && a.latest != nil && !a.t.needsRefresh(a.latest.Origin.ReceivedAt, now) {
		return none, false, nil
	}
	observation, ok := a.t.observe(now)
	if !ok {
		return none, false, adapter.ErrDisconnected
	}
	// La caducidad se publica también con el packetId quieto, una sola vez.
	if !changed && a.latest != nil && reflect.DeepEqual(a.latest.State, observation.State) {
		// Caducidad sin efecto visible: confirmarla evita rehacer en cada vuelta.
		a.latest.Origin.ReceivedAt = now
		return none, false, nil
	}
	a.latest = &observation
	return observation, true, nil
}
