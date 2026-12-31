// Una grabación (una toma): abrir, alimentar y cerrar. Quién abre una por cada
// sesión del juego está en sessions.go.

package runtimeservice

import (
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"time"

	"vantare/core/internal/domain"
	"vantare/core/internal/flows"
	"vantare/core/internal/guard"
	"vantare/core/internal/ipc"
)

const seriesQueue = 32

// #2871: se espera a storage mientras avance, dentro de los 16 s que el
// supervisor da al Core (#2873).
var seriesCloseLimits = flows.ProductCloseLimits

// StorageHelperPath es el vantare-storage instalado junto al ejecutable.
func StorageHelperPath() (string, error) {
	image, err := os.Executable()
	if err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(image), "vantare-storage.exe"), nil
}

// SeriesRecording se usa desde la goroutine del bucle del núcleo: Check con
// cada foto nueva, CheckStorage sin ella y Finish al parar, siempre.
type SeriesRecording struct {
	// Series va en core.Series: muestrea solo si hay grabación.
	Series flows.Series

	worker       *flows.SeriesWorker
	queue        *flows.ChunkQueue
	tracker      flows.SessionTracker
	events       []flows.SessionEvent
	failed       bool
	status       *status
	pending      *pendingStatus
	beforeLoss   *string // la causa que había antes de la primera pérdida
	recordedLoss bool    // ya se publicó la primera pérdida
	requested    bool    // se pidió grabar (hay carpeta), arranque o no
	epoch        uint64
	stored       bool // storage ha confirmado al menos un bloque (#2953)
	hasLosses    bool
	opening      bool // abriéndose en segundo plano
	// backlog guarda las órdenes de sesión hasta que hay proceso.
	backlog []flows.SessionEvent
	// game es el juego de lo muestreado; gameNoted, la base que ya lo dice.
	game, gameNoted string
}

// StartSeriesRecording: directory "" no graba. Todo fallo de arranque degrada
// solo la grabación, nunca el núcleo.
func StartSeriesRecording(directory string, epoch uint64, helper func() (string, error)) *SeriesRecording {
	r := newTake(directory != "", seriesQueue)
	r.epoch = epoch
	if r.queue != nil {
		r.requested = true
		r.attach(openTake(takeRequest{directory: directory, epoch: epoch, helper: helper, queue: r.queue, losses: r.Series.Losses()}))
	}
	return r
}

// newTake deja la toma muestreando en su cola, todavía sin archivo ni proceso:
// lo que llegue mientras se abre espera ahí.
func newTake(record bool, capacity int) *SeriesRecording {
	r := &SeriesRecording{}
	if record {
		// Solo falla con una capacidad mala o ya suscrita.
		r.queue, _ = r.Series.Subscribe(capacity)
	}
	return r
}

// takeRequest es lo que hace falta para abrir sin tocar la toma, que sigue en
// manos del bucle.
type takeRequest struct {
	directory string
	epoch     uint64
	helper    func() (string, error)
	queue     *flows.ChunkQueue
	losses    *flows.SeriesLosses
	// keep son los archivos que se están cerrando: la poda no los toca.
	keep       []string
	owner      *statusOwner
	generation uint64
}

type openedTake struct {
	worker  *flows.SeriesWorker
	status  *status
	pending *pendingStatus
}

// openTake crea la grabación en disco y publica su estado. Toca disco y lanza
// un proceso: nunca desde el bucle una vez en marcha.
func openTake(q takeRequest) (out openedTake) {
	// ADR 0111 T2b: el supervisor relanza con los mismos argumentos, así que el
	// núcleo nunca usa un enlace, una unión o un archivo como carpeta.
	if info, err := os.Lstat(q.directory); err == nil && !isFolder(info) {
		log.Print("grabación de series desactivada: la carpeta no es una carpeta normal")
		q.queue.Close()
		return out
	}
	current := newStatus(q.directory, q.epoch, pruneReport{})
	worker, cause, err := q.start(&current)
	if err != nil {
		log.Printf("grabación de series desactivada: %v", err)
		q.queue.Close()
		current.State, current.Cause = "degraded", text(cause)
	} else {
		out.pending = spawnStatus()
	}
	// Desde aquí, el archivo de estado es de esta toma.
	q.owner.claim(q.generation)
	current.owner, current.generation = q.owner, q.generation
	current.Previous = readPreviousStatus(q.directory)
	// Lo que no entre ahora se reintenta: el estado anterior ya no es verdad.
	if !current.writeWithGate(nil) && q.owner != nil {
		if out.pending == nil {
			out.pending = spawnStatus()
		}
		out.pending.replace(current)
	}
	out.worker, out.status = worker, &current
	return out
}

