// Supervisor de servicios: dueño del proceso auxiliar; el Hub solo usa IPC.

package runtimeservice

import (
	"errors"
	"io"
	"log"
	"sync"
	"time"

	"golang.org/x/sys/windows"

	"vantare/core/internal/guard"
	"vantare/core/internal/ipc"
	"vantare/core/internal/ipc/pipe"
	"vantare/core/internal/services"
	"vantare/core/internal/services/outcome"
)

const (
	// Hasta cuándo un OAuth abandonado retiene los servicios en carrera (#1464).
	signInWindow   = 10 * time.Minute
	purchaseWindow = 10 * time.Minute
	hubTimeout     = 5 * time.Minute
	// Lo que entrar en pista espera a una renovación en vuelo: el servidor puede
	// haber rotado ya el token y cortarla lo perdería.
	renewalGrace = 30 * time.Second
)

// ServicesPipeName es la tubería del Hub para la de fotos.
func ServicesPipeName(photo string) string { return photo + "-hub-services" }

// Helper es el cliente del proceso vantare-services (services/process.rs).
type Helper interface {
	Running() bool
	// Request devuelve *HelperError.
	Request(ipc.ServicesCommand) (ipc.ServicesReply, error)
	// Cancel interrumpe la E/S en curso desde otra goroutine.
	Cancel()
	// Close mata y recoge el proceso: jamás huérfano.
	Close()
	SetBackground() error
}

// HelperError es un fallo del canal. Reconnect: se cayó el transporte y basta
// con arrancar otro auxiliar antes de enviar la orden.
type HelperError struct {
	Reconnect           bool
	Message, Diagnostic string
}

func (e *HelperError) Error() string { return e.Message }

// ServicesOptions son las del supervisor.
type ServicesOptions struct {
	Binary, Hub, Root string
	Core              ipc.CoreLink
	// StartHelper arranca el auxiliar gestionado; su error se enseña al usuario.
	// nil = el proceso Binary de verdad.
	StartHelper func(binary, root string, core ipc.CoreLink) (Helper, error)
	// ReadPolicy pide al núcleo la política vigente.
	ReadPolicy func(core ipc.CoreLink, stop *pipe.Event) (ipc.Policy, error)
	// Accept decide qué proceso puede ser el Hub; nil = la imagen de Hub.
	Accept func(peer pipe.Peer, hub string) bool

	now  func() time.Time
	wall func() (uint64, error)
}

type supervisorState struct {
	client        Helper
	renewal       renewal
	notice        *ipc.LicenseNotice
	connected     bool
	coreRetryAt   time.Time
	purchaseUntil time.Time
}

func (s *supervisorState) origin(now time.Time) renewalOrigin {
	if now.Before(s.purchaseUntil) {
		return originPurchase
	}
	return originAutomatic
}

// ServicesHost atiende al Hub y vigila la renovación. Cumple supervisor.Worker.
type ServicesHost struct {
	options ServicesOptions
	stop    *pipe.Event
	stopped chan struct{}
	closing sync.Once

	mu    sync.Mutex // protege state; las órdenes remotas lo retienen
	state supervisorState

	admission   sync.Mutex // protege signingUntil
	signedUntil time.Time

	cancelMu      sync.Mutex // protege inflight y renewingSince
	inflight      Helper
	renewingSince time.Time

	workers sync.WaitGroup
	done    chan struct{}
}

func newServicesHost(options ServicesOptions) *ServicesHost {
	if options.StartHelper == nil {
		options.StartHelper = startProcessHelper
	}
	if options.now == nil {
		options.now = time.Now
	}
	if options.wall == nil {
		options.wall = ipc.WallMS
	}
	if options.Accept == nil {
		options.Accept = pipe.Peer.IsImage
	}
	return &ServicesHost{options: options, stopped: make(chan struct{}), done: make(chan struct{})}
}

