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

	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/services"
)

const (
	catalogMax    = 256
	frameLimit    = 1 << 20 // hubhost.Limit
	jobTimeout    = 40 * time.Second
	storageHelper = "vantare-storage.exe"
)

// SignalView es un canal de una vuelta, como lo ve la interfaz.
type SignalView struct {
	Reliable    uint32       `json:"reliable"`
	Estimated   uint32       `json:"estimated"`
	Stale       uint32       `json:"stale"`
	Unavailable uint32       `json:"unavailable"`
	Min         *json.Number `json:"min" strict:"required"`
	Mean        *json.Number `json:"mean" strict:"required"`
	Max         *json.Number `json:"max" strict:"required"`
}

func signalView(s Signal) SignalView {
	optional := func(v *float64) *json.Number {
		if v == nil {
			return nil
		}
		n := number(*v)
		return &n
	}
	return SignalView{s.Reliable, s.Estimated, s.Stale, s.Unavailable,
		optional(s.Min), optional(s.Mean), optional(s.Max)}
}

// Row es una grabación del catálogo. Las rutas no cruzan el puente.
type Row struct {
	ID          string `json:"id"`
	StartedAtMs uint64 `json:"startedAtMs"`
	SizeBytes   uint64 `json:"sizeBytes"`
	Recording   bool   `json:"recording"`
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

type pending struct {
	id       uint32
	method   string
	answered bool
	opening  bool
	started  time.Time
	stop     context.CancelFunc
}

// Module atiende analysis.*.
type Module struct {
	root, helper string
	paths        map[string]string
	stamps       map[string]fileStamp
	worker       *worker
	pending      *pending
	session      string
	sessionStop  context.CancelFunc
	cancelled    bool
	alive        func(string) bool
}

// New crea el módulo sobre la carpeta de grabaciones.
func New(recordings string) *Module {
	return &Module{root: recordings, paths: map[string]string{}, stamps: map[string]fileStamp{}, alive: coreAlive}
}

func (*Module) Methods() []string {
	return []string{"analysis.status", "analysis.catalog", "analysis.inspect", "analysis.open",
		"analysis.compare", "analysis.close", "analysis.cancel"}
}
func (*Module) Topics() []string { return nil }

func allowed(h module.Host) bool {
	s := h.Status()
	return s.Access.Verified && !s.Access.Blocked && s.Access.Analysis && s.Rights == module.Connected && !h.Closing()
}

func token(v string) bool { return len(v) == 64 && strings.Trim(v, "0123456789abcdef") == "" }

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

func publish(h module.Host, p *pendingReply) error {
	if p == nil {
		return nil
	}
	var payload any
	var err error
	if p.err != nil {
		err = p.err
	} else if payload, err = bounded(p.id, p.method, p.payload); err != nil {
		var failure *module.Error
		if !errors.As(err, &failure) {
			return err
		}
	}
	return h.Reply(p.id, p.method, payload, err)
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
		if err := publish(h, m.poll(now, false, false)); err != nil {
			return nil, err
		}
		return nil, module.ErrDenied
	}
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
		if err := publish(h, m.poll(now, true, false)); err != nil {
			return nil, err
		}
		return cancelReply{cancelled}, nil
	}
	var op operation
	switch method {
	case "analysis.inspect", "analysis.open":
		if !token(byID.ID) {
			return nil, errNotFound
		}
		op = operation{kind: strings.TrimPrefix(method, "analysis."), id: byID.ID}
	case "analysis.close":
		if !token(bySession.Session) {
			return nil, errNotFound
		}
		op = operation{kind: "close", id: bySession.Session}
	default:
		if !token(compare.Session) {
			return nil, errNotFound
		}
		op = operation{kind: "compare", id: compare.Session, a: compare.A, b: compare.B}
	}
	if err := m.start(id, method, op, now); err != nil {
		return nil, err
	}
	return nil, module.ErrLater
}

// Tick entrega la respuesta del trabajo en curso.
func (m *Module) Tick(h module.Host) error {
	return publish(h, m.poll(h.Now(), allowed(h), h.Closing()))
}

// Closing contesta lo pendiente antes de cerrar.
func (m *Module) Closing(h module.Host) error {
	return publish(h, m.poll(h.Now(), true, true))
}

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
	clear(m.stamps)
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

func parent(path string) string { return filepath.Dir(path) }

// recordingFile es la grabación en curso: no se abre ni se inspecciona.
func (m *Module) recordingFile() string {
	v := object(statusFile(m.root, 16*1024))
	state, _ := v["state"].(string)
	file, _ := v["file"].(string)
	cause, _ := v["cause"].(string)
	if file != "" && expectsWriter(state, cause) && m.alive(file) {
		return file
	}
	return ""
}

