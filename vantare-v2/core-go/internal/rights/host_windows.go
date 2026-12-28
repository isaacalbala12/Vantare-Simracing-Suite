package rights

import (
	"crypto/subtle"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"sync"
	"time"

	"golang.org/x/sys/windows"

	"vantare/core/internal/domain"
	"vantare/core/internal/guard"
	"vantare/core/internal/ipc"
	"vantare/core/internal/ipc/pipe"
	"vantare/core/internal/license"
	"vantare/core/internal/services"
	"vantare/core/internal/services/outcome"
)

type Options struct {
	Root        string
	Keys        string
	Devices     Devices
	Epoch       uint64
	Nonce       string
	RecordUsage func(simulator string)
}

type observed struct {
	view
	entry time.Time
}

type Host struct {
	owner     *Owner
	policy    ipc.Policy
	session   uint64
	inSession bool
	stateMu   sync.Mutex
	commandMu sync.Mutex // una orden que escribe cada vez
	broken    *Owner     // el dueño retirado tras un pánico; solo falta cerrarlo
	opening   bool       // el almacén no se pudo abrir y se sigue intentando
	revoked   bool       // tras un pánico no se vuelve a abrir
	logout    bool       // revocación recibida con el almacén sin abrir
	// revokedAt es la revisión publicada al revocar: una renovación pedida antes
	// de ella no entra.
	revokedAt uint64
	latest    observed
	latestMu  sync.RWMutex
	nonce     []byte
	start     time.Time
	stop      *pipe.Event
	done      sync.WaitGroup
	closeOnce sync.Once
	closeErr  error
}

var (
	buildChannel    string
	buildPublicKeys string
)

func Production(photo string, epoch uint64, nonce, engineer string, recordUsage func(string)) (*Host, error) {
	root, err := ipc.RootFromEnv()
	if err != nil {
		return nil, err
	}
	channel := buildChannel
	switch channel {
	case "nightly", "testers", "master", "beta":
	default:
		channel = "unknown"
	}
	var devices Devices
	if buildPublicKeys != "" {
		devices.Legacy, err = license.LegacyFingerprint()
		if err != nil {
			fmt.Fprintln(os.Stderr, "núcleo: identidad legacy no disponible:", err)
		}
	}
	image, err := os.Executable()
	if err != nil {
		return nil, err
	}
	return Start(photo, Options{
		Root: filepath.Join(root.Rights(), channel), Keys: buildPublicKeys, Devices: devices, Epoch: epoch, Nonce: nonce, RecordUsage: recordUsage,
	}, consumers(filepath.Dir(image), engineer))
}

// consumers admits processes by their image beside the core: only the services
// helper may change rights; overlays, Hub and Engineer only read them.
func consumers(dir, engineer string) func(pipe.Peer, bool) bool {
	helper := filepath.Join(dir, "vantare-services.exe")
	readers := []string{helper, filepath.Join(dir, "vantare-overlays.exe"), filepath.Join(dir, "vantare-overlays-rune.exe"),
		filepath.Join(dir, "vantare-relativo.exe"), filepath.Join(dir, "vantare-motor-overlays.exe"), filepath.Join(dir, "vantare-hub.exe"), filepath.Join(dir, "vantare.exe"), engineer}
	return func(peer pipe.Peer, mutate bool) bool {
		if mutate {
			return peer.IsImage(helper)
		}
		return peer.IsAny(readers...)
	}
}