// StartServicesHost abre la tubería del Hub y arranca sus dos goroutines.
func StartServicesHost(photo string, options ServicesOptions) (*ServicesHost, error) {
	h := newServicesHost(options)
	stop, err := pipe.NewEvent()
	if err != nil {
		return nil, err
	}
	listener, err := pipe.NewListener(ServicesPipeName(photo), stop, hubTimeout)
	var first *pipe.Pipe
	if err == nil {
		first, err = listener.Instance()
	}
	if err != nil {
		stop.Close()
		return nil, err
	}
	h.stop = stop
	h.workers.Add(2)
	guard.Go("vigilante del juego", h.watchGame)
	guard.Go("tubería de servicios", func() { h.listen(listener, first) })
	guard.Go("cierre de servicios", func() {
		h.workers.Wait()
		close(h.done)
	})
	return h, nil
}

// RequestShutdown inicia el cierre sin E/S ni esperas. Se puede repetir: cubre
// una petición que publique su cancelación tarde.
func (h *ServicesHost) RequestShutdown() {
	h.closing.Do(func() {
		h.stop.Set()
		close(h.stopped)
	})
	if h.cancelMu.TryLock() {
		if h.inflight != nil {
			h.inflight.Cancel()
		}
		h.cancelMu.Unlock()
	}
}

// PollShutdown no espera: dice si las goroutines ya terminaron.
func (h *ServicesHost) PollShutdown() (bool, error) {
	h.RequestShutdown()
	select {
	case <-h.done:
		return true, nil
	default:
		return false, nil
	}
}

// ForceOnExit corta lo que quede en vuelo; el proceso está saliendo.
func (h *ServicesHost) ForceOnExit() { h.RequestShutdown() }

// Close espera el cierre completo del auxiliar.
func (h *ServicesHost) Close() {
	h.RequestShutdown()
	<-h.done
	h.stop.Close()
}

func (h *ServicesHost) signingIn() bool {
	h.admission.Lock()
	defer h.admission.Unlock()
	return h.options.now().Before(h.signedUntil)
}

func (h *ServicesHost) setSigningIn(active bool) {
	h.admission.Lock()
	defer h.admission.Unlock()
	h.signedUntil = time.Time{}
	if active {
		h.signedUntil = h.options.now().Add(signInWindow)
	}
}

func (h *ServicesHost) setInflight(helper Helper) {
	h.cancelMu.Lock()
	defer h.cancelMu.Unlock()
	h.inflight = helper
}

// closesForGame: huella mínima en carrera, salvo que cerrar deje sin acceso.
func closesForGame(policy ipc.Policy, signingIn bool) bool {
	return policy.Live && policy.State.PermitsAccess() && !signingIn
}

func accessCommand(command ipc.ServicesCommand) bool {
	switch command.Command {
	case ipc.ServicesCommandStatus, ipc.ServicesCommandAccountBegin, ipc.ServicesCommandAccountCancel,
		ipc.ServicesCommandAccountEmail, ipc.ServicesCommandAccountPoll, ipc.ServicesCommandAccountRenew,
		ipc.ServicesCommandLicenseRenew, ipc.ServicesCommandLicenseRenewAutomatic, ipc.ServicesCommandDeviceReset:
		return true
	}
	return false
}

// helperAllowed: una observación autenticada del núcleo basta para cerrar sesión
// y recuperar; arrancar el auxiliar no concede derechos.
func helperAllowed(policy ipc.Policy, command ipc.ServicesCommand) bool {
	return command.Command == ipc.ServicesCommandLogout || accessCommand(command) || policy.Current()
}

func failure(message string) ipc.ServicesReply {
	return ipc.ServicesReply{Result: ipc.ServicesReplyError, Message: message}
}

func command(name string) ipc.ServicesCommand { return ipc.ServicesCommand{Command: name} }

func (h *ServicesHost) listen(listener *pipe.Listener, first *pipe.Pipe) {
	defer h.workers.Done()
	defer func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		h.finish()
	}()
	client := first
	// La instancia pendiente se suelta al cerrar y también si algo entra en pánico.
	defer func() {
		if client != nil {
			client.Close()
		}
	}()
	for ; ; client = nil {
		if h.stop.IsSet() {
			return
		}
		if client == nil {
			var err error
			if client, err = listener.Instance(); err != nil {
				return
			}
		}
		if client.Accept() != nil {
			client.Close()
			continue
		}
		if peer, err := client.ClientPeer(); err != nil || !h.options.Accept(peer, h.options.Hub) {
			client.Close()
			continue
		}
		if err := h.serve(client); err != nil && !h.stop.IsSet() {
			// No imprimir nonce, órdenes ni datos del Hub.
			log.Printf("vantare: canal de servicios cerrado: %v", err)
		}
		client.Close()
		h.setSigningIn(false)
		h.disconnect()
	}
}

