package hubhost

// La salida hacia la interfaz. Electron puede tardar en leer (el juego cargando,
// el equipo que despierta): la sesión deja aquí sus mensajes y sigue leyendo, y
// una goroutine los escribe en orden.

import (
	"errors"
	"io"
	"os"
	"slices"
	"sync"
	"time"

	"vantare/core/internal/guard"
)

const (
	// writeStall es lo que un mensaje puede esperar a que la interfaz lea. Un
	// equipo cargado o que despierta pagina durante decenas de segundos; pasado
	// un minuto entero sin sitio, la interfaz está colgada.
	writeStall = time.Minute
	// outLimit es lo que puede haber sin escribir: 32 mensajes del tamaño máximo.
	outLimit = 32 * Limit
	// closeFlush es lo que Close espera a que salga lo pendiente: lo mismo que un
	// cierre forzado.
	closeFlush = 2 * time.Second
)

// ErrUIStalled: la interfaz ha dejado de leer.
var ErrUIStalled = errors.New("hub: the UI stopped reading")

// slowWriter es una salida que puede bloquearse y que se sabe cortar (pipe.Pipe).
type slowWriter interface {
	io.Writer
	SetWriteTimeout(time.Duration)
	AbortWrites()
}

type outbox struct {
	to    slowWriter
	wake  chan struct{}
	done  chan struct{} // se cierra al acabar la goroutine
	limit int

	mu      sync.Mutex // protege lo que sigue
	queue   [][]byte
	size    int // lo encolado y lo que se está escribiendo
	err     error
	closing bool
}

func newOutbox(to slowWriter, stall time.Duration, limit int) *outbox {
	to.SetWriteTimeout(stall)
	o := &outbox{to: to, limit: limit, wake: make(chan struct{}, 1), done: make(chan struct{})}
	guard.Go("salida hacia la interfaz", o.run)
	return o
}

// Write encola un mensaje; falla si ya no puede salir.
func (o *outbox) Write(message []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.err == nil && o.size+len(message) > o.limit {
		o.err = ErrUIStalled
		o.to.AbortWrites()
	}
	if o.err != nil {
		return 0, o.err
	}
	o.queue = append(o.queue, slices.Clone(message))
	o.size += len(message)
	o.signal()
	return len(message), nil
}

func (o *outbox) signal() {
	select {
	case o.wake <- struct{}{}:
	default:
	}
}

// failed dice por qué ya no sale nada, o nil.
func (o *outbox) failed() error {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.err
}

func (o *outbox) run() {
	// Si cae con un pánico, quien escriba se entera.
	ended := errors.New("hub: the UI writer stopped")
	defer func() {
		o.mu.Lock()
		if o.err == nil {
			o.err = ended
		}
		o.queue = nil
		o.mu.Unlock()
		close(o.done)
	}()
	for {
		o.mu.Lock()
		if o.err != nil || len(o.queue) == 0 && o.closing {
			o.mu.Unlock()
			return
		}
		if len(o.queue) == 0 {
			o.mu.Unlock()
			<-o.wake
			continue
		}
		next := o.queue[0]
		o.queue[0], o.queue = nil, o.queue[1:]
		o.mu.Unlock()
		_, err := o.to.Write(next)
		o.mu.Lock()
		o.size -= len(next)
		if err != nil && o.err == nil {
			if errors.Is(err, os.ErrDeadlineExceeded) {
				err = ErrUIStalled
			}
			o.err = err
		}
		o.mu.Unlock()
	}
}

// close deja salir lo pendiente durante flush, corta lo que quede y espera a la
// goroutine.
func (o *outbox) close(flush time.Duration) {
	o.mu.Lock()
	o.closing = true
	o.mu.Unlock()
	o.signal()
	select {
	case <-o.done:
	case <-time.After(flush):
		o.to.AbortWrites()
		<-o.done
	}
}