func Start(photo string, options Options, accept func(pipe.Peer, bool) bool) (*Host, error) {
	if accept == nil {
		return nil, services.ErrUnconfigured
	}
	err := error(services.ErrUnconfigured)
	var owner *Owner
	if options.Keys != "" {
		owner, err = OpenOwner(options.Root, options.Keys, options.Devices, options.Epoch, WallNow())
	}
	// Sin claves no hay nada que reintentar; lo demás puede ser pasajero.
	retry := err != nil && err != services.ErrUnconfigured
	kind := ipc.AccessStateUnavailable
	if err == services.ErrUnconfigured {
		kind = ipc.AccessStateUnconfigured
	}
	policy := ipc.Denied(ipc.AccessState{Kind: kind})
	policy.Epoch = options.Epoch
	if err != nil {
		message := err.Error()
		policy.Error = &message
	}
	started := false
	defer func() {
		if !started && owner != nil {
			_ = owner.Close()
		}
	}()
	stop, err := pipe.NewEvent()
	if err != nil {
		return nil, err
	}
	defer func() {
		if !started {
			_ = stop.Close()
		}
	}()
	listener, err := pipe.NewListener(ipc.PipeName(photo), stop, pipe.IOTimeout)
	if err != nil {
		return nil, err
	}
	first, err := listener.Instance()
	if err != nil {
		return nil, err
	}
	initial := domain.DefaultSnapshot()
	h := &Host{owner: owner, policy: policy, latest: observed{view: viewOf(&initial)}, nonce: []byte(options.Nonce),
		start: time.Now(), stop: stop}
	if owner != nil {
		owner.disk, owner.state = newWriter(), &h.stateMu
	} else if retry {
		h.opening = true
		h.done.Go(func() {
			defer guard.Catch("apertura de derechos", nil)
			h.reopen(options)
		})
	}
	// El registro de uso escribe en disco: fuera del reloj de la política.
	uses := make(chan string, 4)
	h.done.Go(func() {
		defer guard.Catch("registro de uso", nil)
		for simulator := range uses {
			if options.RecordUsage != nil {
				options.RecordUsage(simulator)
			}
		}
	})
	h.done.Go(func() {
		defer guard.Catch("reloj de derechos", nil)
		var done bool
		defer h.revokeUnless(&done)
		h.runTimer(uses)
		done = true
	})
	h.done.Go(func() {
		defer guard.Catch("servidor de derechos", nil)
		var done bool
		defer h.revokeUnless(&done)
		h.runServer(listener, first, accept)
		done = true
	})
	started = true
	return h, nil
}

// reopen reintenta abrir un almacén ocupado hasta conseguirlo, sin reiniciar el
// proceso, esperando cada vez más (hasta 2 s).
func (h *Host) reopen(options Options) {
	for wait := 250 * time.Millisecond; !h.stop.Wait(wait); wait = min(2*wait, 2*time.Second) {
		owner, err := openAt(options.Root, options.Keys, options.Devices, options.Epoch, WallNow(), time.Since(h.start), newAccountGeneration)
		if err != nil {
			continue
		}
		h.adopt(owner)
		return
	}
}

func (h *Host) adopt(owner *Owner) {
	h.stateMu.Lock()
	defer h.stateMu.Unlock()
	h.opening = false
	if h.revoked {
		_ = owner.Close()
		return
	}
	// La revisión sigue la publicada: los lectores no aceptan que retroceda.
	owner.policy.Revision = h.policy.Revision
	// Lo revocado mientras no abría se aplica antes de conceder nada.
	if h.logout {
		h.logout = false
		_ = owner.Invalidate(WallNow(), time.Since(h.start))
	}
	owner.disk, owner.state = newWriter(), &h.stateMu
	h.owner = owner
	_ = h.advance(time.Since(h.start), true)
}

// Publish copies what it needs before returning; the caller keeps its buffer.
func (h *Host) Publish(snapshot *domain.Snapshot) {
	h.latestMu.Lock()
	seen := viewOf(snapshot)
	h.latest = observed{seen, sessionEntryTime(h.latest, seen, time.Now())}
	h.latestMu.Unlock()
}

func sessionEntryTime(previous observed, seen view, now time.Time) time.Time {
	same := previous.session == seen.session
	if seen.live() {
		if same && !previous.entry.IsZero() {
			return previous.entry
		}
		return now
	}
	if same && (seen.state == domain.SourceStateStale ||
		seen.source == domain.SourceKindLive && seen.state == domain.SourceStatePaused) {
		return previous.entry
	}
	return time.Time{}
}

func (h *Host) observation() observed {
	h.latestMu.RLock()
	defer h.latestMu.RUnlock()
	return h.latest
}