// readRequest: fin antes de la siguiente trama es desconexión (io.EOF); una
// trama truncada es un error.
func readRequest(r io.Reader) (ipc.ServicesRequest, error) {
	var first [1]byte
	if _, err := io.ReadFull(r, first[:]); err != nil {
		if errors.Is(err, windows.ERROR_CONNECTION_ABORTED) || errors.Is(err, windows.ERROR_NO_DATA) {
			err = io.EOF
		}
		return ipc.ServicesRequest{}, err
	}
	request, err := ipc.ServicesRead[ipc.ServicesRequest](io.MultiReader(&oneByte{first[0], false}, r))
	if err == io.EOF {
		err = io.ErrUnexpectedEOF
	}
	return request, err
}

type oneByte struct {
	b    byte
	done bool
}

func (o *oneByte) Read(p []byte) (int, error) {
	if o.done || len(p) == 0 {
		return 0, io.EOF
	}
	p[0], o.done = o.b, true
	return 1, nil
}

var errDenied = errors.New("petición no autorizada")

// serve atiende una conexión del Hub: nonce propio y secuencia estricta.
func (h *ServicesHost) serve(client io.ReadWriter) error {
	nonce, err := services.RandomID()
	if err != nil {
		return errors.New("bootstrap no disponible")
	}
	if err := ipc.ServicesWrite(client, ipc.SupervisorHello{Version: ipc.ServicesVersion, Nonce: nonce}); err != nil {
		return err
	}
	h.mu.Lock()
	h.state.connected = true
	h.mu.Unlock()
	for sequence := uint64(0); !h.stop.IsSet(); {
		request, err := readRequest(client)
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		if request.Version != ipc.ServicesVersion || request.Nonce != nonce || request.Sequence != sequence+1 {
			return errDenied
		}
		sequence = request.Sequence
		closed := request.Command.Command == ipc.ServicesCommandShutdown
		// Proteger la admisión antes de esperar al estado que retiene el
		// temporizador de juego.
		if accessCommand(request.Command) && request.Command.Command != ipc.ServicesCommandLicenseRenewAutomatic {
			h.setSigningIn(true)
		}
		reply := h.request(request.Command)
		if err := ipc.ServicesWrite(client, ipc.ServicesResponse{Version: ipc.ServicesVersion, Sequence: sequence, Reply: reply}); err != nil {
			return err
		}
		if closed {
			break
		}
	}
	return nil
}

// disconnect cierra el auxiliar al irse el Hub.
func (h *ServicesHost) disconnect() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.state.connected = false
	h.finish()
}

// request atiende una orden; un pánico no deja h.mu tomado.
func (h *ServicesHost) request(cmd ipc.ServicesCommand) ipc.ServicesReply {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.handle(cmd)
}

// handle atiende una orden del Hub con h.mu tomado.
func (h *ServicesHost) handle(cmd ipc.ServicesCommand) ipc.ServicesReply {
	if cmd.Command != ipc.ServicesCommandLicenseRenewAutomatic {
		return h.handleWith(cmd, h.serveCommand)
	}
	// Es la petición admitida del servidor, no el temporizador concurrente.
	defer h.setSigningIn(false)
	policy, err := h.options.ReadPolicy(h.options.Core, h.stop)
	wall, wallErr := h.options.wall()
	if err != nil || wallErr != nil {
		return failure("núcleo de derechos no disponible")
	}
	now := h.options.now()
	// Solo una operación permitida en carrera se protege del cierre por juego.
	if policy.Live && liveAllowed(policy, wall, h.state.origin(now)) {
		h.setSigningIn(true)
	}
	reply, ran := h.runRenewal(policy, wall, now, h.serveCommand)
	if !ran {
		reply = h.serveCommand(command(ipc.ServicesCommandLicenseStatus))
	}
	if policy.Live {
		h.finish()
	}
	return reply
}