func (m *Module) catalog() ([]Row, error) {
	if m.pending != nil {
		return nil, module.ErrBusy
	}
	clear(m.paths)
	clear(m.stamps)
	paths, err := Recordings(m.root)
	if err != nil {
		return nil, catalogError(err)
	}
	type entry struct {
		ms, size uint64
		path     string
	}
	now := uint64(time.Now().UnixMilli())
	entries := make([]entry, 0, len(paths))
	for _, path := range paths {
		info, err := os.Lstat(path)
		if err != nil {
			return nil, errUnread
		}
		if !info.Mode().IsRegular() || reparse(info) {
			return nil, errChanged
		}
		// La época del nombre sobrevive a las copias de cada actualización.
		ms, ok := recordingEpochMs(path, now)
		if !ok {
			created := createdNs(info) / 1_000_000
			if created < 0 {
				return nil, errUnread
			}
			ms = uint64(created)
		}
		if ms >= 1<<53 || info.Size() >= 1<<53 {
			return nil, errTooLarge
		}
		entries = append(entries, entry{ms, uint64(info.Size()), path})
	}
	slices.SortFunc(entries, func(a, b entry) int { return cmp.Or(cmp.Compare(b.ms, a.ms), cmp.Compare(a.path, b.path)) })
	recording := m.recordingFile()
	rows := make([]Row, 0, len(entries))
	for _, e := range entries {
		id, err := services.RandomID()
		if err != nil {
			return nil, errUnread
		}
		stamp, err := stampOf(e.path)
		if err != nil {
			return nil, hostError(err)
		}
		m.stamps[id], m.paths[id] = stamp, e.path
		rows = append(rows, Row{id, e.ms, e.size, filepath.Base(e.path) == recording})
	}
	return rows, nil
}

func (m *Module) start(id uint32, method string, op operation, now time.Time) error {
	if m.pending != nil {
		return module.ErrBusy
	}
	switch op.kind {
	case "inspect", "open":
		path, ok := m.paths[op.id]
		if !ok {
			return errNotFound
		}
		paths, err := Recordings(m.root)
		if err != nil {
			return catalogError(err)
		}
		if !slices.Contains(paths, path) {
			return errChanged
		}
		stamp, err := stampOf(path)
		if err != nil {
			return hostError(err)
		}
		if stamp.created != m.stamps[op.id].created {
			return errChanged
		}
		if filepath.Base(path) == m.recordingFile() {
			return errLocked
		}
		op.path, op.created = path, stamp.created
		if op.kind == "open" {
			m.endSession()
			if op.id, err = services.RandomID(); err != nil {
				return errUnread
			}
		}
	case "compare", "close":
		if m.session != op.id || m.session == "" {
			return errNotFound
		}
		if op.kind == "close" {
			m.session = ""
		}
	}
	return m.submit(id, method, op, now)
}

func (m *Module) submit(id uint32, method string, op operation, now time.Time) error {
	if m.worker == nil {
		helper := m.helper
		if helper == "" {
			exe, err := os.Executable()
			if err != nil {
				return errUnread
			}
			helper = filepath.Join(filepath.Dir(exe), storageHelper)
			if info, err := os.Stat(helper); err != nil || info.IsDir() {
				log.Print("host-analysis: storage helper missing beside host")
				return errUnread
			}
		}
		m.worker = startWorker(helper)
	}
	ctx, stop := context.WithCancel(context.Background())
	select {
	case m.worker.jobs <- job{id: id, op: op, cancel: ctx, stop: stop, deadline: now.Add(jobTimeout)}:
		m.pending = &pending{id: id, method: method, opening: op.kind == "open" || op.kind == "compare", started: now, stop: stop}
		return nil
	default:
		stop()
		return module.ErrBusy
	}
}

func (m *Module) cancel() bool {
	p := m.pending
	if p == nil || p.answered {
		return false
	}
	p.stop()
	if p.opening {
		m.endSession()
	}
	m.cancelled = true
	return true
}

type pendingReply struct {
	id      uint32
	method  string
	payload any
	err     *module.Error
}

// poll decide qué contestar del trabajo en curso.
func (m *Module) poll(now time.Time, allowed, closing bool) *pendingReply {
	var failure *module.Error
	switch {
	case !allowed:
		failure = module.ErrDenied
	case closing:
		failure = errCancelled
	case m.pending != nil && now.Sub(m.pending.started) >= jobTimeout:
		failure = errTimeout
	case m.cancelled:
		failure = errCancelled
	}
	if failure != nil {
		if !allowed || closing {
			m.clear()
		} else {
			m.cancel()
		}
		m.cancelled = false
		if p := m.pending; p != nil && !p.answered {
			p.answered = true
			return &pendingReply{id: p.id, method: p.method, err: failure}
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
			if p == nil || p.answered {
				return nil
			}
			return &pendingReply{id: p.id, method: p.method, err: errUnread}
		}
		if p == nil || p.answered {
			return nil
		}
		if reply, opened := out.payload.(openReply); opened && out.err == nil {
			m.session, m.sessionStop = reply.Session, p.stop
		}
		if p.opening && (out.err == errChanged || out.err == errCancelled || out.err == errTimeout || out.err == errUnread) {
			m.session, m.sessionStop = "", nil
		}
		return &pendingReply{p.id, p.method, out.payload, out.err}
	default:
		return nil
	}
}
