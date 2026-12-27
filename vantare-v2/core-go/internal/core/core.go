// Package core es el núcleo neutral (ADR 0099 §2): consume observaciones de
// cualquier adaptador y publica fotos. Un único escritor funde, deriva y
// numera; los consumidores copian la foto publicada con un Reader.
//
// En régimen estable no reserva memoria: trabaja sobre cuatro fotos propias
// (la publicada, la última viva y dos libres) que reutiliza.
package core

import (
	"errors"
	"slices"
	"sync"
	"time"

	"vantare/core/internal/domain"
)

// Events recibe cada par de fotos publicadas (el journal de flows). Las fotos
// solo valen durante la llamada.
type Events interface {
	Observe(previous, next *domain.Snapshot)
}

// Series recibe cada foto publicada que no esté en pausa. La foto solo vale
// durante la llamada.
type Series interface {
	Observe(next *domain.Snapshot)
}

// Derivation añade a la foto un dato derivado fuera del núcleo, antes de
// publicarla. Con la fuente en pausa no se llama: se conserva el de la foto viva.
type Derivation interface {
	Derive(next *domain.Snapshot)
}

// Core es el dueño de la publicación. Salvo Reader, todo se usa desde una sola
// goroutine.
type Core struct {
	disconnected bool
	// Events, Series y Strategy se fijan antes de adquirir; nil = sin ese flujo.
	Events   Events
	Series   Series
	Strategy Derivation

	epoch         uint64
	demandPending bool

	photos  [4]domain.Photo
	current *domain.Photo // la publicada
	live    *domain.Photo // última viva, para no reconstruir datos durante la pausa

	// lastAdvance es el ReceivedAt de la última observación en que el reloj de
	// la fuente avanzó (o la fuente no expone reloj).
	lastAdvance   time.Duration
	lastSource    time.Duration
	hasLastSource bool
	stale         bool
	reason        domain.Reason

	trackers  trackers
	progress  progress
	derive    deriver
	seen      map[domain.CarID]struct{}
	situation situation

	mu      sync.RWMutex // protege current para los lectores, readers y closed
	readers []*Reader
	closed  bool
}

// New crea un núcleo. epoch debe ser mayor que la de cualquier núcleo
// anterior. Antes de la primera observación hay una foto vacía con secuencia 0.
func New(epoch uint64) *Core {
	c := &Core{epoch: epoch, seen: map[domain.CarID]struct{}{}}
	for i := range c.photos {
		c.photos[i].Snapshot = domain.DefaultSnapshot()
		c.photos[i].Epoch = epoch
	}
	c.current = &c.photos[0]
	return c
}

// Latest copia en dst la última foto publicada, para el propio escritor. No se
// entrega un puntero a la del núcleo porque la reutiliza: quien lo guardaba lo
// leía mientras se escribía otra foto encima.
func (c *Core) Latest(dst *domain.Photo) { dst.CopyFrom(&c.current.Snapshot) }

// FreshnessReason explica el estado de frescura vigente.
func (c *Core) FreshnessReason() string { return c.reason.Text() }

// SetDemandMask anota un cambio o una reconexión de suscripciones: el IPC
// exige una revisión posterior a su registro, aunque no haya adquisición nueva.
// La demanda no altera las derivaciones, así que la máscara no se guarda.
func (c *Core) SetDemandMask(uint64) { c.demandPending = true }

func (c *Core) refreshDemand() {
	if !c.demandPending || c.current.Sequence == 0 {
		return
	}
	c.demandPending = false
	next := c.free()
	next.CopyFrom(&c.current.Snapshot)
	next.Sequence++
	// Notificar una suscripción no es una adquisición: ni series ni hechos.
	c.swap(next)
}