// start devuelve, con el error, la causa que se publica.
func (q takeRequest) start(current *status) (*flows.SeriesWorker, string, error) {
	const badFolder = "directorio inválido"
	directory := q.directory
	if err := os.MkdirAll(directory, 0o777); err != nil {
		return nil, badFolder, err
	}
	cleanTemporary(directory)
	report, err := prune(directory, time.Now(), maxRecordings, maxBytes, q.keep...)
	if err != nil {
		log.Printf("poda de grabaciones: %v; el arranque continúa", err)
		current.State, current.Cause = "degraded", text("poda incompleta")
	} else {
		*current = newStatus(directory, q.epoch, report)
		if report.quotaUnmet {
			current.State, current.Cause = "degraded", text("cuota no alcanzada")
		}
	}
	executable, err := q.helper()
	if err != nil {
		return nil, "helper ausente", err
	}
	if err := validateVolume(directory); err != nil {
		return nil, "volumen sin enlaces duros (NTFS/ReFS)", err
	}
	path := filepath.Join(directory, fmt.Sprintf("series-%d-%d.duckdb", q.epoch, os.Getpid()))
	for taken64 := uint64(0); ; {
		taken := false
		for _, candidate := range []string{path, wal(path)} {
			switch _, err := os.Stat(candidate); {
			case err == nil:
				taken = true
			case !errors.Is(err, fs.ErrNotExist):
				return nil, badFolder, err
			}
		}
		if !taken {
			break
		}
		// Nombre ocupado: la misma época en nanosegundos, nunca otra hora.
		taken64++
		path = filepath.Join(directory, fmt.Sprintf("series-%d-%d.duckdb", q.epoch*1_000_000+taken64, os.Getpid()))
	}
	worker, err := flows.StartSeriesWorker(executable, path, q.queue, q.losses)
	if err != nil {
		return nil, "helper ausente", err
	}
	current.File = text(filepath.Base(path))
	return worker, "", nil
}

// attach entrega a la toma lo abierto y lo que pasó mientras se abría.
func (r *SeriesRecording) attach(o openedTake) {
	r.worker, r.status, r.pending = o.worker, o.status, o.pending
	r.failed = o.worker == nil
	if r.worker != nil {
		for _, event := range r.backlog {
			r.worker.TrySessionEvent(event)
		}
	}
	r.backlog, r.opening = nil, false
}

func wallMs() uint64 { return millis(time.Now()) }

// Check corre con cada foto nueva.
func (r *SeriesRecording) Check(snapshot *domain.Snapshot) {
	r.CheckStorage()
	if r.game == "" && snapshot.State.PlayerCar() != nil {
		r.game = snapshot.Origin.Source.Simulator
	}
	if r.failed || r.worker == nil && !r.opening || r.worker != nil && !r.worker.SessionEventsEnabled() {
		return
	}
	r.events = r.tracker.Observe(r.events[:0], snapshot, wallMs())
	for _, event := range r.events {
		switch {
		case r.worker != nil:
			r.worker.TrySessionEvent(event)
		case len(r.backlog) < 64:
			r.backlog = append(r.backlog, event)
		}
	}
}

// CheckStorage corre en cada vuelta del bucle, también sin juego (#2916). Solo
// mira banderas; escribir es cosa del hilo de estado.
func (r *SeriesRecording) CheckStorage() {
	if r.failed {
		return
	}
	if database, game := r.unnoted(); database != "" {
		guard.Go("juego de la grabación", func() { flows.NoteRecordingGame(database, game) })
	}
	publication, subscribed := r.Series.Status()
	r.hasLosses = r.hasLosses || (subscribed && publication.Dropped > 0)
	if r.worker == nil {
		return
	}
	failed := r.worker.Failed() || (subscribed && publication.Disconnected)
	// Se lee después del fallo: si ya falló, el número es definitivo.
	r.stored = r.stored || r.worker.Watermark() > 0
	if !failed && (!r.hasLosses || r.recordedLoss) {
		return
	}
	r.updateStorageStatus(failed, r.hasLosses, r.worker.Database())
}

// updateStorageStatus: la primera pérdida deja la grabación degradada sin causa
// hasta el cierre, salvo que se agoten los intentos de recuperar storage.
func (r *SeriesRecording) updateStorageStatus(failed, lost bool, file string) {
	if failed {
		log.Print("grabación de series terminada: writer desconectado")
		r.failed = true
	}
	if r.status == nil {
		return
	}
	switch {
	case failed:
		r.status.State, r.status.Cause = "degraded", text(writerDown)
	case lost && !r.recordedLoss:
		r.recordedLoss, r.beforeLoss = true, r.status.Cause
		r.status.State, r.status.Cause = "degraded", nil
	default:
		return
	}
	r.status.File = text(filepath.Base(file))
	if r.pending != nil {
		r.pending.replace(*r.status)
	}
}

// RecordingEvent es el aviso para los overlays que viaja con cada foto
// (#2932, #2953); nil sin aviso.
func (r *SeriesRecording) RecordingEvent() *ipc.RecordingEvent {
	if !r.requested {
		return nil
	}
	return recordingNotice(r.epoch, r.failed, r.stored, r.hasLosses)
}

