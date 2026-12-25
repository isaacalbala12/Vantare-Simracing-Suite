// El proceso de storage y la goroutine que le entrega. DuckDB no se enlaza aquí.

package flows

import (
	"bufio"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"vantare/core/internal/guard"
)

const (
	maxCreateRetries  = 3
	exitStatusTimeout = 100 * time.Millisecond
)

type storageProcess struct {
	cmd            *exec.Cmd
	input, output  *os.File
	exited         chan struct{} // cerrado tras Wait
	exitErr        error
	closePipesOnce sync.Once
}

// spawnStorage nunca espera a ready.
func spawnStorage(executable, database, mode string) (*storageProcess, error) {
	inputRead, inputWrite, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	outputRead, outputWrite, err := os.Pipe()
	if err != nil {
		inputRead.Close()
		inputWrite.Close()
		return nil, err
	}
	cmd := exec.Command(executable, database)
	if mode != "" {
		cmd.Args = append(cmd.Args, mode)
	}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = inputRead, outputWrite, os.Stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x08000000} // CREATE_NO_WINDOW
	err = cmd.Start()
	inputRead.Close()
	outputWrite.Close()
	if err != nil {
		inputWrite.Close()
		outputRead.Close()
		return nil, err
	}
	p := &storageProcess{cmd: cmd, input: inputWrite, output: outputRead, exited: make(chan struct{})}
	guard.Go("espera de storage", func() {
		defer close(p.exited)
		p.exitErr = cmd.Wait()
	})
	return p, nil
}

func (p *storageProcess) pipe(progress *atomic.Uint64) storagePipe {
	kill := func() {
		log.Print("grabación: storage no contesta; se le releva")
		if err := p.cmd.Process.Kill(); err != nil && p.running() {
			log.Printf("cerrar storage: %v", err)
		}
	}
	return storagePipe{input: p.input, output: bufio.NewReader(p.output), progress: progress, kill: kill}
}

func (p *storageProcess) running() bool {
	return !waitDone(p.exited, 0)
}

func waitDone(done <-chan struct{}, wait time.Duration) bool {
	select {
	case <-done:
		return true
	default:
	}
	if wait <= 0 {
		return false
	}
	select {
	case <-done:
		return true
	case <-time.After(wait):
		return false
	}
}

// abort mata y recoge al hijo: desbloquea las lecturas y escrituras del pump.
func (p *storageProcess) abort() {
	if p.running() {
		if err := p.cmd.Process.Kill(); err != nil && p.running() {
			log.Printf("cerrar storage: %v", err)
		}
		<-p.exited
	}
}

// closePipes solo cuando ya nadie lee ni escribe.
func (p *storageProcess) closePipes() {
	p.closePipesOnce.Do(func() {
		p.input.Close()
		p.output.Close()
	})
}

// liveStorage es pumpStorage contra el proceso real.
type liveStorage struct {
	w     *SeriesWorker
	timer *time.Timer
}

// relaunchMode (#3004): solo se vuelve a crear una base nueva de la que no hay
// nada confirmado y cuyo nombre sigue libre. En la duda se reanuda, que tampoco
// inicializa.
func relaunchMode(confirmed uint64, database string) string {
	if confirmed == 0 {
		if _, err := os.Lstat(database); errors.Is(err, fs.ErrNotExist) {
			return "--create"
		}
	}
	return "--resume"
}

func (s *liveStorage) replace(pipe *storagePipe, confirmed uint64) error {
	w := s.w
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.cancelled() {
		return ErrInterrupted
	}
	// El hijo anterior aún podría tener la base abierta tras romper una tubería;
	// el nombre se mira con él ya parado.
	old := w.process
	old.abort()
	database := w.Database()
	return w.startReplacement(pipe, database, relaunchMode(confirmed, database))
}

// startReplacement publica juntos el proceso, su ruta y la tubería. Requiere mu.
func (w *SeriesWorker) startReplacement(pipe *storagePipe, database, mode string) error {
	next, err := spawnStorage(w.executable, database, mode)
	if err != nil {
		return err
	}
	w.process.closePipes()
	w.process = next
	if database != w.Database() {
		w.database.Store(&database)
	}
	*pipe = next.pipe(pipe.progress)
	pipe.readyLimit = resumeSilence
	return nil
}

func (s *liveStorage) probe() error {
	if !s.w.current().running() {
		return broken("storage salió en reposo", nil)
	}
	return nil
}

func (s *liveStorage) after(delay time.Duration) <-chan time.Time {
	if s.timer == nil {
		s.timer = time.NewTimer(delay)
	} else {
		s.timer.Reset(delay)
	}
	return s.timer.C
}

