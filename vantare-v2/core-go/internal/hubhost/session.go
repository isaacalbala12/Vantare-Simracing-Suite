// Package hubhost es el puente entre el Hub (Electron) y el núcleo: una sesión
// que habla con una sola interfaz autenticada y reparte sus órdenes entre los
// módulos ([module.Module]). Las tuberías, el proceso de la interfaz y el enlace
// con el núcleo se le pasan desde fuera.
package hubhost

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"strings"
	"time"

	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/jsonx"
)

// Core es lo que la sesión necesita del enlace con el núcleo. Los errores son
// *module.Error.
type Core interface {
	// Status observa el núcleo ahora.
	Status(now time.Time) module.CoreStatus
	// SourceConnected: el juego está en marcha, pausado o atascado.
	SourceConnected(now time.Time) bool
	Policy() any
	AccountObservation() any
	// Request encola un comando del usuario, aceptado en accepted.
	Request(id uint32, command any, accepted time.Time) error
	// Continue encadena otro comando con el plazo del primero.
	Continue(id uint32, command any, accepted time.Time) error
	// Background encola un sondeo: espera aparte de las órdenes manuales.
	Background(id uint32, command any) error
	// Cancel retira un comando que aún espera.
	Cancel(id uint32)
	// Reply devuelve la siguiente respuesta, si la hay.
	Reply(now time.Time) (id uint32, reply any, err error, ok bool)
}

// backgroundID se reserva para los sondeos propios del anfitrión.
const backgroundID = math.MaxUint32

type pending struct {
	kind, method string
	done         func(module.Host, any, error) (any, error)
	background   func(module.Host, any, error) error
}

// Session es el estado de una interfaz admitida. No es concurrente.
type Session struct {
	core       Core
	out        io.Writer
	outbox     *outbox // nil con una salida que no se bloquea
	controlled bool
	confirm    Confirmation

	ticks    []module.Ticker
	closers  []module.Closer
	releases []io.Closer
	byMethod map[string]module.Module
	byTopic  map[string]module.Module
	byKind   map[string]module.Messenger

	current       module.CoreStatus
	last          *module.CoreStatus
	lastEvent     time.Time
	subscriptions map[string]bool
	remotes       map[uint32]pending
	accepted      map[uint32]time.Time
	abandoned     map[uint32]bool
	deferred      uint32 // id de la petición con plazo; vale si deferring
	deferring     bool
	observed      module.Observed
	closing       module.CloseReason
	closingAt     time.Time
	exitCode      uint8
	handshaken    bool
	now           func() time.Time
	posted        chan func(module.Host) error
	done          chan struct{}
}

// Confirmation es la confirmación de arranque ante el lanzador.
type Confirmation interface {
	// Publish: la interfaz ya se ve.
	Publish() error
	// Check falla si el lanzador no la ha aceptado a tiempo.
	Check(now time.Time) error
}

// Options son las piezas de una sesión. Modules va en orden alfabético: es el
// orden de sus vueltas.
type Options struct {
	Core       Core
	Out        io.Writer
	Controlled bool
	Confirm    Confirmation // nil fuera de una instalación
	Modules    []module.Module
}