func (h *Host) advance(tick time.Duration, force bool) error {
	// The observation comes first: an entry stamped after the clock was read
	// would look like one from the future.
	seen := h.observation()
	now := WallNow()
	nowMS := uint64(max(0, now.UnixMilli()))
	session, inSession := uint64(seen.session), !seen.entry.IsZero()
	live := seen.live()
	if !force && h.policy.Revision > 0 && nowMS >= h.policy.CheckedAtMs && nowMS-h.policy.CheckedAtMs < 1000 &&
		h.policy.Live == live && h.inSession == inSession && (!inSession || h.session == session) &&
		(h.owner == nil || !h.owner.denied) {
		return nil
	}
	h.session, h.inSession = session, inSession
	if h.owner == nil {
		if h.policy.Revision != math.MaxUint64 {
			h.policy.Revision++
		}
		h.policy.CheckedAtMs, h.policy.Live = nowMS, live
		return nil
	}
	// La antigüedad de la entrada se mide con el reloj monótono.
	entered := now
	if inSession {
		entered = now.Add(-max(0, time.Since(seen.entry)))
	}
	// The core has no simulator start mark, so it never confirms a saved grace.
	_, err := h.owner.advance(seen.view, nil, entered, now, tick)
	h.policy = h.owner.Policy()
	if err != nil {
		state := h.policy.State
		if !state.NeedsRecovery() {
			state = ipc.AccessState{Kind: ipc.AccessStateUnavailable}
		}
		denied := ipc.Denied(state)
		denied.Epoch, denied.Revision = h.policy.Epoch, h.policy.Revision
		denied.CheckedAtMs, denied.Live = nowMS, live
		message := err.Error()
		denied.Error = &message
		h.policy = denied
	}
	return err
}

func (h *Host) runServer(listener *pipe.Listener, first *pipe.Pipe, accept func(pipe.Peer, bool) bool) {
	var workers sync.WaitGroup
	defer workers.Wait()
	slots := make(chan struct{}, 8)
	initial := first
	defer func() {
		if initial != nil {
			_ = initial.Close()
		}
	}()
	for !h.stop.IsSet() {
		conn := initial
		initial = nil
		var err error
		if conn == nil {
			conn, err = listener.Instance()
		}
		if err != nil {
			return
		}
		if conn.Accept() != nil {
			_ = conn.Close()
			continue
		}
		select {
		case slots <- struct{}{}:
		default:
			_ = conn.Close()
			continue
		}
		peer, err := conn.ClientPeer()
		if err != nil {
			<-slots
			_ = conn.Close()
			continue
		}
		mutator := accept(peer, true)
		if !mutator && !accept(peer, false) {
			<-slots
			_ = conn.Close()
			continue
		}
		workers.Go(func() {
			defer func() { <-slots }()
			defer conn.Close()
			defer guard.Catch("orden de derechos", nil)
			var done bool
			defer h.revokeUnless(&done)
			h.serve(conn, mutator)
			done = true
		})
	}
}

var commandNotAllowed = errors.New("rights-command-not-allowed")

func (h *Host) serve(conn io.ReadWriter, mutator bool) {
	started := time.Now()
	phase, err := h.dispatch(conn, mutator)
	if err != nil {
		fmt.Fprintf(os.Stderr, "rights-channel code=%s phase=%s elapsed_ms=%d pid=%d wall_ms=%d\n",
			failureCode(err), phase, time.Since(started).Milliseconds(), os.Getpid(), ipc.NowMS())
	}
}

