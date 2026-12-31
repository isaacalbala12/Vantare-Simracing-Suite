package analysis

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"vantare/core/internal/flows"
	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/hubhost/strict"
	"vantare/core/internal/ipc/files"
	"vantare/core/internal/services"
)

const (
	frameLimit = 1 << 20 // hubhost.Limit
	jobTimeout = 40 * time.Second
	// Abrir una carrera de 24 h lee decenas de miles de bloques. Cada petición
	// al ayudante conserva su plazo y analysis.cancel corta.
	longTimeout   = 5 * time.Minute
	storageHelper = "vantare-storage.exe"
)

// Row es una grabación del catálogo. Las rutas no cruzan el puente.
type Row struct {
	ID          string `json:"id"`
	StartedAtMs uint64 `json:"startedAtMs"`
	SizeBytes   uint64 `json:"sizeBytes"`
	Recording   bool   `json:"recording"`
	// Game es "lmu" o "acc"; las grabaciones que no lo anotaron no lo llevan.
	Game string `json:"game,omitempty" strict:"default"`
}

type statusReply struct {
	Status *RecordingStatus `json:"status" strict:"required"`
}

type catalogReply struct {
	Recordings []Row  `json:"recordings"`
	Max        uint16 `json:"max"`
}

type cancelReply struct {
	Cancelled bool `json:"cancelled"`
}

// Module atiende analysis.*.
type Module struct {
	root, helper string
	// paths y created son del último catálogo, por token.
	paths   map[string]string
	created map[string]int64
	worker  *worker
	pending *job
	// session es el token abierto y sessionStop corta su lector.
	session     string
	sessionStop context.CancelFunc
	cancelled   bool
	alive       func(string) bool
}

// New crea el módulo sobre la carpeta de grabaciones.
func New(recordings string) *Module {
	return &Module{root: recordings, paths: map[string]string{}, created: map[string]int64{}, alive: coreAlive}
}

func (*Module) Methods() []string {
	return []string{"analysis.status", "analysis.catalog", "analysis.inspect", "analysis.open",
		"analysis.compare", "analysis.close", "analysis.cancel"}
}
func (*Module) Topics() []string { return nil }

func allowed(h module.Host) bool {
	s := h.Status()
	return s.Access.Verified && !s.Access.Blocked && s.Access.Analysis && s.Rights == module.Connected
}

// bounded cambia por un error lo que no cabe en un mensaje; nunca se recorta.
func bounded(id uint32, method string, payload any) (any, error) {
	message, err := module.Response(id, method, payload)
	if err != nil {
		return nil, err
	}
	if len(message) >= frameLimit {
		return nil, errTooLarge
	}
	return payload, nil
}

// Request implementa [module.Module].
func (m *Module) Request(h module.Host, id uint32, method string, params json.RawMessage) (any, error) {
	var byID struct {
		ID string `json:"id"`
	}
	var bySession struct {
		Session string `json:"session"`
	}
	var compare struct {
		Session string `json:"session"`
		A       uint32 `json:"a"`
		B       uint32 `json:"b"`
	}
	var target any = &struct{}{}
	switch method {
	case "analysis.inspect", "analysis.open":
		target = &byID
	case "analysis.close":
		target = &bySession
	case "analysis.compare":
		target = &compare
	}
	if err := module.Decode(params, target, "method"); err != nil {
		return nil, err
	}
	now := h.Now()
	if !allowed(h) {
		if err := m.poll(h, now, false, false); err != nil {
			return nil, err
		}
		return nil, module.ErrDenied
	}
	// Con un cierre pendiente no se empieza nada; lo abierto sigue ahí.
	if h.Closing() {
		return nil, module.ErrDenied
	}
	next := &job{id: id, method: method, kind: strings.TrimPrefix(method, "analysis."), token: compare.Session, a: compare.A, b: compare.B}
	switch method {
	case "analysis.status":
		return bounded(id, method, statusReply{readStatus(m.root, m.paths, m.alive)})
	case "analysis.catalog":
		rows, err := m.catalog()
		if err != nil {
			return nil, err
		}
		return bounded(id, method, catalogReply{rows, catalogMax})
	case "analysis.cancel":
		cancelled := m.cancel()
		if err := m.poll(h, now, true, false); err != nil {
			return nil, err
		}
		return cancelReply{cancelled}, nil
	case "analysis.inspect", "analysis.open":
		next.token = byID.ID
	case "analysis.close":
		next.token = bySession.Session
	}
	if !strict.LowerHex(next.token, 64) {
		return nil, failure(Missing)
	}
	if err := m.start(next, now); err != nil {
		return nil, err
	}
	return nil, module.ErrLater
}