func (s *liveStorage) receive(chunks <-chan *SeriesChunk) (*SeriesChunk, bool) {
	select {
	case chunk, ok := <-chunks:
		return chunk, !ok
	case <-s.after(receivePoll):
		return nil, false
	}
}

func (s *liveStorage) wait(finish <-chan uint64, cancel <-chan struct{}, delay time.Duration) (uint64, waitResult) {
	select {
	case attempted := <-finish:
		return attempted, waitFinish
	case <-cancel:
		return 0, waitCancelled
	case <-s.after(delay):
		return 0, waitTimeout
	}
}

// SeriesWorker es un receptor, una goroutine de entrega y un proceso SQL. El
// dueño debe parar adquisición y hacer Flush antes de Close, y siempre acabar
// con Close o Abort.
type SeriesWorker struct {
	executable string
	database   atomic.Pointer[string]

	mu      sync.Mutex // protege process
	process *storageProcess

	finish     chan uint64
	cancel     chan struct{}
	cancelOnce sync.Once
	done       chan struct{} // cerrado al terminar la goroutine
	result     SeriesStorageState
	resultErr  error

	sessions  chan SessionEvent
	delivery  sessionDelivery
	watermark atomic.Uint64
	progress  atomic.Uint64
	health    storageHealth
}

// StartSeriesWorker crea una base nueva sin esperar a ready ni a SQL. losses es
// el de la suscripción de queue: con cada avance se anota por qué se perdió lo
// que falte (#2916).
func StartSeriesWorker(executable, database string, queue *ChunkQueue, losses *SeriesLosses) (*SeriesWorker, error) {
	process, err := spawnStorage(executable, database, "--create")
	if err != nil {
		return nil, err
	}
	w := &SeriesWorker{
		executable: executable, process: process,
		finish: make(chan uint64, 1), cancel: make(chan struct{}), done: make(chan struct{}),
		sessions: make(chan SessionEvent, sessionQueue),
	}
	w.database.Store(&database)
	pipe := process.pipe(&w.progress)
	guard.Go("grabación", func() { w.deliver(pipe, queue, losses) })
	return w, nil
}

func (w *SeriesWorker) deliver(pipe storagePipe, queue *ChunkQueue, losses *SeriesLosses) {
	defer close(w.done)
	// Sin goroutine, el productor tiene que ver el receptor desconectado.
	defer queue.Close()
	// Antes de cerrar done: Failed tiene que ver la entrega caída.
	defer guard.Catch("grabación", func() { w.resultErr = errors.New("storage: la entrega terminó con pánico") })
	sessions := &sessionPump{events: w.sessions, delivery: &w.delivery}
	p := &pump{
		chunks: queue.C, finish: w.finish, cancel: w.cancel, watermark: &w.watermark,
		sessions: sessions, health: &w.health, losses: losses, now: time.Now,
		firstData: func() { noteData(w.Database()) },
	}
	storage := &liveStorage{w: w}
	defer func() {
		if storage.timer != nil {
			storage.timer.Stop()
		}
	}()
	ready, err := pipe.state("ready")
	ready, err = w.retryCreation(&pipe, ready, err)
	if err = p.initialize(&pipe, storage, ready, err); err == nil {
		NoteNewRecording(w.Database())
		w.result, err = p.run(&pipe, storage, log.Writer())
	}
	w.resultErr = err
	sessions.warnLoss()
	if lost := losses.count(); lost > 0 {
		log.Printf("grabación: %d bloques perdidos", lost)
	}
}

// retryCreation: el nombre elegido ya existía (salida 3). Solo antes del primer
// ready, nunca tras consumir índices del productor.
func (w *SeriesWorker) retryCreation(pipe *storagePipe, ready SeriesStorageState, err error) (SeriesStorageState, error) {
	database := w.Database()
	for attempt := range maxCreateRetries {
		if !errors.Is(err, ErrBrokenPipe) {
			break
		}
		retried, spawnErr := w.recreate(pipe, database, attempt)
		if spawnErr != nil {
			return ready, spawnErr
		}
		if !retried {
			break
		}
		ready, err = pipe.state("ready")
	}
	return ready, err
}

// recreate relanza con un nombre nuevo si storage dijo que el suyo existía.
func (w *SeriesWorker) recreate(pipe *storagePipe, database string, attempt int) (bool, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.cancelled() {
		return false, ErrInterrupted
	}
	old := w.process
	waitDone(old.exited, exitStatusTimeout)
	if old.running() || old.cmd.ProcessState.ExitCode() != 3 {
		return false, nil
	}
	path := filepath.Join(filepath.Dir(database),
		fmt.Sprintf("series-%d-%d.duckdb", retryEpochNs(database)+uint64(attempt)+1, os.Getpid()))
	err := w.startReplacement(pipe, path, "--create")
	return err == nil, err
}

