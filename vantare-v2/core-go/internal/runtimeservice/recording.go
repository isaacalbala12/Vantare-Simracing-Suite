// Propietario de una grabación por arranque, fuera del camino de adquisición.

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
	sampled      bool // ya se anotó que la base tiene muestras
}

// StartSeriesRecording: directory "" no graba. Todo fallo de arranque degrada
// solo la grabación, nunca el núcleo.
func StartSeriesRecording(directory string, epoch uint64, helper func() (string, error)) *SeriesRecording {
	r := &SeriesRecording{epoch: epoch}
	if directory == "" {
		return r
	}
	r.requested = true
	// ADR 0111 T2b: el supervisor relanza con los mismos argumentos, así que el
	// núcleo nunca usa un enlace, una unión o un archivo como carpeta.
	if info, err := os.Lstat(directory); err == nil && !isFolder(info) {
		log.Print("grabación de series desactivada: la carpeta no es una carpeta normal")
		r.failed = true
		return r
	}
	previous := readPreviousStatus(directory)
	current := newStatus(directory, epoch, pruneReport{})
	cause, err := r.start(&current, directory, epoch, helper)
	if err != nil {
		log.Printf("grabación de series desactivada: %v", err)
		r.failed = true
		current.State, current.Cause = "degraded", text(cause)
	}
	current.Previous = previous
	current.write()
	r.status = &current
	return r
}

// start devuelve, con el error, la causa que se publica.
func (r *SeriesRecording) start(current *status, directory string, epoch uint64, helper func() (string, error)) (string, error) {
	const badFolder = "directorio inválido"
	if err := os.MkdirAll(directory, 0o777); err != nil {
		return badFolder, err
	}
	cleanTemporary(directory)
	report, err := prune(directory, time.Now(), maxRecordings, maxBytes)
	if err != nil {
		log.Printf("poda de grabaciones: %v; el arranque continúa", err)
		current.State, current.Cause = "degraded", text("poda incompleta")
	} else {
		*current = newStatus(directory, epoch, report)
		if report.quotaUnmet {
			current.State, current.Cause = "degraded", text("cuota no alcanzada")
		}
	}
	executable, err := helper()
	if err != nil {
		return "helper ausente", err
	}
	if err := validateVolume(directory); err != nil {
		return "volumen sin enlaces duros (NTFS/ReFS)", err
	}
	path := filepath.Join(directory, fmt.Sprintf("series-%d-%d.duckdb", epoch, os.Getpid()))
	for {
		taken := false
		for _, candidate := range []string{path, wal(path)} {
			switch _, err := os.Stat(candidate); {
			case err == nil:
				taken = true
			case !errors.Is(err, fs.ErrNotExist):
				return badFolder, err
			}
		}
		if !taken {
			break
		}
		path = filepath.Join(directory, fmt.Sprintf("series-%d-%d.duckdb", time.Now().UnixNano(), os.Getpid()))
	}
	mark(path, flows.RecordingEmpty)
	queue, err := r.Series.Subscribe(seriesQueue)
	if err != nil {
		return writerDown, err
	}
	worker, err := flows.StartSeriesWorker(executable, path, queue, r.Series.Losses())
	if err != nil {
		queue.Close()
		return "helper ausente", err
	}
	r.worker, r.queue, r.pending = worker, queue, spawnStatus()
	current.File = text(filepath.Base(path))
	return "", nil
}

func wallMs() uint64 { return millis(time.Now()) }

// Check corre con cada foto nueva.
func (r *SeriesRecording) Check(snapshot *domain.Snapshot) {
	r.CheckStorage()
	if !r.failed && r.worker != nil && r.worker.SessionEventsEnabled() {
		r.events = r.tracker.Observe(r.events[:0], snapshot, wallMs())
		for _, event := range r.events {
			r.worker.TrySessionEvent(event)
		}
	}
}

// CheckStorage corre en cada vuelta del bucle, también sin juego (#2916). Solo
// mira banderas; escribir es cosa del hilo de estado.
func (r *SeriesRecording) CheckStorage() {
	if r.failed {
		return
	}
	publication, subscribed := r.Series.Status()
	r.hasLosses = r.hasLosses || (subscribed && publication.Dropped > 0)
	if r.worker == nil {
		return
	}
	r.noteSamples(publication)
	failed := r.worker.Failed() || (subscribed && publication.Disconnected)
	// Se lee después del fallo: si ya falló, el número es definitivo.
	r.stored = r.stored || r.worker.Watermark() > 0
	if !failed && (!r.hasLosses || r.recordedLoss) {
		return
	}
	r.updateStorageStatus(failed, r.hasLosses, r.worker.Database())
}

// noteSamples escribe una sola vez, al primer bloque publicado.
func (r *SeriesRecording) noteSamples(publication flows.PublicationStatus) {
	if !r.sampled && publication.Attempted > 0 {
		r.sampled = true
		mark(r.worker.Database(), flows.RecordingHasData)
	}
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

type closer func(attempted uint64, onConfirmed func(flows.SeriesStorageState)) flows.SeriesClose

func (r *SeriesRecording) finishWith(close closer) {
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
		r.noteSamples(publication)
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
		// Sin un solo bloque no hay nada que ver: no se guarda.
		if !r.failed && publication.Attempted == 0 {
			if err := remove(candidate{path: worker.Database()}); err != nil && !errors.Is(err, fs.ErrNotExist) {
				log.Printf("retirar grabación vacía: %v", err)
			}
		}
		r.worker = nil
	}
	if !written && r.status != nil {
		r.status.State = "stopped"
		r.status.writeWithGate(g)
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