// NewSession monta el reparto; falla si dos módulos atienden lo mismo. Una
// salida que puede bloquearse se escribe aparte; Close espera a que salga.
func NewSession(o Options) (*Session, error) {
	s := &Session{
		core: o.Core, out: o.Out, controlled: o.Controlled, confirm: o.Confirm,
		byMethod: map[string]module.Module{}, byTopic: map[string]module.Module{}, byKind: map[string]module.Messenger{},
		subscriptions: map[string]bool{}, remotes: map[uint32]pending{}, accepted: map[uint32]time.Time{},
		abandoned: map[uint32]bool{}, now: time.Now,
		posted: make(chan func(module.Host) error, 64), done: make(chan struct{}),
	}
	for _, m := range o.Modules {
		for _, method := range m.Methods() {
			if s.byMethod[method] != nil {
				return nil, fmt.Errorf("hub: method %s twice", method)
			}
			s.byMethod[method] = m
		}
		for _, topic := range m.Topics() {
			if s.byTopic[topic] != nil {
				return nil, fmt.Errorf("hub: topic %s twice", topic)
			}
			s.byTopic[topic] = m
		}
		if messenger, ok := m.(module.Messenger); ok {
			for _, kind := range messenger.Kinds() {
				if s.byKind[kind] != nil {
					return nil, fmt.Errorf("hub: message %s twice", kind)
				}
				s.byKind[kind] = messenger
			}
		}
		if t, ok := m.(module.Ticker); ok {
			s.ticks = append(s.ticks, t)
		}
		if c, ok := m.(module.Closer); ok {
			s.closers = append(s.closers, c)
		}
		if c, ok := m.(io.Closer); ok {
			s.releases = append(s.releases, c)
		}
	}
	if slow, ok := o.Out.(slowWriter); ok {
		s.outbox = newOutbox(slow, writeStall, outLimit)
		s.out = s.outbox
	}
	return s, nil
}

// Close suelta los módulos y deja sin efecto los Post pendientes.
func (s *Session) Close() {
	close(s.done)
	if s.outbox != nil {
		s.outbox.close(closeFlush)
	}
	for _, c := range s.releases {
		_ = c.Close()
	}
}

// ExitCode es el código con el que debe salir el proceso.
func (s *Session) ExitCode() uint8 { return s.exitCode }

func (s *Session) write(message []byte, err error) error {
	if err != nil {
		return err
	}
	return WriteFrame(s.out, message)
}

// Tick es una vuelta de la sesión; false cuando un cierre forzado ha agotado
// sus dos segundos.
func (s *Session) Tick(now time.Time, controlClosed func() bool) (bool, error) {
	// Sin esto, una interfaz colgada no se notaría hasta el siguiente mensaje.
	if s.outbox != nil {
		if err := s.outbox.failed(); err != nil {
			return false, err
		}
	}
	if s.confirm != nil {
		if err := s.confirm.Check(now); err != nil {
			return false, err
		}
	}
	if s.controlled && controlClosed() {
		if closeCanAdvance(s.closing, module.CloseControlEOF) {
			if err := s.requestClose(module.CloseControlEOF, now); err != nil {
				return false, err
			}
		}
		// La sesión se para, incluso con un cierre por carrera pendiente: espera
		// una salida normal, no una petición de soltar el Hub.
		s.exitCode = 0
	}
	s.current = s.core.Status(now)
	if id, reply, failed, ok := s.core.Reply(now); ok {
		if err := s.serviceReply(id, reply, failed); err != nil {
			return false, err
		}
	}
	if err := s.expireDeferred(now); err != nil {
		return false, err
	}
	for range len(s.posted) {
		if err := (<-s.posted)(s); err != nil {
			return false, err
		}
	}
	for _, t := range s.ticks {
		if err := t.Tick(s); err != nil {
			return false, err
		}
	}
	if s.enteredLive() && closeCanAdvance(s.closing, module.CloseLive) {
		if err := s.requestClose(module.CloseLive, now); err != nil {
			return false, err
		}
	}
	if (s.last == nil || !s.last.Equal(s.current)) && (s.lastEvent.IsZero() || now.Sub(s.lastEvent) >= 100*time.Millisecond) {
		s.lastEvent = now
		for _, topic := range []string{"core", "simStatus"} {
			if s.subscriptions[topic] {
				if err := s.byTopic[topic].(module.Subscriber).Subscribe(s, topic); err != nil {
					return false, err
				}
			}
		}
		last := s.current
		s.last = &last
	}
	forced := s.closing == module.CloseControlEOF || s.closing == module.CloseLive
	return !forced || now.Sub(s.closingAt) <= 2*time.Second, nil
}