type dispatcher func(ipc.ServicesCommand) ipc.ServicesReply

// handleWith aplica a la orden y a su respuesta las reglas de cadencia, avisos y
// admisión.
func (h *ServicesHost) handleWith(cmd ipc.ServicesCommand, dispatch dispatcher) ipc.ServicesReply {
	s := &h.state
	name := cmd.Command
	renewing := name == ipc.ServicesCommandLicenseRenew || name == ipc.ServicesCommandLicenseRenewAutomatic
	if name == ipc.ServicesCommandLogout || name == ipc.ServicesCommandAccountBegin ||
		(name == ipc.ServicesCommandAccountEmail && cmd.Action.Action == ipc.EmailActionBegin) {
		s.renewal, s.purchaseUntil = renewal{}, time.Time{}
	}
	if name == ipc.ServicesCommandDeviceReset || name == ipc.ServicesCommandPurchase {
		s.renewal.userRecovery()
	}
	if renewing {
		s.renewal.lastAttempt = h.options.now()
	}
	confirmingLogin := (name == ipc.ServicesCommandAccountPoll &&
		(s.renewal.session == ipc.AccountSessionPending || s.renewal.session == ipc.AccountSessionNeedsSignIn)) ||
		(name == ipc.ServicesCommandAccountEmail && cmd.Action.Action != ipc.EmailActionCancel)
	reply := dispatch(cmd)
	if name == ipc.ServicesCommandPurchase && reply.Result == ipc.ServicesReplyCheckout {
		s.purchaseUntil = h.options.now().Add(purchaseWindow)
	}
	s.renewal.observe(&reply)
	account := reply.Result == ipc.ServicesReplyAccount && reply.Error == nil
	switch {
	case account && reply.AccountSession == ipc.AccountSessionSignedOut:
		s.notice = nil
	case confirmingLogin && account && reply.AccountSession == ipc.AccountSessionSignedIn:
		s.notice = nil
		s.renewal.confirmedLogin()
	}
	if renewing {
		s.renewal.completed(outcome.Reply(reply).Renewal, h.options.now())
	}
	if name == ipc.ServicesCommandLicenseRenew || name == ipc.ServicesCommandDeviceReset {
		s.rememberNotice(reply)
	}
	if name == ipc.ServicesCommandDeviceReset && reply.Result == ipc.ServicesReplyLicense {
		s.notice = nil
	}
	if accessCommand(cmd) {
		// OAuth esperando callback o correo esperando una acción: conservar.
		pending := reply.Result == ipc.ServicesReplyAccount && reply.AccountSession == ipc.AccountSessionPending
		if reply.Result == ipc.ServicesReplyEmail {
			switch reply.Stage {
			case ipc.EmailStageCode, ipc.EmailStageNewPassword, ipc.EmailStageConsent, ipc.EmailStageAuthorizing:
				pending = true
			}
		}
		h.setSigningIn(pending)
	}
	return reply
}

