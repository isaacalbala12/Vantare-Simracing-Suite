package rights

import (
	"slices"
	"sync"
	"time"

	"vantare/core/internal/guard"
	"vantare/core/internal/services"
)

// persistLag es lo más que la marca de reloj guardada puede ir por detrás de lo
// que se publica: pasado ese plazo sin llegar a disco, se deniega.
const persistLag = 15 * time.Second

type writeJob struct {
	run   func() error
	mark  bool          // marca periódica: la sustituye la siguiente
	since time.Duration // tick de la marca más antigua que aún no está en disco
	done  chan error
}

// attempt es run con el pánico convertido en fallo de almacén: la orden que
// espera se entera y la marca deniega.
func (j *writeJob) attempt() (err error) {
	err = services.ErrStorage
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
	oldest := w.running
	if oldest == nil || !oldest.mark {
		oldest = w.queue[slices.IndexFunc(w.queue, func(j *writeJob) bool { return j.mark })]
	}
	if w.failed == nil && tick-oldest.since > persistLag {
		return services.ErrStorage
	}
	return w.failed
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
		// El fallo de una orden lo recibe la orden; lo que se arrastra es el de la marca.
		if job.mark {
			w.failed = err
		} else if err == nil {
			w.failed = nil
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