// Tick entrega la respuesta del trabajo en curso.
func (m *Module) Tick(h module.Host) error { return m.poll(h, h.Now(), allowed(h), h.Closing()) }

// Closing contesta lo pendiente antes de cerrar.
func (m *Module) Closing(h module.Host) error { return m.poll(h, h.Now(), true, true) }

// Close cancela y suelta el trabajador.
func (m *Module) Close() error {
	m.clear()
	if m.worker != nil {
		m.worker.close()
		m.worker = nil
	}
	return nil
}

func (m *Module) clear() {
	clear(m.paths)
	clear(m.created)
	m.cancel()
	m.endSession()
	if m.worker != nil {
		m.worker.forget()
	}
}

func (m *Module) endSession() {
	if m.sessionStop != nil {
		m.sessionStop()
		m.sessionStop = nil
	}
	m.session = ""
}

// recordingFile es la grabación en curso: no se abre ni se inspecciona.
func (m *Module) recordingFile() string {
	var v map[string]any
	if json.Unmarshal(statusFile(m.root, 16*1024), &v) != nil {
		return ""
	}
	state, _ := v["state"].(string)
	file, _ := v["file"].(string)
	cause, _ := v["cause"].(string)
	if file != "" && expectsWriter(state, cause) && m.alive(file) {
		return file
	}
	return ""
}

// closingWindow es lo que puede llevar sin escribirse una base que el núcleo
// está cerrando: su cierre tiene 15 s.
const closingWindow = time.Minute

// finishing dice si, de estar ocupada, la grabación es de un núcleo en marcha
// que la acaba de escribir: la está terminando de guardar, no es otro programa.
func (m *Module) finishing(path string) bool {
	name := filepath.Base(path)
	if !databaseName(name) || !m.alive(name) {
		return false
	}
	for _, file := range []string{path, path + ".wal"} {
		if stamp, err := stampOf(file); err == nil && time.Since(time.Unix(0, stamp.modified)) < closingWindow {
			return true
		}
	}
	return false
}

func (m *Module) catalog() ([]Row, error) {
	if m.pending != nil {
		return nil, module.ErrBusy
	}
	clear(m.paths)
	clear(m.created)
	paths, err := Recordings(m.root)
	if err != nil {
		return nil, catalogError(err)
	}
	now := uint64(time.Now().UnixMilli())
	recording := m.recordingFile()
	rows := make([]Row, 0, len(paths))
	for _, path := range paths {
		info, err := os.Lstat(path)
		if err != nil {
			return nil, failure(Unreadable)
		}
		if !files.Ordinary(path, info) {
			return nil, failure(Changed)
		}
		// La época del nombre sobrevive a las copias de cada actualización.
		ms, ok := recordingEpochMs(path, now)
		if !ok {
			created := createdNs(info) / 1_000_000
			if created < 0 {
				return nil, failure(Unreadable)
			}
			ms = uint64(created)
		}
		if ms >= 1<<53 || info.Size() >= 1<<53 {
			return nil, errTooLarge
		}
		id, err := services.RandomID()
		if err != nil {
			return nil, failure(Unreadable)
		}
		stamp, err := stampOf(path)
		if err != nil {
			return nil, hostError(err)
		}
		m.created[id], m.paths[id] = stamp.created, path
		rows = append(rows, Row{id, ms, uint64(info.Size()), filepath.Base(path) == recording,
			flows.ReadRecordingGame(path)})
	}
	// Las rutas llegan ordenadas: a igual fecha, gana el nombre.
	slices.SortStableFunc(rows, func(a, b Row) int { return cmp.Compare(b.StartedAtMs, a.StartedAtMs) })
	return rows, nil
}