// enteredLive exige haber visto antes que no estaba en pista.
func (s *Session) enteredLive() bool {
	return s.last != nil && s.last.Rights == module.Connected && s.current.Rights == module.Connected &&
		!s.last.Live && s.current.Live
}

// Receive atiende un mensaje de la interfaz; false cuando acepta un cierre.
func (s *Session) Receive(message []byte) (bool, error) {
	var head struct {
		Kind string `json:"kind"`
	}
	if err := json.Unmarshal(message, &head); err != nil {
		return false, err
	}
	if head.Kind == "hello" {
		var hello struct {
			Version uint32 `json:"version"`
		}
		if err := module.Decode(message, &hello, "kind"); err != nil {
			return false, err
		}
		if hello.Version != module.Version {
			failure := &module.Error{Kind: "incompatible", Data: struct {
				Expected uint32 `json:"expected"`
				Found    uint32 `json:"found"`
			}{module.Version, hello.Version}}
			if err := s.write(module.Failure(0, failure)); err != nil {
				return false, err
			}
			return false, errors.New("hub: incompatible UI")
		}
		s.handshaken = true
		return true, nil
	}
	if !s.handshaken {
		return false, errors.New("hub: message before hello")
	}
	if !jsonx.Syntax(message) {
		return true, s.refuse(message)
	}
	switch head.Kind {
	case "ready":
		if err := module.Decode(message, &struct{}{}, "kind"); err != nil {
			return false, err
		}
		if s.confirm != nil {
			return true, s.confirm.Publish()
		}
	case "closeAnswer":
		var answer struct {
			Allow bool `json:"allow"`
		}
		if err := module.Decode(message, &answer, "kind"); err != nil {
			return false, err
		}
		switch {
		case answer.Allow && s.closing != "":
			// El código de una carrera o del EOF del dueño quedó fijado al pedirlo;
			// el de la X se decide al salir del bucle, justo después.
			if s.closing == module.CloseRestart {
				s.exitCode = exitRestart
			}
			return false, nil
		case !answer.Allow && (s.closing == module.CloseWindow || s.closing == module.CloseRestart):
			s.closing, s.exitCode = "", 0
		}
	case "request":
		return true, s.request(message)
	case "subscribe", "unsubscribe":
		var body struct {
			Topic string `json:"topic"`
		}
		if err := module.Decode(message, &body, "kind"); err != nil {
			return false, err
		}
		m := s.byTopic[body.Topic]
		if m == nil {
			return false, fmt.Errorf("hub: unknown topic %q", body.Topic)
		}
		if head.Kind == "unsubscribe" {
			delete(s.subscriptions, body.Topic)
			return true, nil
		}
		s.subscriptions[body.Topic] = true
		if subscriber, ok := m.(module.Subscriber); ok {
			return true, subscriber.Subscribe(s, body.Topic)
		}
	default:
		m := s.byKind[head.Kind]
		if m == nil {
			return false, fmt.Errorf("hub: unknown message %q", head.Kind)
		}
		return true, m.Message(s, head.Kind, message)
	}
	return true, nil
}

// refuse rechaza un mensaje con texto roto (medio emoji, que JavaScript sí
// escribe): cerrar la sesión perdería lo que hubiera sin guardar.
func (s *Session) refuse(message []byte) error {
	var body struct {
		ID *uint32 `json:"id"`
	}
	if err := json.Unmarshal(message, &body); err != nil || body.ID == nil {
		return errors.New("hub: broken text")
	}
	return s.write(module.Failure(*body.ID, module.ErrRejected))
}

func (s *Session) request(message []byte) error {
	var request struct {
		ID      uint32          `json:"id"`
		Request json.RawMessage `json:"request"`
	}
	if err := module.Decode(message, &request, "kind"); err != nil {
		return err
	}
	var head struct {
		Method string `json:"method"`
	}
	if err := json.Unmarshal(request.Request, &head); err != nil {
		return err
	}
	m := s.byMethod[head.Method]
	if m == nil {
		return fmt.Errorf("hub: unknown method %q", head.Method)
	}
	payload, err := m.Request(s, request.ID, head.Method, request.Request)
	return s.answer(request.ID, head.Method, payload, err)
}

