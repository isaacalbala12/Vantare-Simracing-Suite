package rights

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"sync"
	"time"

	"vantare/core/internal/domain"
	"vantare/core/internal/ipc"
	"vantare/core/internal/license"
	"vantare/core/internal/services"
)

type Peer interface {
	IsImage(string) bool
}

type Connection interface {
	io.ReadWriteCloser
	ClientPeer() (Peer, error)
}

// Listener's Close interrupts pending accepts. Its connections use the IPC
// transport's bounded I/O and are interrupted when the listening context ends.
type Listener interface {
	Accept() (Connection, error)
	Close() error
}

type ListenFunc func(ctx context.Context, name string) (Listener, error)

type Options struct {
	Root        string
	Keys        string
	Devices     Devices
	Epoch       uint64
	Nonce       string
	Listen      ListenFunc
	RecordUsage func(simulator string)
}

type observed struct {
	snapshot *domain.Snapshot
	entry    time.Time
}

type Host struct {
	owner     *Owner
	policy    ipc.Policy
	session   uint64
	inSession bool
	stateMu   sync.Mutex
	latest    observed
	latestMu  sync.RWMutex
	nonce     []byte
	start     time.Time
	listener  Listener
	cancel    context.CancelFunc
	done      sync.WaitGroup
	closeOnce sync.Once
	closeErr  error
}

var (
	buildChannel    string
	buildPublicKeys string
)

func Production(photo string, epoch uint64, nonce, engineer string, listen ListenFunc, recordUsage func(string)) (*Host, error) {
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
	dir := filepath.Dir(image)
	helper := filepath.Join(dir, "vantare-services.exe")
	readers := [5]string{filepath.Join(dir, "vantare-overlays.exe"), filepath.Join(dir, "vantare-overlays-rune.exe"),
		filepath.Join(dir, "vantare-hub.exe"), filepath.Join(dir, "vantare.exe"), engineer}
	return Start(photo, Options{
		Root: filepath.Join(root.Rights(), channel), Keys: buildPublicKeys, Devices: devices, Epoch: epoch, Nonce: nonce, Listen: listen, RecordUsage: recordUsage,
	}, func(peer Peer, mutate bool) bool {
		if peer.IsImage(helper) {
			return true
		}
		if !mutate {
			for _, reader := range readers {
				if reader != "" && peer.IsImage(reader) {
					return true
				}
			}
		}
		return false
	})
}

func Start(photo string, options Options, accept func(Peer, bool) bool) (*Host, error) {
	if options.Listen == nil || accept == nil {
		return nil, services.ErrUnconfigured
	}
	err := error(services.ErrUnconfigured)
	var owner *Owner
	if options.Keys != "" {
		owner, err = OpenOwner(options.Root, options.Keys, options.Devices, options.Epoch, WallNow())
	}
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
	ctx, cancel := context.WithCancel(context.Background())
	listener, err := options.Listen(ctx, ipc.PipeName(photo))
	if err != nil {
		cancel()
		if owner != nil {
			_ = owner.Close()
		}
		return nil, err
	}
	initial := domain.DefaultSnapshot()
	h := &Host{owner: owner, policy: policy, latest: observed{snapshot: &initial}, nonce: []byte(options.Nonce),
		start: time.Now(), listener: listener, cancel: cancel}
	h.done.Go(func() { h.runTimer(ctx, options.RecordUsage) })
	h.done.Go(func() { h.runServer(ctx, accept) })
	return h, nil
}

func (h *Host) Publish(snapshot *domain.Snapshot) {
	h.latestMu.Lock()
	h.latest = observed{snapshot: snapshot, entry: sessionEntryTime(h.latest, snapshot, WallNow())}
	h.latestMu.Unlock()
}