// start valida la orden contra el estado y la entrega al trabajador.
func (m *Module) start(j *job, now time.Time) error {
	if m.pending != nil {
		return module.ErrBusy
	}
	switch j.kind {
	case "inspect", "open":
		path, ok := m.paths[j.token]
		if !ok {
			return failure(Missing)
		}
		paths, err := Recordings(m.root)
		if err != nil {
			return catalogError(err)
		}
		if !slices.Contains(paths, path) {
			return failure(Changed)
		}
		stamp, err := stampOf(path)
		if err != nil {
			return hostError(err)
		}
		if stamp.created != m.created[j.token] {
			return failure(Changed)
		}
		if filepath.Base(path) == m.recordingFile() {
			return failure(Locked)
		}
		j.path, j.created = path, stamp.created
		j.ours = m.finishing(path)
		if j.kind == "open" {
			m.endSession()
			if j.token, err = services.RandomID(); err != nil {
				return failure(Unreadable)
			}
		}
	default:
		if m.session != j.token {
			return failure(Missing)
		}
		if j.kind == "close" {
			m.session = ""
		}
	}
	if m.worker == nil {
		helper := m.helper
		if helper == "" {
			exe, err := os.Executable()
			if err != nil {
				return failure(Unreadable)
			}
			helper = filepath.Join(filepath.Dir(exe), storageHelper)
			if info, err := os.Stat(helper); err != nil || info.IsDir() {
				log.Print("host-analysis: storage helper missing beside host")
				return failure(Unreadable)
			}
		}
		m.worker = startWorker(helper)
	}
	j.cancel, j.stop = context.WithCancel(context.Background())
	j.deadline = now.Add(jobTimeout)
	select {
	case m.worker.jobs <- j:
		m.pending = j
		return nil
	default:
		j.stop()
		return module.ErrBusy
	}
}

func (m *Module) cancel() bool {
	j := m.pending
	if j == nil || j.answered {
		return false
	}
	j.stop()
	if j.opening() {
		m.endSession()
	}
	m.cancelled = true
	return true
}

// answer contesta una orden una sola vez.
func answer(h module.Host, j *job, payload any, failed *module.Error) error {
	if j == nil || j.answered {
		return nil
	}
	j.answered = true
	if failed != nil {
		return h.Reply(j.id, j.method, nil, failed)
	}
	payload, err := bounded(j.id, j.method, payload)
	var tooLarge *module.Error
	if err != nil && !errors.As(err, &tooLarge) {
		return err
	}
	return h.Reply(j.id, j.method, payload, err)
}

// poll contesta el trabajo en curso si ya toca.
func (m *Module) poll(h module.Host, now time.Time, allowed, closing bool) error {
	var failed *module.Error
	switch {
	case !allowed:
		failed = module.ErrDenied
	case closing:
		failed = failure(Cancelled)
	case m.pending != nil && !now.Before(m.pending.until()):
		failed = failure(Deadline)
	case m.cancelled:
		failed = failure(Cancelled)
	// Una apertura de minutos no corre a la vez que el piloto.
	case m.pending != nil && m.pending.long.Load() && h.Status().Live:
		failed = failure(Cancelled)
	}
	if failed != nil {
		if !allowed {
			m.clear()
		} else {
			m.cancel()
		}
		if p := m.pending; p != nil && !p.answered {
			m.cancelled = false
			return answer(h, p, nil, failed)
		}
	}
	m.cancelled = false
	if m.worker == nil {
		return nil
	}
	select {
	case out, ok := <-m.worker.results:
		p := m.pending
		m.pending = nil
		if !ok || p != nil && out.id != p.id {
			m.clear()
			m.cancelled = false
			if !ok {
				m.worker = nil
			}
			return answer(h, p, nil, failure(Unreadable))
		}
		if p == nil || p.answered {
			return nil
		}
		if reply, opened := out.payload.(openReply); opened && out.err == nil {
			m.session, m.sessionStop = reply.Session, p.stop
		}
		if p.opening() && out.err != nil && slices.Contains([]ErrorCode{Changed, Cancelled, Deadline, Unreadable}, ErrorCode(out.err.Kind)) {
			m.session, m.sessionStop = "", nil
		}
		return answer(h, p, out.payload, out.err)
	default:
		return nil
	}
}