// answer traduce lo que devuelve un módulo (Request o Done).
func (s *Session) answer(id uint32, method string, payload any, err error) error {
	if remote, ok := payload.(*module.Remote); ok && err == nil {
		if err = s.Ask(id, method, remote); err == nil {
			return nil
		}
	}
	var failure *module.Error
	switch {
	case errors.Is(err, module.ErrLater):
		return nil
	case errors.As(err, &failure):
		section := failure.Section
		if section == "" {
			section = sectionOf(method)
		}
		if section != "" {
			s.observed.Note(section, failure)
		}
		return s.write(module.Failure(id, failure))
	case err != nil:
		return err
	}
	return s.write(module.Response(id, method, payload))
}

// sectionOf es la sección de Diagnóstico de los fallos de un método cuyo módulo
// no la dice: las pantallas que en Rust responden con respond(). Las demás no
// dejan rastro.
func sectionOf(method string) string {
	screen, _, _ := strings.Cut(method, ".")
	switch screen {
	case "account", "analysis", "draft", "mail", "pilot", "report", "testing", "triage":
		return "services"
	case "diagnostics":
		return "privacy"
	}
	return ""
}

// Ask implementa [module.Host].
func (s *Session) Ask(id uint32, method string, r *module.Remote) error {
	kind := r.Kind
	if kind == "" {
		kind = method
	}
	if _, used := s.accepted[id]; used || id == backgroundID || s.abandoned[id] {
		return module.ErrBusy
	}
	if _, used := s.remotes[id]; used {
		return module.ErrBusy
	}
	for _, other := range s.remotes {
		if other.kind == kind {
			return module.ErrBusy
		}
	}
	now := s.now()
	if err := s.core.Request(id, r.Command, now); err != nil {
		return err
	}
	s.remotes[id] = pending{kind: kind, method: method, done: r.Done}
	s.accepted[id] = now
	if r.Deferred {
		s.deferred, s.deferring = id, true
	}
	return nil
}

func (s *Session) serviceReply(id uint32, reply any, failed error) error {
	remote, known := s.remotes[id]
	delete(s.remotes, id)
	if s.abandoned[id] {
		delete(s.abandoned, id)
		delete(s.accepted, id)
		return nil
	}
	if !known {
		return nil
	}
	if remote.background != nil {
		return remote.background(s, reply, failed)
	}
	payload, err := remote.done(s, reply, failed)
	if next, ok := payload.(*module.Remote); ok && err == nil {
		accepted, waiting := s.accepted[id]
		if !waiting {
			err = module.ErrRejected
		} else if err = s.core.Continue(id, next.Command, accepted); err == nil {
			s.remotes[id] = pending{kind: remote.kind, method: remote.method, done: next.Done}
			s.deferred, s.deferring = id, true
			return nil
		}
		payload = nil
	}
	// Solo una petición con plazo puede quedarse sin respuesta aquí.
	if errors.Is(err, module.ErrLater) {
		if s.deferring && s.deferred == id {
			return nil
		}
		payload, err = nil, module.ErrRejected
	}
	if s.deferring && s.deferred == id {
		s.deferring = false
	}
	delete(s.accepted, id)
	// Los fallos de una respuesta de servicios se anotan como tales.
	var failure *module.Error
	if errors.As(err, &failure) && failure.Section == "" {
		err = failure.In("services")
	}
	return s.answer(id, remote.method, payload, err)
}

func (s *Session) cancelDeferred() error {
	if !s.deferring {
		return nil
	}
	id := s.deferred
	s.deferring = false
	// La operación sigue reservada hasta que se retire su respuesta abandonada.
	s.core.Cancel(id)
	s.abandoned[id] = true
	delete(s.accepted, id)
	s.observed.Note("services", module.ErrCoreUnavailable)
	return s.write(module.Failure(id, module.ErrCoreUnavailable))
}