func (h *Host) dispatch(conn io.ReadWriter, mutator bool) (string, error) {
	request, err := ipc.ReadRequest(conn)
	if err != nil {
		var version ipc.VersionMismatch
		if errors.As(err, &version) {
			message := ipc.Unavailable
			response := ipc.ControlResponse{Version: ipc.ControlVersion, Sequence: 1,
				Policy: ipc.Denied(ipc.AccessState{Kind: ipc.AccessStateUpdateRequired}), Error: &message}
			if err := ipc.ControlWrite(conn, response); err != nil {
				return "read", err
			}
		}
		return "read", err
	}
	if request.Sequence != 1 {
		return "read", ipc.ErrInvalidData
	}
	command := request.Command.Command
	if command != ipc.ControlCommandRead && command != ipc.ControlCommandReadAccountSession &&
		(!mutator || len(h.nonce) == 0 || subtle.ConstantTimeCompare(h.nonce, []byte(request.Nonce)) != 1) {
		return "read", commandNotAllowed
	}
	// Revocar no espera a otra orden que esté escribiendo.
	if command != ipc.ControlCommandRead && command != ipc.ControlCommandReadAccountSession &&
		command != ipc.ControlCommandInvalidate {
		h.commandMu.Lock()
		defer h.commandMu.Unlock()
	}
	if command == ipc.ControlCommandReadAccountSession {
		return "read", ipc.ControlWrite(conn, h.accountResponse(request.Sequence))
	}
	return "write", ipc.ControlWrite(conn, h.execute(request))
}

func (h *Host) accountResponse(sequence uint64) ipc.AccountControlResponse {
	h.stateMu.Lock()
	defer h.stateMu.Unlock()
	response := ipc.AccountControlResponse{Version: ipc.ControlVersion, Sequence: sequence}
	if h.advance(time.Since(h.start), false) == nil && h.owner != nil {
		if generation, ok := h.owner.AccountGeneration(); ok {
			policy := h.policy
			policy.Error = nil
			response.Observation = &ipc.AccountObservation{Generation: generation, Policy: policy, Person: h.owner.AccountPerson()}
		}
	}
	return response
}

func (h *Host) execute(request ipc.ControlRequest) ipc.ControlResponse {
	command := request.Command.Command
	h.stateMu.Lock()
	defer h.stateMu.Unlock()
	err := h.apply(request.Command, time.Since(h.start))
	tick := time.Since(h.start) // la orden puede haber esperado al disco
	cachedClock := command == ipc.ControlCommandInstall && err == services.ErrClock
	force := command != ipc.ControlCommandRead
	if advanced := h.advance(tick, force); force && err == nil {
		err = advanced
	}
	response := ipc.ControlResponse{Version: ipc.ControlVersion, Sequence: request.Sequence, Policy: h.policy}
	if err != nil {
		message := responseError(err, cachedClock)
		response.Error = &message
	}
	return response
}

// revokeUnless se aplaza después de guard.Catch para correr antes: deniega sin
// esperar a que el pánico se anote en disco ni a que el cliente vea el cierre.
func (h *Host) revokeUnless(done *bool) {
	if !*done {
		h.revoke()
	}
}

// revoke deja el anfitrión denegando hasta que se reinicie: tras un pánico no se
// sabe en qué estado quedó el dueño.
func (h *Host) revoke() {
	h.stateMu.Lock()
	defer h.stateMu.Unlock()
	h.revoked = true
	if h.owner != nil {
		h.broken, h.owner = h.owner, nil
	}
	denied := ipc.Denied(ipc.AccessState{Kind: ipc.AccessStateUnavailable})
	denied.Epoch, denied.Revision = h.policy.Epoch, h.policy.Revision
	if denied.Revision != math.MaxUint64 {
		denied.Revision++
	}
	denied.CheckedAtMs, denied.Live = uint64(max(0, WallNow().UnixMilli())), h.policy.Live
	message := ipc.Unavailable
	denied.Error = &message
	h.policy = denied
}

