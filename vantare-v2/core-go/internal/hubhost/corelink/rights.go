package corelink

// El feed de derechos del núcleo (control::Feed con cuenta): una sola RPC de
// lectura por vuelta, sin reintentos de efectos ni credencial.

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"sync"
	"time"

	"golang.org/x/sys/windows"

	"vantare/core/internal/ipc"
	"vantare/core/internal/ipc/pipe"
)

const (
	feedEvery      = 250 * time.Millisecond
	accountTimeout = 2 * time.Second
)

var errUnexpectedPeer = errors.New("hub: unexpected core peer")

// Feed publica la última política y la observación de cuenta.
type Feed struct {
	mu      sync.Mutex
	latest  *ipc.Policy
	account *ipc.AccountObservation

	stop    *pipe.Event
	workers sync.WaitGroup
}

// ConnectFeed observa la autoridad del núcleo (coreImage) de la tubería photo.
func ConnectFeed(photo, coreImage string) (*Feed, error) {
	name := ipc.PipeName(photo)
	return startFeed(
		func(stop *pipe.Event) (ipc.Policy, error) { return readPolicy(name, coreImage, stop) },
		func(stop *pipe.Event) (*ipc.AccountObservation, error) { return readAccount(name, coreImage, stop) })
}

func startFeed(policy func(*pipe.Event) (ipc.Policy, error), account func(*pipe.Event) (*ipc.AccountObservation, error)) (*Feed, error) {
	stop, err := pipe.NewEvent()
	if err != nil {
		return nil, err
	}
	f := &Feed{stop: stop}
	f.workers.Add(2)
	go func() {
		defer f.workers.Done()
		var cursor cursor
		for !stop.IsSet() {
			value, err := policy(stop)
			now := ipc.NowMS()
			f.mu.Lock()
			f.latest = cursor.observe(value, err, f.latest, now)
			f.mu.Unlock()
			stop.Wait(feedEvery)
		}
	}()
	go func() {
		defer f.workers.Done()
		var probe accountProbe
		for !stop.IsSet() {
			f.mu.Lock()
			var epoch uint64
			if f.latest != nil && f.latest.ObservableAt(ipc.NowMS()) {
				epoch = f.latest.Epoch
			}
			previous := f.account
			f.mu.Unlock()
			observation := probe.observe(epoch, previous, func() (*ipc.AccountObservation, error) { return account(stop) }, ipc.NowMS)
			f.mu.Lock()
			f.account = observation
			f.mu.Unlock()
			stop.Wait(feedEvery)
		}
	}()
	return f, nil
}

// Close para las dos goroutines y las espera.
func (f *Feed) Close() error {
	f.stop.Set()
	f.workers.Wait()
	return f.stop.Close()
}

// Policy es la política vigente, o la vacía.
func (f *Feed) Policy() ipc.Policy {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.latest == nil || f.latest.State.Kind != ipc.AccessStateUpdateRequired && !f.latest.ObservableAt(ipc.NowMS()) {
		return ipc.Policy{}
	}
	return *f.latest
}

// AccountObservation es la cuenta vista, coherente con la política actual.
func (f *Feed) AccountObservation() *ipc.AccountObservation {
	now := ipc.NowMS()
	f.mu.Lock()
	defer f.mu.Unlock()
	o, p := f.account, f.latest
	// El lector de políticas puede ver reiniciarse la autoridad mientras una
	// petición de cuenta vieja sigue en vuelo: no puede refrescar esa generación.
	if o == nil || p == nil || p.Epoch != o.Policy.Epoch || p.Revision < o.Policy.Revision ||
		o.Policy.State.PermitsAccess() && !p.State.PermitsAccess() || !p.ObservableAt(now) || !o.Policy.ObservableAt(now) {
		return nil
	}
	out := *o
	return &out
}

// cursor no admite volver atrás de época o revisión.
type cursor struct{ epoch, revision uint64 }

// observe: un fallo de transporte no es una revocación; conserva la última
// observación solo durante su propio plazo.
func (c *cursor) observe(p ipc.Policy, err error, previous *ipc.Policy, now uint64) *ipc.Policy {
	var version ipc.VersionMismatch
	switch {
	case err == nil:
		if p.ObservableAt(now) && (p.Epoch > c.epoch || p.Epoch == c.epoch && p.Revision >= c.revision) {
			c.epoch, c.revision = p.Epoch, p.Revision
			return &p
		}
	case errors.As(err, &version):
		return &ipc.Policy{Version: ipc.ControlVersion, State: ipc.AccessState{Kind: ipc.AccessStateUpdateRequired}}
	case transient(err):
		if previous != nil && previous.ObservableAt(now) {
			return previous
		}
	}
	return nil
}