// serveCommand lleva la orden al auxiliar si el núcleo y el juego lo permiten.
func (h *ServicesHost) serveCommand(cmd ipc.ServicesCommand) ipc.ServicesReply {
	s := &h.state
	if cmd.Command == ipc.ServicesCommandShutdown {
		h.finish()
		return ipc.ServicesReply{Result: ipc.ServicesReplyClosed}
	}
	policy, err := h.options.ReadPolicy(h.options.Core, h.stop)
	switch {
	case err == nil && cmd.Command == ipc.ServicesCommandLicenseStatus:
		// El pulso entrega también revocación y caducidad explícitas.
		reply := ipc.ServicesReply{Result: ipc.ServicesReplyLicenseStatus, Notice: s.notice, Policy: policy}
		if session := s.renewal.session; session != "" {
			reply.Session = &session
		}
		return reply
	case err == nil && cmd.Command == ipc.ServicesCommandProbe:
		message, ok := outcome.PolicyMessage(policy)
		if !ok {
			message = "Política vigente del núcleo"
		}
		return ipc.ServicesReply{Result: ipc.ServicesReplyLicense, Policy: policy, Message: message}
	case err == nil && helperAllowed(policy, cmd):
	case errors.As(err, new(ipc.VersionMismatch)):
		h.finish()
		return failure(ipc.VersionErrorMessage)
	default:
		h.finish()
		return failure("núcleo de derechos no disponible")
	}
	automatic := cmd.Command == ipc.ServicesCommandLicenseRenewAutomatic
	wall, wallErr := h.options.wall()
	liveRenewal := policy.Live && automatic && wallErr == nil &&
		liveAllowed(policy, wall, s.origin(h.options.now()))
	if (policy.Live && automatic && !liveRenewal) ||
		(closesForGame(policy, accessCommand(cmd) && h.signingIn()) && !automatic) {
		h.finish()
		return failure("servicios cerrados durante el juego")
	}
	if s.client != nil && !s.client.Running() {
		h.drop()
	}
	if s.client != nil {
		background(s.client, policy.Live)
		// Sondeo local y sin efectos antes de una acción que puede mutar.
		if _, err := s.client.Request(command(ipc.ServicesCommandStatus)); err != nil {
			h.drop()
			var failed *HelperError
			if !errors.As(err, &failed) {
				return failure(err.Error())
			}
			if !failed.Reconnect {
				log.Print(failed.Diagnostic)
				return failure(failed.Message)
			}
		}
	}
	if s.client == nil {
		client, err := h.options.StartHelper(h.options.Binary, h.options.Root, h.options.Core)
		if err != nil {
			return failure(err.Error())
		}
		background(client, policy.Live)
		h.setInflight(client)
		s.client = client
	}
	reply := h.dispatch(cmd)
	renewing := automatic || cmd.Command == ipc.ServicesCommandLicenseRenew
	if renewing && reply.Result != ipc.ServicesReplyError {
		// La renovación puede cambiar la sesión aunque falle: se lee de
		// services, nunca se deduce de un error de licencia.
		account := h.dispatch(command(ipc.ServicesCommandAccountPoll))
		s.renewal.observe(&account)
	}
	return reply
}

func (h *ServicesHost) dispatch(cmd ipc.ServicesCommand) ipc.ServicesReply {
	if client := h.state.client; client != nil {
		if renews(cmd) {
			h.setRenewing(h.options.now())
			defer h.setRenewing(time.Time{})
		}
		reply, err := client.Request(cmd)
		if err == nil {
			return reply
		}
		var failed *HelperError
		if errors.As(err, &failed) {
			log.Print(failed.Diagnostic)
		}
	}
	h.drop()
	return failure("servicios desconectados; operación sin reintento automático")
}

// renews: órdenes que pueden rotar el token o emitir la credencial.
func renews(cmd ipc.ServicesCommand) bool {
	switch cmd.Command {
	case ipc.ServicesCommandAccountEmail, ipc.ServicesCommandAccountPoll, ipc.ServicesCommandAccountRenew,
		ipc.ServicesCommandLicenseRenew, ipc.ServicesCommandLicenseRenewAutomatic, ipc.ServicesCommandDeviceReset:
		return true
	}
	return false
}

func (h *ServicesHost) setRenewing(since time.Time) {
	h.cancelMu.Lock()
	defer h.cancelMu.Unlock()
	h.renewingSince = since
}

func background(helper Helper, live bool) {
	if live && helper.SetBackground() != nil {
		log.Print("services-priority-unavailable")
	}
}

// runRenewal reserva un intento automático y lo despacha; false si no toca.
func (h *ServicesHost) runRenewal(policy ipc.Policy, wall uint64, now time.Time, dispatch dispatcher) (ipc.ServicesReply, bool) {
	s := &h.state
	if s.renewal.claim(policy, wall, now, s.origin(now)) != "" {
		return ipc.ServicesReply{}, false
	}
	reply := dispatch(command(ipc.ServicesCommandLicenseRenewAutomatic))
	// Se clasifica con el reloj del ACK del núcleo, no el de antes del HTTP.
	result := outcome.Reply(reply).Renewal
	s.renewal.completed(result, h.options.now())
	log.Printf("license-auto-result=%s", result)
	s.rememberNotice(reply)
	return reply, true
}