// Step es un ciclo del bucle del dueño: lee el adaptador, publica y vigila el
// silencio de la fuente. ErrDisconnected degrada lo publicado al instante; otro
// error o un rechazo dejan lo publicado como está (caducará por silencio) y se
// devuelven para que el llamador los registre.
func (c *Core) Step(adapter domain.Adapter, now time.Duration) error {
	observation, ok, err := adapter.Poll(now)
	switch {
	case err != nil:
		if errors.Is(err, domain.ErrDisconnected) {
			c.disconnected = true
			c.publishStale(domain.ReasonDisconnected)
		}
	case ok:
		// Antes de Observe no: la foto publicada aún sería la de antes del corte.
		if err = c.Observe(&observation); err == nil {
			c.disconnected = false
		}
	}
	c.Tick(now)
	c.refreshDemand()
	return err
}

// Disconnected: desde que el adaptador perdió la fuente no ha llegado ninguna
// observación. La foto publicada conserva lo último visto.
func (c *Core) Disconnected() bool { return c.disconnected }

// Observe funde y publica una observación, sin quedarse con ella ni cambiarla.
// Si devuelve Reject no se publica nada.
func (c *Core) Observe(observation *domain.Observation) error {
	origin := observation.Origin
	paused := observation.State.SourceState == domain.SourceStatePaused
	advanced := !origin.HasSourceTime || !c.hasLastSource || origin.SourceTime != c.lastSource
	next := c.free()
	if err := c.merge(next, observation); err != nil {
		return err
	}
	c.demandPending = false
	if paused || advanced {
		c.lastAdvance = origin.ReceivedAt
	}
	c.lastSource, c.hasLastSource = origin.SourceTime, origin.HasSourceTime
	if paused && c.live != nil && sameScope(&c.live.Snapshot, &next.Snapshot) {
		next.CopyState(&c.live.State)
		next.State.SourceState = domain.SourceStatePaused
	}
	// Paused exige confirmaciones periódicas del adaptador: su silencio caduca
	// con el mismo límite.
	c.stale = c.isStaleAt(origin.ReceivedAt)
	if next.State.SourceState == domain.SourceStateStale && advanced && origin.HasSourceTime {
		c.reason = domain.ReasonAdapterStaleWithAdvance
	} else {
		c.reason = domain.ReasonOfSource(next.State.SourceState)
	}
	if c.stale {
		domain.Degrade(&next.State)
		next.State.SourceState = domain.SourceStateStale
		c.reason = domain.ReasonSilence
	}
	if !sameScope(&c.current.Snapshot, &next.Snapshot) {
		c.situation.reset()
	}
	c.situation.update(&next.Snapshot)
	if c.Strategy != nil && !paused {
		c.Strategy.Derive(&next.Snapshot)
		if player := next.State.Player; player != nil && player.Strategy.Level != domain.QualityUnavailable && next.State.SourceState != domain.SourceStateLive {
			player.Strategy.Level = domain.QualityStale
		}
	}
	c.publish(next)
	return nil
}

// Tick publica una foto obsoleta si la fuente lleva callada StallLimit.
func (c *Core) Tick(now time.Duration) {
	if c.isStaleAt(now) {
		reason := domain.ReasonSilence
		if c.current.State.SourceState == domain.SourceStatePaused {
			reason = domain.ReasonPauseSilence
		}
		c.publishStale(reason)
	} else if situation, ok := c.situation.advance(now); ok {
		next := c.free()
		next.CopyFrom(&c.current.Snapshot)
		next.Sequence++
		next.State.DrivingSituation = situation
		// Metadato de visibilidad, no una adquisición para series ni journal.
		c.swap(next)
	}
}

// FreshnessDeadline es el plazo vigente: el servicio no debe dormir más allá.
func (c *Core) FreshnessDeadline() (time.Duration, bool) {
	if c.stale || c.current.Sequence == 0 {
		return 0, false
	}
	deadline := c.lastAdvance + domain.StallLimit
	if settle, ok := c.situation.deadline(); ok {
		deadline = min(deadline, settle)
	}
	return deadline, true
}

func (c *Core) isStaleAt(now time.Duration) bool {
	return max(now-c.lastAdvance, 0) >= domain.StallLimit
}

