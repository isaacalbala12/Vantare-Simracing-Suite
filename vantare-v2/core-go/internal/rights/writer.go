package rights

import (
	"fmt"
	"slices"
	"sync"
	"time"

	"vantare/core/internal/guard"
	"vantare/core/internal/services"
)

const (
	// persistLag: una marca de reloj que tarda más en llegar a disco es un fallo
	// del almacén, aunque la escritura no haya vuelto todavía.
	persistLag = 15 * time.Second
	// storeMargin es cuánto se mantiene el acceso, fuera de pista, con el almacén
	// fallando. En pista se mantiene hasta salir.
	storeMargin = 5 * time.Minute
)

type writeJob struct {
	run   func() error
	mark  bool          // marca periódica: la sustituye la siguiente
	since time.Duration // tick de la marca más antigua que aún no está en disco
	done  chan error
}

// errWriterPanicked: un pánico al escribir es un fallo del programa, no del
// disco; no admite margen ni sesión de pista.
var errWriterPanicked = fmt.Errorf("%w: el escritor entró en pánico", services.ErrStorage)

// attempt es run con el pánico convertido en fallo de almacén: la orden que
// espera se entera y la marca deniega.
func (j *writeJob) attempt() (err error) {
	err = errWriterPanicked
	defer guard.Catch("escritor de derechos", nil)
	return j.run()
}

// writer hace, en orden y en una sola goroutine, las escrituras posteriores a la
// apertura, para que publicar no espere al disco. La cola no pasa de tres: una
// orden a la vez y, a cada lado, una marca.
type writer struct {
	mu       sync.Mutex
	queue    []*writeJob
	running  *writeJob
	failed   error
	lost     *time.Duration // tick de la primera marca perdida desde la última escrita
	landed   bool           // alguna marca ha llegado a disco
	panicked bool
	closed   bool
	wake     chan struct{}
	finished chan struct{}
}

func newWriter() *writer {
	w := &writer{wake: make(chan struct{}, 1), finished: make(chan struct{})}
	guard.Go("escritor de derechos", w.loop)
	return w
}

// do encola la escritura de una orden; su resultado llega por el canal.
func (w *writer) do(run func() error) <-chan error {
	job := &writeJob{run: run, done: make(chan error, 1)}
	w.mu.Lock()
	w.queue = append(w.queue, job)
	w.mu.Unlock()
	w.signal()
	return job.done
}

// mark encola la marca de ahora y dice si las anteriores han llegado a tiempo.
func (w *writer) mark(tick time.Duration, run func() error) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if n := len(w.queue); n > 0 && w.queue[n-1].mark {
		w.queue[n-1].run = run
	} else {
		w.queue = append(w.queue, &writeJob{run: run, mark: true, since: tick})
	}
	w.signal()
	if w.panicked {
		return errWriterPanicked
	}
	if w.failed == nil && w.behind(tick) > persistLag {
		return services.ErrStorage
	}
	return w.failed
}

// behind es cuánto hace de la marca más antigua que no está en disco. Con mu.
func (w *writer) behind(tick time.Duration) time.Duration {
	if w.lost != nil {
		return tick - *w.lost
	}
	if w.running != nil && w.running.mark {
		return tick - w.running.since
	}
	if i := slices.IndexFunc(w.queue, func(j *writeJob) bool { return j.mark }); i >= 0 {
		return tick - w.queue[i].since
	}
	return 0
}

func (w *writer) status(tick time.Duration) (behind time.Duration, landed bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.behind(tick), w.landed
}

func (w *writer) signal() {
	select {
	case w.wake <- struct{}{}:
	default:
	}
}

func (w *writer) loop() {
	defer close(w.finished)
	for {
		w.mu.Lock()
		if len(w.queue) == 0 {
			closed := w.closed
			w.mu.Unlock()
			if closed {
				return
			}
			<-w.wake
			continue
		}
		job := w.queue[0]
		w.queue, w.running = slices.Delete(w.queue, 0, 1), job
		w.mu.Unlock()
		err := job.attempt()
		w.mu.Lock()
		w.running = nil
		if err == errWriterPanicked {
			w.panicked, err = w.panicked || job.mark, services.ErrStorage
		}
		// El fallo de una orden lo recibe la orden; lo que se arrastra es el de la marca.
		switch {
		case err == nil:
			w.failed, w.lost, w.landed = nil, nil, w.landed || job.mark
		case job.mark:
			w.failed = err
			if w.lost == nil {
				w.lost = &job.since
			}
		}
		w.mu.Unlock()
		if job.done != nil {
			job.done <- err
		}
	}
}

// close termina lo encolado; no admite más trabajo.
func (w *writer) close() {
	w.mu.Lock()
	w.closed = true
	w.mu.Unlock()
	w.signal()
	<-w.finished
}