func sessionEntryTime(previous observed, snapshot *domain.Snapshot, now time.Time) time.Time {
	same := previous.snapshot.State.Session.ID == snapshot.State.Session.ID
	if domain.IsLive(snapshot) {
		if same && !previous.entry.IsZero() {
			return previous.entry
		}
		return now
	}
	if same && (snapshot.State.SourceState == domain.SourceStateStale ||
		snapshot.Origin.Source.Kind == domain.SourceKindLive && snapshot.State.SourceState == domain.SourceStatePaused) {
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
	now := WallNow()
	seen := h.observation()
	nowMS := uint64(max(0, now.UnixMilli()))
	session, inSession := uint64(seen.snapshot.State.Session.ID), !seen.entry.IsZero()
	live := domain.IsLive(seen.snapshot)
	if !force && h.policy.Revision > 0 && nowMS >= h.policy.CheckedAtMs && nowMS-h.policy.CheckedAtMs < 1000 &&
		h.policy.Live == live && h.inSession == inSession && (!inSession || h.session == session) {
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
	entered := seen.entry
	if !inSession {
		entered = now
	}
	_, err := h.owner.AdvanceObservedSession(seen.snapshot, "", entered, now, tick)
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

func (h *Host) runServer(ctx context.Context, accept func(Peer, bool) bool) {
	var workers sync.WaitGroup
	defer workers.Wait()
	slots := make(chan struct{}, 8)
	for ctx.Err() == nil {
		conn, err := h.listener.Accept()
		if err != nil {
			return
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
			h.serve(conn, mutator)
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
	h.stateMu.Lock()
	tick := time.Since(h.start)
	if command == ipc.ControlCommandReadAccountSession {
		response := ipc.AccountControlResponse{Version: ipc.ControlVersion, Sequence: request.Sequence}
		if h.advance(tick, false) == nil && h.owner != nil {
			if generation, ok := h.owner.AccountGeneration(); ok {
				policy := h.policy
				policy.Error = nil
				response.Observation = &ipc.AccountObservation{Generation: generation, Policy: policy}
			}
		}
		h.stateMu.Unlock()
		return "read", ipc.ControlWrite(conn, response)
	}
	err = h.apply(request.Command, tick)
	cachedClock := command == ipc.ControlCommandInstall && err == services.ErrClock
	force := command != ipc.ControlCommandRead
	if advanced := h.advance(tick, force); force && err == nil {
		err = advanced
	}
	response := ipc.ControlResponse{Version: ipc.ControlVersion, Sequence: request.Sequence, Policy: h.policy}
	h.stateMu.Unlock()
	if err != nil {
		message := responseError(err, cachedClock)
		response.Error = &message
	}
	return "write", ipc.ControlWrite(conn, response)
}

func (h *Host) apply(command ipc.ControlCommand, tick time.Duration) error {
	if command.Command == ipc.ControlCommandRead {
		return nil
	}
	if h.owner == nil {
		return services.ErrUnconfigured
	}
	now := WallNow()
	switch command.Command {
	case ipc.ControlCommandInstall:
		return h.owner.Install(command.Credential, now, tick)
	case ipc.ControlCommandInstallOnline:
		return h.owner.InstallOnline(command.Credential, now, tick)
	case ipc.ControlCommandInvalidate:
		return h.owner.Invalidate(now, tick)
	default:
		return services.ErrProtocol
	}
}

func responseError(err error, cachedClock bool) string {
	switch err {
	case services.ErrInvalidCredential:
		return ipc.InvalidCredential
	case services.ErrDenied, services.ErrDeviceLimit, services.ErrExpired, services.ErrConflict:
		return ipc.Rejected
	case services.ErrClock:
		if cachedClock {
			return ipc.Rejected
		}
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
	case errors.As(err, &timeout) && timeout.Timeout():
		return services.CoreTimeout.Diagnostic()
	default:
		return services.CoreTransport.Diagnostic()
	}
}

func (h *Host) runTimer(ctx context.Context, record func(string)) {
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	var usage usageSession
	for {
		if simulator := usage.observe(h.observation().snapshot); simulator != "" && record != nil {
			record(simulator)
		}
		h.stateMu.Lock()
		_ = h.advance(time.Since(h.start), false)
		h.stateMu.Unlock()
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

type usageSession struct {
	epoch   uint64
	session domain.SessionID
	seen    bool
}

func (u *usageSession) observe(snapshot *domain.Snapshot) string {
	if !domain.IsLive(snapshot) {
		if snapshot.State.SourceState != domain.SourceStateStale && snapshot.State.SourceState != domain.SourceStatePaused {
			u.seen = false
		}
		return ""
	}
	if snapshot.Origin.Source.Simulator != "lmu" || u.seen && u.epoch == snapshot.Epoch && u.session == snapshot.State.Session.ID {
		return ""
	}
	*u = usageSession{snapshot.Epoch, snapshot.State.Session.ID, true}
	return snapshot.Origin.Source.Simulator
}

func (h *Host) Close() error {
	h.closeOnce.Do(func() {
		h.cancel()
		h.closeErr = h.listener.Close()
		h.done.Wait()
		clear(h.nonce)
		if h.owner != nil {
			h.closeErr = errors.Join(h.closeErr, h.owner.Close())
		}
	})
	return h.closeErr
}