func (c *Core) publishStale(reason domain.Reason) {
	c.situation.reset()
	if c.stale || c.current.Sequence == 0 {
		return // ya obsoleto, o nada que degradar
	}
	c.stale = true
	c.reason = reason
	next := c.free()
	next.CopyFrom(&c.current.Snapshot)
	next.Sequence++
	domain.Degrade(&next.State)
	next.State.SourceState = domain.SourceStateStale
	c.publish(next)
}

// free es una foto que no está publicada ni es la última viva.
func (c *Core) free() *domain.Photo {
	for i := range c.photos {
		if p := &c.photos[i]; p != c.current && p != c.live {
			return p
		}
	}
	panic("core: sin foto libre")
}

func (c *Core) publish(next *domain.Photo) {
	if c.Events != nil {
		c.Events.Observe(&c.current.Snapshot, &next.Snapshot)
	}
	if c.Series != nil && next.State.SourceState != domain.SourceStatePaused {
		c.Series.Observe(&next.Snapshot)
	}
	c.swap(next)
	if next.State.SourceState != domain.SourceStateLive {
		return
	}
	live := next
	// Los relojes de scoring y jugador no caducan en la misma vuelta: se guarda
	// el scoring más reciente y el último jugador válido, sin publicar como
	// frescas sus señales caducadas.
	if domain.PlayerClockFrozen(&next.Snapshot) && c.live != nil && sameScope(&c.live.Snapshot, &next.Snapshot) {
		live = c.free()
		live.CopyFrom(&next.Snapshot)
		live.SetPlayer(c.live.State.Player)
		from, to := &c.live.State.Capabilities, &live.State.Capabilities
		to.DriverInputs = from.DriverInputs
		to.Powertrain = from.Powertrain
		to.Fuel = from.Fuel
		to.Delta = from.Delta
		to.Damage = from.Damage
	}
	c.live = live
}

func (c *Core) swap(next *domain.Photo) {
	c.mu.Lock()
	c.current = next
	c.mu.Unlock()
	c.mu.RLock()
	defer c.mu.RUnlock()
	for _, r := range c.readers {
		select {
		case r.wake <- struct{}{}:
		default: // una señal pendiente ya significa "hay algo nuevo"
		}
	}
}

func sameScope(a, b *domain.Snapshot) bool {
	return domain.ScopeOf(a.Origin.Source, &a.State) == domain.ScopeOf(b.Origin.Source, &b.State)
}

// Reader es el extremo de lectura de un consumidor. Se puede usar y cerrar
// desde otra goroutine.
type Reader struct {
	core *Core
	wake chan struct{}
}

// Subscribe crea un lector; su primer Wake llega ya, con el estado actual.
func (c *Core) Subscribe() *Reader {
	r := &Reader{core: c, wake: make(chan struct{}, 1)}
	r.wake <- struct{}{}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		close(r.wake)
		return r
	}
	c.readers = append(c.readers, r)
	return r
}

// Latest copia en dst la última foto publicada.
func (r *Reader) Latest(dst *domain.Photo) {
	r.core.mu.RLock()
	defer r.core.mu.RUnlock()
	dst.CopyFrom(&r.core.current.Snapshot)
}

// Wake avisa de que hay algo publicado desde la última recepción: varias
// publicaciones seguidas valen un aviso. Se cierra al cerrar el lector o el
// núcleo.
func (r *Reader) Wake() <-chan struct{} { return r.wake }

// Close da de baja el lector y cierra Wake para soltar a quien espere. Se puede
// repetir, también después de cerrar el núcleo.
func (r *Reader) Close() {
	r.core.mu.Lock()
	defer r.core.mu.Unlock()
	if i := slices.Index(r.core.readers, r); i >= 0 {
		r.core.readers = slices.Delete(r.core.readers, i, i+1)
		close(r.wake)
	}
}

// Close avisa a los lectores de que no habrá más fotos.
func (c *Core) Close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, r := range c.readers {
		close(r.wake)
	}
	c.readers, c.closed = nil, true
}