func (h *Host) apply(command ipc.ControlCommand, tick time.Duration) error {
	if command.Command == ipc.ControlCommandRead {
		return nil
	}
	if h.owner == nil {
		if h.opening {
			if command.Command == ipc.ControlCommandInvalidate {
				h.logout = true
				denied := ipc.Denied(ipc.AccessState{Kind: ipc.AccessStateRevoked})
				denied.Epoch, denied.Revision = h.policy.Epoch, h.policy.Revision
				denied.CheckedAtMs, denied.Live = h.policy.CheckedAtMs, h.policy.Live
				if denied.Revision != math.MaxUint64 {
					denied.Revision++
				}
				h.policy, h.revokedAt = denied, denied.Revision
			}
			return services.ErrStorage // pasajero: que se reintente
		}
		return services.ErrUnconfigured
	}
	now := WallNow()
	switch command.Command {
	case ipc.ControlCommandInstall:
		return h.owner.Install(command.Credential, now, tick)
	case ipc.ControlCommandInstallOnline:
		switch {
		case command.Epoch == 0:
			return h.owner.installUnordered(command.Credential, now, tick)
		case command.Epoch != h.policy.Epoch || command.Since < h.revokedAt:
			return services.ErrStorage // pasajero: que se vuelva a pedir
		}
		return h.owner.InstallOnline(command.Credential, now, tick)
	case ipc.ControlCommandInvalidate:
		owner := h.owner
		return owner.invalidate(now, tick, func() {
			h.policy = owner.Policy()
			h.revokedAt = h.policy.Revision
		})
	default:
		return services.ErrProtocol
	}
}

func responseError(err error, cachedClock bool) string {
	switch {
	case err == services.ErrInvalidCredential:
		return ipc.InvalidCredential
	case outcome.Failure(err, outcome.Core(cachedClock)).Renewal == ipc.RenewalOutcomeDefinitive:
		return ipc.Rejected
	}
	return ipc.Unavailable
}

func failureCode(err error) string {
	var version ipc.VersionMismatch
	var timeout interface{ Timeout() bool }
	switch {
	case errors.As(err, &version):
		return services.CoreVersion.Diagnostic()
	case errors.Is(err, commandNotAllowed):
		return services.CoreCommandNotAllowed.Diagnostic()
	case errors.Is(err, ipc.ErrInvalidData):
		return services.CoreProtocol.Diagnostic()
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		return services.CoreEOF.Diagnostic()
	case errors.Is(err, windows.ERROR_BROKEN_PIPE), errors.Is(err, windows.ERROR_NO_DATA):
		return services.CorePeerGone.Diagnostic()
	case errors.Is(err, windows.ERROR_CONNECTION_ABORTED), errors.Is(err, windows.ERROR_PIPE_NOT_CONNECTED):
		return services.CoreDisconnected.Diagnostic()
	case errors.Is(err, os.ErrPermission):
		return services.CoreIdentity.Diagnostic()
	case errors.As(err, &timeout) && timeout.Timeout():
		return services.CoreTimeout.Diagnostic()
	default:
		return services.CoreTransport.Diagnostic()
	}
}

func (h *Host) runTimer(uses chan<- string) {
	defer close(uses)
	var usage usageSession
	for !h.stop.IsSet() {
		if simulator := usage.observe(h.observation().view); simulator != "" {
			select {
			case uses <- simulator:
			default: // disco parado desde hace muchas sesiones
			}
		}
		h.tick()
		if h.stop.Wait(250 * time.Millisecond) {
			return
		}
	}
}

func (h *Host) tick() {
	h.stateMu.Lock()
	defer h.stateMu.Unlock()
	_ = h.advance(time.Since(h.start), false)
}

type usageSession struct {
	epoch   uint64
	session domain.SessionID
	seen    bool
}

func (u *usageSession) observe(seen view) string {
	if !seen.live() {
		if seen.state != domain.SourceStateStale && seen.state != domain.SourceStatePaused {
			u.seen = false
		}
		return ""
	}
	if seen.simulator != "lmu" && seen.simulator != "acc" || u.seen && u.epoch == seen.epoch && u.session == seen.session {
		return ""
	}
	*u = usageSession{seen.epoch, seen.session, true}
	return seen.simulator
}

func (h *Host) Close() error {
	h.closeOnce.Do(func() {
		h.stop.Set()
		h.done.Wait()
		h.closeErr = h.stop.Close()
		clear(h.nonce)
		for _, owner := range []*Owner{h.owner, h.broken} {
			if owner != nil {
				h.closeErr = errors.Join(h.closeErr, owner.Close())
			}
		}
	})
	return h.closeErr
}