// retryEpochNs conserva la época del nombre ocupado, en nanosegundos: la hora
// de ahora puede ser anterior al arranque si Windows ha atrasado el reloj.
func retryEpochNs(database string) uint64 {
	var epoch uint64
	if _, err := fmt.Sscanf(filepath.Base(database), "series-%d-", &epoch); err != nil {
		return uint64(time.Now().UnixNano())
	}
	if epoch < 100_000_000_000_000 {
		epoch *= 1_000_000
	}
	return epoch
}

func (w *SeriesWorker) current() *storageProcess {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.process
}

func (w *SeriesWorker) cancelled() bool {
	select {
	case <-w.cancel:
		return true
	default:
		return false
	}
}

// TrySessionEvent nunca espera a storage ni a un hueco en la cola.
func (w *SeriesWorker) TrySessionEvent(event SessionEvent) bool {
	if !w.SessionEventsEnabled() {
		return false
	}
	select {
	case <-w.done:
	default:
		select {
		case w.sessions <- event:
			return true
		default:
		}
	}
	w.delivery.dropped.Add(1)
	return false
}

func (w *SeriesWorker) SessionEventsDropped() uint64 { return w.delivery.dropped.Load() }
func (w *SeriesWorker) SessionEventsEnabled() bool   { return !w.delivery.disabled.Load() }

// Database es el archivo de la grabación.
func (w *SeriesWorker) Database() string { return *w.database.Load() }

// Watermark: solo bloques con ACK; la cola volátil no cuenta como durable.
func (w *SeriesWorker) Watermark() uint64 { return w.watermark.Load() }

// Failed: la entrega terminó con error.
func (w *SeriesWorker) Failed() bool {
	select {
	case <-w.done:
		return w.resultErr != nil
	default:
		return false
	}
}

func (w *SeriesWorker) Relaunches() uint64 { return w.health.relaunches.Load() }
func (w *SeriesWorker) Down() bool         { return w.health.down.Load() }

// Interrupted: storage se ha caído alguna vez en esta grabación.
func (w *SeriesWorker) Interrupted() bool { return w.health.interrupted() }

// Abort cancela, mata a storage y espera a la goroutine. Lo confirmado por ACK
// sigue en la base (DuckDB lo conserva en su WAL). Se puede repetir.
func (w *SeriesWorker) Abort() {
	w.cancelOnce.Do(func() { close(w.cancel) })
	// Tras tomar mu, ningún reemplazo puede pasar la comprobación de cancel.
	process := w.current()
	process.abort()
	<-w.done
	process.closePipes()
}

// SeriesClose es cómo terminó Close y el último prefijo confirmado por ACK.
type SeriesClose struct {
	Closed    Closed
	Watermark uint64
}

// Close cierra por progreso (#2871) y suelta el proceso: onConfirmed corre en
// cuanto finished está en disco.
func (w *SeriesWorker) Close(attempted uint64, limits CloseLimits, onConfirmed func(SeriesStorageState)) SeriesClose {
	defer w.Abort()
	// La referencia se toma antes de pedir finish: el pump puede arrancar el
	// reemplazo en cuanto despierte.
	probe := liveClose{w}
	limit := newDeadline(limits, time.Now(), probe.progress())
	var closed Closed
	if limits.Stall <= 0 || limits.Cap <= 0 {
		closed = Closed{Kind: CloseUnconfirmed, Err: fmt.Errorf("plazo de cierre agotado: %w", os.ErrDeadlineExceeded)}
	} else {
		w.finish <- attempted
		closed = runClose(probe, time.Now, limit, onConfirmed)
	}
	return SeriesClose{Closed: closed, Watermark: w.Watermark()}
}

type liveClose struct{ w *SeriesWorker }

func (c liveClose) progress() uint64 {
	return c.w.progress.Load() + c.w.health.replacementStarts.Load()
}

func (c liveClose) confirmation(wait time.Duration) (SeriesStorageState, error, bool) {
	if !waitDone(c.w.done, wait) {
		return SeriesStorageState{}, nil, false
	}
	return c.w.result, c.w.resultErr, true
}

func (c liveClose) exit(wait time.Duration) (error, bool) {
	process := c.w.current()
	if !waitDone(process.exited, wait) {
		return nil, false
	}
	if process.exitErr != nil {
		return fmt.Errorf("storage terminó con error: %w", process.exitErr), true
	}
	return nil, true
}
