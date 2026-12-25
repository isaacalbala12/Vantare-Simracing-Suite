// recording-status.json: publicación atómica y el hilo que la reintenta.

package runtimeservice

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"vantare/core/internal/guard"
	shared "vantare/core/internal/ipc/files"
	"vantare/core/internal/jsonx"
)

const (
	statusSchema = "vantare.recording-status.v1"
	statusFile   = "recording-status.json"
	writerDown   = "writer caído"
)

type limits struct {
	MaxRecordings uint64 `json:"maxRecordings"`
	MaxBytes      uint64 `json:"maxBytes"`
}

type previousRecording struct {
	StartedAtMs uint64 `json:"startedAtMs"`
	Cause       string `json:"cause"`
}

// Se sustituyen en las pruebas: un volumen sin enlaces y un disco que no
// confirma no se pueden fabricar.
var (
	syncFile = (*os.File).Sync
	linkFile = os.Link
)

// status es el documento; el orden de los campos es el del archivo.
type status struct {
	Schema           string             `json:"schema"`
	State            string             `json:"state"`
	File             *string            `json:"file"`
	StartedAtMs      uint64             `json:"startedAtMs"`
	Cause            *string            `json:"cause"`
	DurableWatermark *string            `json:"durableWatermark"`
	Attempted        *string            `json:"attempted"`
	Previous         *previousRecording `json:"previous,omitempty"`
	Limits           limits             `json:"limits"`
	Counts           counts             `json:"counts"`
	LastPrune        pruneReport        `json:"lastPrune"`
	directory        string
	// owner y generation: con varias tomas solo escribe la más nueva.
	owner      *statusOwner
	generation uint64
}

// statusOwner reparte recording-status.json entre la toma que se cierra y la
// que se abre.
type statusOwner struct {
	mu     sync.Mutex
	latest uint64
}

func (o *statusOwner) claim(generation uint64) {
	if o == nil {
		return
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	o.latest = max(o.latest, generation)
}

// superseded dice si otra toma más nueva ya escribe el archivo. Con mu tomado.
func (s *status) superseded() bool { return s.owner != nil && s.generation < s.owner.latest }

func text(s string) *string { return &s }

func decimal(n uint64) *string { return text(strconv.FormatUint(n, 10)) }

func newStatus(directory string, epoch uint64, report pruneReport) status {
	if report.Items == nil {
		report.Items = []pruneItem{}
	}
	return status{
		Schema: statusSchema, State: "recording", StartedAtMs: epoch,
		Limits: limits{maxRecordings, maxBytes}, Counts: report.counts, LastPrune: report,
		directory: directory,
	}
}

func createTemporary(directory, prefix string) (*os.File, error) {
	for {
		path := filepath.Join(directory, fmt.Sprintf("%s.%d-%d.tmp", prefix, os.Getpid(), time.Now().UnixNano()))
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o666)
		if !errors.Is(err, fs.ErrExist) {
			return f, err
		}
	}
}

func cleanTemporary(directory string) {
	entries, err := os.ReadDir(directory)
	if err != nil {
		log.Printf("barrer temporales de grabación: %v", err)
		return
	}
	for _, entry := range entries {
		if !entry.Type().IsRegular() {
			continue
		}
		name := entry.Name()
		rest, ok := strings.CutPrefix(name, "recording-status.")
		if ok {
			rest, ok = strings.CutSuffix(rest, ".tmp")
		} else if rest, ok = strings.CutPrefix(name, "recording-volume."); ok {
			var tmp bool
			if rest, tmp = strings.CutSuffix(rest, ".tmp"); !tmp {
				rest, ok = strings.CutSuffix(rest, ".link")
			}
		}
		if !ok || !numericPair(rest) {
			continue
		}
		if info, err := entry.Info(); err == nil && time.Since(info.ModTime()) > 10*time.Minute {
			if err := deleteExclusive(filepath.Join(directory, name)); err != nil {
				log.Printf("limpiar temporal de grabación: %v", err)
			}
		}
	}
}