// rememberNotice: leer o perder una respuesta no consume el último resultado
// accionable; solo una renovación verificada lo sustituye.
func (s *supervisorState) rememberNotice(reply ipc.ServicesReply) {
	switch reply.Result {
	case ipc.ServicesReplyDeviceLimit:
		s.notice = outcome.NoticeAfter(s.notice, ipc.LicenseNotice{Kind: ipc.LicenseNoticeDeviceLimit, Message: reply.Message})
	case ipc.ServicesReplyLicenseFailure:
		s.notice = outcome.NoticeAfter(s.notice, ipc.LicenseNotice{Kind: ipc.LicenseNoticeFailure, Outcome: reply.Outcome, Message: reply.Message})
	case ipc.ServicesReplyLicense:
		if outcome.Reply(reply).Renewal == ipc.RenewalOutcomeVerified {
			s.notice = nil
		}
	}
}

// drop retira el auxiliar de inflight antes de cerrarlo: Cancel nunca alcanza a
// uno cerrado. h.mu tomado.
func (h *ServicesHost) drop() {
	if h.state.client != nil {
		h.setInflight(nil)
		h.state.client.Close()
		h.state.client = nil
	}
}

// finish cierra el auxiliar con su despedida; h.mu tomado.
func (h *ServicesHost) finish() {
	if h.state.client != nil {
		_, _ = h.state.client.Request(command(ipc.ServicesCommandShutdown))
		h.drop()
	}
}

// finishForGame: la decisión de juego puede preceder a una petición de acceso.
// La cancelación se protege con el candado de admisión y se revisa otra vez con
// el estado tomado.
func (h *ServicesHost) finishForGame() bool {
	if !h.mu.TryLock() {
		h.admission.Lock()
		if h.options.now().Before(h.signedUntil) {
			h.admission.Unlock()
			return false
		}
		// Una admisión de acceso no puede correr contra esta cancelación; las
		// demás operaciones remotas paran al entrar en juego.
		h.cancelMu.Lock()
		if !h.renewingSince.IsZero() && h.options.now().Sub(h.renewingSince) < renewalGrace {
			h.cancelMu.Unlock()
			h.admission.Unlock()
			return false // el siguiente tic lo vuelve a intentar
		}
		if h.inflight != nil {
			h.inflight.Cancel()
		}
		h.cancelMu.Unlock()
		h.admission.Unlock()
		h.mu.Lock()
	}
	defer h.mu.Unlock()
	if h.signingIn() {
		return false
	}
	h.finish()
	return true
}

func (h *ServicesHost) watchGame() {
	defer h.workers.Done()
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-h.stopped:
			return
		case <-ticker.C:
			h.tick()
		}
	}
}

// tick es una vuelta del temporizador de juego y renovación.
func (h *ServicesHost) tick() {
	now := h.options.now()
	if !h.mu.TryLock() {
		return
	}
	s := &h.state
	check := (s.client != nil || s.renewal.signedIn()) && !now.Before(s.coreRetryAt) &&
		s.renewal.shouldCheck(s.connected, now)
	if check {
		s.renewal.lastCheck = now
	}
	h.mu.Unlock()
	if !check {
		return
	}
	policy, err := h.options.ReadPolicy(h.options.Core, h.stop)
	if h.mu.TryLock() {
		s.coreRetryAt = time.Time{}
		if err != nil {
			s.coreRetryAt = now.Add(30 * time.Second)
		}
		h.mu.Unlock()
	}
	if err != nil {
		log.Printf("license-auto-core-unavailable: %v", err)
		return
	}
	wall, err := h.options.wall()
	if err != nil {
		log.Print("license-auto-wall-unavailable")
		return
	}
	if policy.Current() && closesForGame(policy, h.signingIn()) {
		if h.mu.TryLock() {
			allowed := liveAllowed(policy, wall, s.origin(now))
			h.mu.Unlock()
			if !allowed {
				h.finishForGame()
				return
			}
		} else {
			h.finishForGame()
			return
		}
	}
	if !h.mu.TryLock() {
		return
	}
	defer h.mu.Unlock()
	s.renewal.lastCheck = now
	// El temporizador nunca borra la admisión que puso una petición concurrente.
	h.runRenewal(policy, wall, now, h.serveCommand)
	if !s.connected || policy.Live {
		h.finish()
	}
}
