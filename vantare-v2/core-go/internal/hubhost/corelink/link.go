// Package corelink es el enlace del anfitrión con el núcleo: fotos, derechos y
// servicios.
package corelink

import (
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"
	"vantare/core/internal/guard"

	"vantare/core/internal/domain"
	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/ipc"
	"vantare/core/internal/ipc/pipe"
)

// ioTimeout es el silencio de E/S tras el que un canal se da por muerto.
const ioTimeout = 5 * time.Second

// Photos es una suscripción a las fotos del núcleo (ipc::Subscriber).
type Photos interface {
	// Activity cuenta los mensajes recibidos, latidos incluidos.
	Activity() uint64
	// Next devuelve la foto pendiente más reciente, sin esperar.
	Next() (*domain.Snapshot, bool)
	Incompatible() bool
	Close() error
}

// Rights es el feed de derechos autenticado (control::Feed con cuenta).
type Rights interface {
	Policy() ipc.Policy
	AccountObservation() *ipc.AccountObservation
	Close() error
}

type request struct {
	id       uint32
	command  ipc.ServicesCommand
	accepted time.Time
}

type response struct {
	id    uint32
	reply ipc.ServicesReply
	err   error
}

// Link implementa hubhost.Core. Salvo su goroutine de servicios, todo corre en la
// de la sesión.
type Link struct {
	photos  Photos
	source  Photos // suscripción propia, aparte de la que Inicio enciende y apaga
	rights  Rights
	watched heard
	driving bool // la última foto está en pista
	live    live // fotos completas, solo con «En vivo»

	requests  chan request
	replies   chan response
	queue     queue
	serviceOK atomic.Bool
	dead      atomic.Bool // la goroutine de servicios ya no contestará
	stop      *pipe.Event
	worker    sync.WaitGroup

	lastActivity uint64
	lastPhoto    time.Time
	authority    *module.AccessView
	session      *ipc.AccountSession
	generation   string
}

// Start abre el enlace. directory es bin/, donde viven vantare.exe y los demás;
// photo, el nombre de su tubería de fotos.
func Start(photo, directory string, photos, source Photos, rights Rights) (*Link, error) {
	stop, err := pipe.NewEvent()
	if err != nil {
		return nil, err
	}
	l := &Link{photos: photos, source: source, rights: rights, stop: stop,
		requests: make(chan request, 1), replies: make(chan response, 4)}
	l.worker.Add(1)
	guard.Go("enlace con servicios", func() {
		defer l.dead.Store(true)
		l.serve(filepath.Join(directory, "vantare.exe"), photo)
	})
	return l, nil
}

// Close para la goroutine de servicios y suelta las suscripciones.
func (l *Link) Close() error {
	l.stop.Set()
	l.worker.Wait()
	for _, c := range []interface{ Close() error }{l.photos, l.source, l.rights} {
		_ = c.Close()
	}
	return l.stop.Close()
}

// serve es el único dueño de la conexión de servicios; la sondea cada 2 s.
func (l *Link) serve(supervisor, photo string) {
	defer l.worker.Done()
	var connection *client
	var connectionError error = module.ErrCoreUnavailable
	var probed time.Time
	defer func() {
		l.serviceOK.Store(false)
		if connection != nil {
			connection.conn.Close()
		}
	}()
	timer := time.NewTicker(250 * time.Millisecond)
	defer timer.Stop()
	for !l.stop.IsSet() {
		if probed.IsZero() || time.Since(probed) >= 2*time.Second {
			probed = time.Now()
			if connection == nil {
				c, err := dialServices(supervisor, photo, l.stop)
				if err != nil {
					connectionError = err
				} else {
					connection = c
				}
			}
			ok := false
			if connection != nil {
				if _, err := connection.request(ipc.ServicesCommand{Command: ipc.ServicesCommandProbe}, time.Now(), time.Now); err != nil {
					connectionError = err
					connection.conn.Close()
					connection = nil
				} else {
					ok = true
				}
			}
			l.serviceOK.Store(ok)
		}
		select {
		case r := <-l.requests:
			out := response{id: r.id, err: connectionError}
			if connection != nil {
				out.reply, out.err = connection.request(r.command, r.accepted, time.Now)
			}
			// Cabe siempre: solo hay un comando activo.
			l.replies <- out
		case <-timer.C:
		}
	}
}

func (l *Link) submit(id uint32, command any, from origin, accepted time.Time) error {
	c, ok := command.(ipc.ServicesCommand)
	if !ok {
		return module.ErrRejected
	}
	if !l.serviceOK.Load() {
		return module.ErrCoreUnavailable
	}
	if err := l.queue.submit(id, c, from, accepted); err != nil {
		return err
	}
	l.dispatch(accepted)
	return nil
}

// Request implementa hubhost.Core.
func (l *Link) Request(id uint32, command any, accepted time.Time) error {
	return l.submit(id, command, fromUser, accepted)
}

// Continue implementa hubhost.Core.
func (l *Link) Continue(id uint32, command any, accepted time.Time) error {
	return l.submit(id, command, fromContinuation, accepted)
}

// Background implementa hubhost.Core.
func (l *Link) Background(id uint32, command any) error {
	return l.submit(id, command, fromBackground, time.Now())
}

// Cancel implementa hubhost.Core.
func (l *Link) Cancel(id uint32) { l.queue.cancel(id) }