// replaceFile reintenta: un lector sin FILE_SHARE_DELETE bloquea un instante.
func replaceFile(source, target string) (err error) {
	for attempt := 0; ; attempt++ {
		err = rename(source, target)
		var errno syscall.Errno
		if err == nil || attempt == 2 || !errors.As(err, &errno) || (errno != 5 && errno != 32 && errno != 33) {
			return err
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// rename sustituye como std::fs::rename de Rust: con semántica POSIX, que
// admite un destino abierto con FILE_SHARE_DELETE; MoveFileEx lo rechaza.
func rename(source, target string) error {
	from, err := windows.UTF16PtrFromString(source)
	if err != nil {
		return err
	}
	to, err := windows.UTF16FromString(target)
	if err != nil {
		return err
	}
	handle, err := windows.CreateFile(from, windows.DELETE|windows.SYNCHRONIZE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil,
		windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(handle)
	// FILE_RENAME_INFORMATION: cabecera y nombre a continuación.
	type header struct {
		flags  uint32
		root   windows.Handle
		length uint32
		name   [1]uint16
	}
	length := (len(to) - 1) * 2
	buffer := make([]byte, int(unsafe.Offsetof(header{}.name))+length+2)
	info := (*header)(unsafe.Pointer(&buffer[0]))
	info.flags = windows.FILE_RENAME_REPLACE_IF_EXISTS | windows.FILE_RENAME_POSIX_SEMANTICS
	info.length = uint32(length)
	copy(unsafe.Slice(&info.name[0], len(to)), to)
	err = windows.SetFileInformationByHandle(handle, windows.FileRenameInfoEx, &buffer[0], uint32(len(buffer)))
	if errors.Is(err, windows.ERROR_INVALID_PARAMETER) || errors.Is(err, windows.ERROR_INVALID_FUNCTION) || errors.Is(err, windows.ERROR_NOT_SUPPORTED) {
		return os.Rename(source, target) // sistema de archivos sin semántica POSIX
	}
	return err
}

// validateVolume: storage publica con hard links (NTFS/ReFS).
func validateVolume(directory string) error {
	f, err := createTemporary(directory, "recording-volume")
	if err != nil {
		return err
	}
	source := f.Name()
	f.Close()
	target := strings.TrimSuffix(source, ".tmp") + ".link"
	err = linkFile(source, target)
	paths := []string{source}
	if err == nil {
		paths = []string{target, source}
	}
	for _, path := range paths {
		if e := os.Remove(path); e != nil && !errors.Is(e, fs.ErrNotExist) {
			log.Printf("limpiar prueba de volumen: %v", e)
		}
	}
	return err
}

// readPreviousStatus solo cuenta el estado propio de la última grabación.
func readPreviousStatus(directory string) *previousRecording {
	const limit = 64 << 10
	path := filepath.Join(directory, statusFile)
	if info, err := os.Lstat(path); err != nil || !info.Mode().IsRegular() {
		return nil
	}
	f, err := shared.OpenShared(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || len(b) > limit {
		return nil
	}
	m := jsonObject(b)
	started, ok := m["startedAtMs"].(uint64)
	if m["schema"] != statusSchema || m["state"] != "stopped" || m["cause"] != writerDown || !ok || started >= 1<<53 {
		return nil
	}
	return &previousRecording{StartedAtMs: started, Cause: "writerDown"}
}

// gate impide que una degradación atrasada pise un stopped ya escrito.
type gate struct {
	mu        sync.Mutex
	cancelled bool
}

func (s *status) write() { s.writeWithGate(nil) }

// writeWithGate devuelve false si en disco sigue el estado anterior.
func (s *status) writeWithGate(g *gate) bool {
	err := s.persist(g)
	if err != nil {
		log.Printf("escribir estado de grabación: %v", err)
	}
	return err == nil
}

// persist prepara el temporal sin la guarda; solo el rename la comparte, así que
// un hilo lento no retiene al cierre. Solo un stopped que ya está en disco
// cancela lo pendiente (#2916).
func (s *status) persist(g *gate) error {
	if s.owner != nil {
		s.owner.mu.Lock()
		old := s.superseded()
		s.owner.mu.Unlock()
		// Antes de tocar el disco: con la carpeta perdida no se reintenta siempre.
		if old {
			return nil
		}
	}
	b, err := jsonx.Marshal(s)
	if err != nil {
		return err
	}
	f, err := createTemporary(s.directory, "recording-status")
	if err != nil {
		return err
	}
	temporary := f.Name()
	defer func() {
		if err := os.Remove(temporary); err != nil && !errors.Is(err, fs.ErrNotExist) {
			log.Printf("limpiar temporal de estado: %v", err)
		}
	}()
	_, err = f.Write(b)
	if err == nil {
		err = syncFile(f)
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	stopped := s.State == "stopped"
	if g != nil {
		g.mu.Lock()
		defer g.mu.Unlock()
		if !stopped && g.cancelled {
			return nil
		}
	}
	if s.owner != nil {
		s.owner.mu.Lock()
		defer s.owner.mu.Unlock()
		if s.superseded() {
			return nil
		}
	}
	if err := replaceFile(temporary, filepath.Join(s.directory, statusFile)); err != nil {
		return err
	}
	if stopped && g != nil {
		g.cancelled = true
	}
	return nil
}

// Espera entre dos intentos cuando el disco no deja escribir.
const (
	statusRetry    = 500 * time.Millisecond
	statusRetryMax = 30 * time.Second
)

// retryStatus insiste con un «stopped» que no entró: con el núcleo vivo, el
// estado anterior diría para siempre que se sigue grabando. Para cuando entra o
// cuando una toma más nueva es dueña del archivo. Nadie lo espera: al apagar
// solo cuentan los intentos ya hechos.
func retryStatus(s status, g *gate) {
	guard.Go("reintento del estado de grabación", func() {
		for wait := statusRetry; ; wait = min(2*wait, statusRetryMax) {
			time.Sleep(wait)
			if s.persist(g) == nil {
				return
			}
		}
	})
}

const (
	phaseOpen      int32 = iota
	phaseFinishing       // no llegan más estados; lo pendiente se sigue intentando
)

// publishLatest: la última escritura gana y ninguna se tira (#2916). wait
// aguarda un cambio; con true hay un intento pendiente.
func publishLatest(latest *atomic.Pointer[status], phase *atomic.Int32, write func(*status) error, wait func(retry bool)) {
	var owed *status
	reported := false
	for {
		// La fase se lee antes de recoger: lo entregado antes de cerrar se ve.
		now := phase.Load()
		if s := latest.Swap(nil); s != nil {
			owed = s
		}
		if owed != nil {
			if err := write(owed); err == nil {
				owed, reported = nil, false
			} else if !reported {
				// Una vez por racha: un disco lleno no llena el registro.
				log.Printf("escribir estado de grabación: %v; se reintenta", err)
				reported = true
			}
		}
		if now == phaseFinishing && owed == nil {
			return
		}
		if latest.Load() == nil && phase.Load() == now {
			wait(owed != nil)
		}
	}
}

type pendingStatus struct {
	latest atomic.Pointer[status]
	phase  atomic.Int32
	gate   gate
	wake   chan struct{}
	done   chan struct{}
}

// spawnStatus nace con la grabación: degradar después no depende de crear nada.
func spawnStatus() *pendingStatus { return spawnStatusWith((*status).persist) }

func spawnStatusWith(write func(*status, *gate) error) *pendingStatus {
	p := &pendingStatus{wake: make(chan struct{}, 1), done: make(chan struct{})}
	guard.Go("estado de grabación", func() {
		defer close(p.done)
		publishLatest(&p.latest, &p.phase,
			func(s *status) error { return write(s, &p.gate) },
			func(retry bool) {
				if !retry {
					<-p.wake
					return
				}
				select {
				case <-p.wake:
				case <-time.After(statusRetry):
				}
			})
	})
	return p
}

func (p *pendingStatus) signal() {
	select {
	case p.wake <- struct{}{}:
	default:
	}
}

// replace entrega el estado y vuelve.
func (p *pendingStatus) replace(s status) {
	p.latest.Store(&s)
	p.signal()
}

// finish espera 100 ms: vencido, el hilo sigue intentándolo solo. Devuelve la
// guarda que necesita el stopped.
func (p *pendingStatus) finish() *gate {
	p.phase.Store(phaseFinishing)
	p.signal()
	select {
	case <-p.done:
	case <-time.After(100 * time.Millisecond):
		log.Print("hilo de estado de grabación sigue escribiendo; el cierre no lo espera")
	}
	return &p.gate
}