func transient(err error) bool {
	return errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, os.ErrDeadlineExceeded) ||
		errors.Is(err, windows.ERROR_FILE_NOT_FOUND) || errors.Is(err, windows.ERROR_NO_DATA) ||
		errors.Is(err, windows.ERROR_BROKEN_PIPE) || errors.Is(err, windows.ERROR_PIPE_NOT_CONNECTED) ||
		errors.Is(err, windows.ERROR_CONNECTION_ABORTED) || errors.Is(err, windows.ERROR_OPERATION_ABORTED)
}

// accountProbe: una autoridad antigua cuelga ante la orden que no conoce; tras
// tres sondeos fallidos seguidos en una época no se insiste.
type accountProbe struct {
	epoch    uint64
	failures int
}

func (a *accountProbe) observe(epoch uint64, previous *ipc.AccountObservation,
	read func() (*ipc.AccountObservation, error), now func() uint64) *ipc.AccountObservation {
	if epoch != a.epoch {
		a.epoch, a.failures = epoch, 0
	}
	if epoch == 0 || a.failures >= 3 {
		return nil
	}
	observation, err := read()
	if err == nil {
		a.failures = 0
		return observation
	}
	if errors.Is(err, ipc.ErrInvalidData) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) ||
		errors.Is(err, windows.ERROR_BROKEN_PIPE) || errors.Is(err, windows.ERROR_NO_DATA) {
		a.failures++
		return nil
	}
	a.failures = 0
	late := errors.Is(err, os.ErrDeadlineExceeded) || errors.Is(err, windows.ERROR_CONNECTION_ABORTED)
	if late && previous != nil && previous.Policy.Epoch == epoch && previous.Policy.ObservableAt(now()) {
		return previous
	}
	return nil
}

func dialCore(name, image string, stop *pipe.Event, timeout time.Duration) (*pipe.Pipe, error) {
	p, err := connectReady(name, stop, timeout)
	if err != nil {
		return nil, err
	}
	if peer, err := p.ServerPeer(); err != nil || !peer.IsImage(image) {
		p.Close()
		return nil, errUnexpectedPeer
	}
	return p, nil
}

func readPolicy(name, image string, stop *pipe.Event) (ipc.Policy, error) {
	var none ipc.Policy
	p, err := dialCore(name, image, stop, pipe.IOTimeout)
	if err != nil {
		return none, err
	}
	defer p.Close()
	return askPolicy(p)
}

func askPolicy(conn io.ReadWriter) (ipc.Policy, error) {
	var none ipc.Policy
	request := ipc.ControlRequest{Version: ipc.ControlVersion, Sequence: 1, Command: ipc.ControlCommand{Command: ipc.ControlCommandRead}}
	if err := ipc.ControlWrite(conn, request); err != nil {
		return none, err
	}
	data, err := ipc.ControlRead[json.RawMessage](conn)
	if err != nil {
		return none, err
	}
	// La versión se mira antes del esquema estricto de Policy.
	var header struct {
		Version uint32 `json:"version"`
		Policy  *struct {
			Version uint32 `json:"version"`
		} `json:"policy"`
	}
	if json.Unmarshal(data, &header) != nil {
		return none, ipc.ErrInvalidData
	}
	if header.Version != ipc.ControlVersion || header.Policy != nil && header.Policy.Version != ipc.ControlVersion {
		return none, ipc.VersionMismatch{}
	}
	var response ipc.ControlResponse
	if json.Unmarshal(data, &response) != nil || response.Sequence != 1 || response.Error != nil {
		return none, ipc.ErrInvalidData
	}
	return response.Policy, nil
}

// readAccount es una RPC con un plazo total, lecturas parciales incluidas.
func readAccount(name, image string, stop *pipe.Event) (*ipc.AccountObservation, error) {
	until := time.Now().Add(accountTimeout)
	p, err := dialCore(name, image, stop, accountTimeout)
	if err != nil {
		return nil, err
	}
	defer p.Close()
	p.SetDeadline(until)
	request := ipc.ControlRequest{Version: ipc.ControlVersion, Sequence: 1, Command: ipc.ControlCommand{Command: ipc.ControlCommandReadAccountSession}}
	if err := ipc.ControlWrite(p, request); err != nil {
		return nil, err
	}
	response, err := ipc.ControlRead[ipc.AccountControlResponse](p)
	if err != nil {
		return nil, err
	}
	if response.Version != ipc.ControlVersion || response.Sequence != 1 ||
		response.Observation != nil && !response.Observation.Policy.ObservableAt(ipc.NowMS()) {
		return nil, ipc.ErrInvalidData
	}
	return response.Observation, nil
}

var _ Rights = (*Feed)(nil)