func (s *Session) expireDeferred(now time.Time) error {
	if s.deferring && (s.current.Services != module.Connected ||
		now.Sub(s.accepted[s.deferred]) >= module.RequestTimeoutMs*time.Millisecond) {
		return s.cancelDeferred()
	}
	return nil
}

// sourceConnected: Session llega de los derechos y el resto de las fotos: basta una.
func (s *Session) sourceConnected(now time.Time) bool {
	// Siempre se pregunta: el enlace de fotos nota así su propio silencio.
	return s.core.SourceConnected(now) || s.current.Session
}

// SettleClose: la X gana su código cuando se resuelve, no cuando se pulsa (#2935).
func (s *Session) SettleClose(now time.Time) {
	if s.closing == module.CloseWindow {
		s.exitCode = closeCode(module.CloseWindow, s.sourceConnected(now))
	}
}

// CancelPending contesta lo que ya no llegará, antes de soltar la interfaz.
func (s *Session) CancelPending() error {
	var errs []error
	for _, c := range s.closers {
		errs = append(errs, c.Closing(s))
	}
	return errors.Join(append(errs, s.cancelDeferred())...)
}

func (s *Session) requestClose(reason module.CloseReason, now time.Time) error {
	// Otra X con la primera sin contestar se repite: la interfaz deja de esperar
	// a lo que le quedaba pendiente. El cierre ya fijado no cambia.
	if reason == module.CloseWindow && s.closing == reason {
		return s.sendClose(reason)
	}
	if !closeCanAdvance(s.closing, reason) {
		return nil
	}
	// Antes de escribir nada, para que una interfaz que ya se va no cambie un
	// cierre por carrera. El de la X es provisional hasta SettleClose.
	s.exitCode = closeCode(reason, s.sourceConnected(now))
	if err := s.CancelPending(); err != nil {
		return err
	}
	s.closing, s.closingAt = reason, now
	return s.sendClose(reason)
}

func (s *Session) sendClose(reason module.CloseReason) error {
	return s.Send("closeRequested", struct {
		Reason module.CloseReason `json:"reason"`
	}{reason})
}

// Lo que sigue implementa module.Host.

func (s *Session) Status() module.CoreStatus { return s.current }
func (s *Session) Policy() any               { return s.core.Policy() }
func (s *Session) AccountObservation() any   { return s.core.AccountObservation() }
func (s *Session) Core() any                 { return s.core }
func (s *Session) Now() time.Time            { return s.now() }
func (s *Session) Observed() *module.Observed {
	return &s.observed
}
func (s *Session) Subscribed(topic string) bool { return s.subscriptions[topic] }
func (s *Session) Emit(topic string, payload any) error {
	return s.write(module.Event(topic, payload))
}
func (s *Session) Send(kind string, payload any) error {
	return s.write(module.Tagged("kind", kind, payload))
}
func (s *Session) Reply(id uint32, method string, payload any, err error) error {
	return s.answer(id, method, payload, err)
}
func (s *Session) RequestClose(reason module.CloseReason) error {
	return s.requestClose(reason, s.now())
}

// Closing implementa [module.Host].
func (s *Session) Closing() bool { return s.closing != "" }

// Handshaken dice si la interfaz ya ha saludado; el Calendario lo espera.
func (s *Session) Handshaken() bool { return s.handshaken }

func (s *Session) Background(command any, done func(module.Host, any, error) error) error {
	if _, busy := s.remotes[backgroundID]; busy {
		return module.ErrBusy
	}
	if err := s.core.Background(backgroundID, command); err != nil {
		return err
	}
	s.remotes[backgroundID] = pending{background: done}
	return nil
}
func (s *Session) Post(f func(module.Host) error) {
	select {
	case s.posted <- f:
	case <-s.done:
	}
}

var _ module.Host = (*Session)(nil)