// recordingNotice: degradada desde la primera pérdida; un fallo definitivo es
// parada si hay algo guardado y «no empezó» si no. Solo empeora.
func recordingNotice(startedAtMs uint64, failed, stored, lost bool) *ipc.RecordingEvent {
	state := ipc.RecordingEventStateDegraded
	switch {
	case failed && stored:
		state = ipc.RecordingEventStateStopped
	case failed:
		state = ipc.RecordingEventStateNotStarted
	case !lost:
		return nil
	}
	return &ipc.RecordingEvent{StartedAtMs: startedAtMs, State: state}
}

// Finish para la grabación. El bucle ya no llama al adaptador.
func (r *SeriesRecording) Finish() {
	r.finishWith(func(attempted uint64, onConfirmed func(flows.SeriesStorageState)) flows.SeriesClose {
		return r.worker.Close(attempted, seriesCloseLimits, onConfirmed)
	})
}

// unnoted devuelve, una vez, la base que aún no dice su juego. La primera toma
// de un juego lento puede abrirse tarde y el relevo de storage cambia de base.
func (r *SeriesRecording) unnoted() (database, game string) {
	if r.worker == nil || r.game == "" || r.worker.Database() == r.gameNoted {
		return "", ""
	}
	r.gameNoted = r.worker.Database()
	return r.gameNoted, r.game
}

type closer func(attempted uint64, onConfirmed func(flows.SeriesStorageState)) flows.SeriesClose

func (r *SeriesRecording) finishWith(close closer) {
	// Aquí se escribe esperando: puede ser lo último antes de salir, y una toma
	// cerrada recién abierta aún no ha pasado por CheckStorage.
	if database, game := r.unnoted(); database != "" {
		flows.NoteRecordingGame(database, game)
	}
	r.CheckStorage()
	if !r.failed && r.worker != nil && r.worker.SessionEventsEnabled() {
		for _, event := range r.tracker.Finish(r.events[:0], wallMs()) {
			r.worker.TrySessionEvent(event)
		}
	}
	r.Series.Flush()
	// El aviso de pérdida es de la grabación en curso: el estado final recupera
	// la causa que había. Solo un fallo del cierre la cambia.
	if !r.failed && r.recordedLoss && r.status != nil {
		r.recordedLoss, r.status.Cause = false, r.beforeLoss
	}
	var g *gate
	if r.pending != nil {
		g = r.pending.finish()
		r.pending = nil
	}
	written := false
	if worker := r.worker; worker != nil {
		publication, _ := r.Series.Status()
		if r.status != nil {
			r.status.Attempted = decimal(publication.Attempted)
			r.status.DurableWatermark = decimal(worker.Watermark())
		}
		file := func() string { return filepath.Base(worker.Database()) }
		if r.failed {
			worker.Abort()
		} else {
			written = closeAndPublish(r.status, g, file, func(onConfirmed func(flows.SeriesStorageState)) flows.SeriesClose {
				return close(publication.Attempted, onConfirmed)
			})
		}
		if r.status != nil {
			r.status.File = text(file())
		}
		// Sin un solo bloque publicado no hay nada que ver: no se guarda. La nota
		// asegura además que la base es la que creó este proceso.
		if !r.failed && publication.Attempted == 0 && flows.NotedEmpty(worker.Database()) {
			if err := remove(candidate{path: worker.Database()}); err != nil && !errors.Is(err, fs.ErrNotExist) {
				log.Printf("retirar grabación vacía: %v", err)
			}
		}
		r.worker = nil
	}
	if !written && r.status != nil {
		r.status.State = "stopped"
		if !r.status.writeWithGate(g) {
			retryStatus(*r.status, g)
		}
	}
}

// closeAndPublish cierra con close, que avisa en cuanto finished está en disco.
// true: el estado de la grabación terminada ya está escrito.
func closeAndPublish(s *status, g *gate, file func() string, close func(func(flows.SeriesStorageState)) flows.SeriesClose) bool {
	written := false
	result := close(func(state flows.SeriesStorageState) {
		// Se publica antes de esperar el cierre de la base, por si el cierre
		// de la app mata al Core.
		if s != nil {
			s.confirmed(state)
			s.File, s.State = text(file()), "stopped"
			written = s.writeWithGate(g)
		}
	})
	switch result.Closed.Kind {
	case flows.CloseConfirmedUnclosed:
		log.Printf("cierre de grabación de series: datos confirmados; %v", result.Closed.Err)
	case flows.CloseUnconfirmed:
		log.Printf("cierre de grabación de series: %v", result.Closed.Err)
	}
	if s != nil {
		s.settle(result)
	}
	return written
}

func (s *status) confirmed(state flows.SeriesStorageState) {
	s.DurableWatermark, s.Attempted = decimal(state.Watermark), decimal(state.Attempted)
}

// settle (#2871): lo confirmado nunca pasa a error. Sin confirmar, el estado
// dice el último bloque con ACK y por qué.
func (s *status) settle(result flows.SeriesClose) {
	if result.Closed.Kind != flows.CloseUnconfirmed {
		return
	}
	s.DurableWatermark = decimal(result.Watermark)
	cause := writerDown
	if errors.Is(result.Closed.Err, os.ErrDeadlineExceeded) {
		cause = "finish vencido"
	}
	s.Cause = text(cause)
}