func (l *Link) dispatch(now time.Time) {
	w := l.queue.next(now)
	if w == nil {
		return
	}
	if !l.serviceOK.Load() {
		l.queue.failActive(w.id, module.ErrCoreUnavailable)
		l.queue.failAll()
		return
	}
	// Un solo intento de envío: lleno no arrastra a los que esperan.
	select {
	case l.requests <- request{w.id, w.command, w.accepted}:
	default:
		l.queue.failActive(w.id, module.ErrBusy)
	}
}

// Reply implementa hubhost.Core.
func (l *Link) Reply(now time.Time) (uint32, any, error, bool) {
	if l.dead.Load() {
		l.queue.failAll()
	}
	l.dispatch(now)
	if f, ok := l.queue.failure(); ok {
		return f.id, nil, f.err, true
	}
	for {
		select {
		case r := <-l.replies:
			if !l.queue.finish(r.id) {
				continue
			}
			if r.err == nil && r.reply.Session != nil &&
				(r.reply.Result == ipc.ServicesReplyAccount || r.reply.Result == ipc.ServicesReplyLicenseStatus) {
				if l.session == nil || *l.session != *r.reply.Session {
					l.queue.invalidate()
				}
				session := *r.reply.Session
				l.session = &session
			}
			l.dispatch(now)
			return r.id, r.reply, r.err, true
		default:
			return 0, nil, nil, false
		}
	}
}

// Policy implementa hubhost.Core.
func (l *Link) Policy() any { return l.rights.Policy() }

// AccountObservation implementa hubhost.Core.
func (l *Link) AccountObservation() any {
	if o := l.rights.AccountObservation(); o != nil {
		return *o
	}
	return nil
}

// Catalog es el catálogo del Taller, solo con un permiso vigente.
func (l *Link) Catalog() (ipc.CatalogAccess, bool) {
	policy := l.rights.Policy()
	now, err := ipc.WallMS()
	if err != nil {
		return "", false
	}
	access := accessView(policy, now)
	return policy.Catalog, access.Verified && !access.Blocked
}

// SourceConnected implementa hubhost.Core.
func (l *Link) SourceConnected(now time.Time) bool {
	photo, ok := l.source.Next()
	live := ok && connected(photo)
	if ok {
		l.driving = photo.State.DrivingSituation == domain.DrivingSituationOnTrack
	}
	source := l.watched.observe(l.source.Activity(), ok, live, now)
	l.keep(photo, source, now)
	return source
}

// connected: una fuente en directo pausada o atascada sigue siendo dueña de sus
// overlays.
func connected(s *domain.Snapshot) bool {
	return s.Origin.Source.Kind == domain.SourceKindLive &&
		s.State.SourceState != domain.SourceStateWaiting && s.State.SourceState != domain.SourceStateLost
}

// Status implementa hubhost.Core.
func (l *Link) Status(now time.Time) module.CoreStatus {
	if activity := l.photos.Activity(); activity != l.lastActivity {
		l.lastPhoto, l.lastActivity = now, activity
	}
	policy := l.rights.Policy()
	var access module.AccessView
	if wall, err := ipc.WallMS(); err == nil {
		access = accessView(policy, wall)
	}
	generation, person := "", ""
	if o := l.rights.AccountObservation(); o != nil {
		generation, person = string(o.Generation), o.Person
	}
	l.observeAccount(generation)
	l.observeAuthority(access)
	l.SourceConnected(now)
	// La señal vacía solo recibe latidos; el feed autenticado ya trae si hay
	// sesión. Dónde está el piloto lo dicen las fotos.
	session := policy.Epoch > 0 && policy.Live
	status := module.CoreStatus{Photos: module.Unavailable, Rights: module.Unavailable, Services: module.Unavailable, Access: access,
		Live: session && l.driving, Session: session}
	if generation != "" {
		status.AccountGeneration, status.Person = &generation, person
	}
	switch {
	case l.photos.Incompatible():
		status.Photos = module.Incompatible
	case !l.lastPhoto.IsZero() && now.Sub(l.lastPhoto) < 2*time.Second:
		status.Photos = module.Connected
	}
	switch {
	case policy.State.Kind == ipc.AccessStateUpdateRequired:
		status.Rights = module.Incompatible
	case policy.Epoch > 0:
		status.Rights = module.Connected
	}
	if l.serviceOK.Load() {
		status.Services = module.Connected
	}
	return status
}

func (l *Link) observeAccount(generation string) {
	if l.generation != generation {
		l.queue.invalidate()
	}
	l.generation = generation
}

// observeAuthority: las revisiones del feed cambian también en refrescos
// inocuos; solo importan las capacidades.
func (l *Link) observeAuthority(access module.AccessView) {
	if l.authority != nil && *l.authority != access {
		l.queue.invalidate()
	}
	l.authority = &access
}

func accessView(p ipc.Policy, now uint64) module.AccessView {
	switch {
	case p.State.Kind == ipc.AccessStateNoCredential:
		return module.AccessView{}
	case !p.State.PermitsAccess():
		return module.AccessView{Blocked: true}
	case !p.CurrentAt(now):
		return module.AccessView{}
	}
	return module.AccessView{Verified: true, Tester: p.Tester, Calendar: p.Calendar, Engineer: p.Engineer, Strategy: p.Strategy, Analysis: p.Analysis}
}
