package ipc

// Cliente de la concesión de derechos (ipc/src/control.rs y account_session.rs):
// RPC autenticadas contra el núcleo y el Feed que las repite. Ante la duda no
// concede: sin respuesta vigente la política es la de nadie.

import (
	"encoding/json"
	"errors"
	"io"
	"math"
	"os"
	"slices"
	"sync"
	"time"

	"golang.org/x/sys/windows"

	"vantare/core/internal/guard"
	"vantare/core/internal/ipc/pipe"
)

const (
	feedPeriod     = 250 * time.Millisecond
	accountTimeout = 2 * time.Second
	// accountFailures: un núcleo antiguo corta ante la orden que no conoce, igual
	// que un fallo pasajero; a la tercera seguida deja de preguntarse.
	accountFailures = 3
)

// RemoteError es un rechazo del núcleo. Code es una de las etiquetas cerradas, o
// vacío: ningún texto del otro extremo llega a errores ni registros.
type RemoteError struct{ Code string }

func (e RemoteError) Error() string {
	if e.Code == "" {
		return "rights-legacy-unknown"
	}
	return e.Code
}

// ConnectReady espera acotado solo al abrir una tubería ocupada o arrancando;
// nunca reenvía una orden.
func ConnectReady(name string, stop *pipe.Event, timeout time.Duration) (*pipe.Pipe, error) {
	for started := time.Now(); ; {
		if stop.IsSet() {
			return nil, windows.ERROR_CONNECTION_ABORTED
		}
		client, err := pipe.Connect(name, stop, timeout)
		retry := errors.Is(err, windows.ERROR_FILE_NOT_FOUND) || errors.Is(err, windows.ERROR_PIPE_BUSY)
		if err == nil || !retry || time.Since(started) >= timeout {
			return client, err
		}
		stop.Wait(10 * time.Millisecond)
	}
}

// authenticate exige que el servidor sea el ejecutable image.
func authenticate(client *pipe.Pipe, image string) error {
	server, err := client.ServerPeer()
	if err != nil {
		return err
	}
	if !server.IsImage(image) {
		return os.ErrPermission
	}
	return nil
}

// RequestCore hace una sola RPC contra el núcleo de link. stop la cancela.
func RequestCore(link CoreLink, command ControlCommand, stop *pipe.Event) (Policy, error) {
	var none Policy
	client, err := ConnectReady(link.Pipe, stop, IOTimeout)
	if err != nil {
		return none, err
	}
	defer client.Close()
	if err := authenticate(client, link.Image); err != nil {
		return none, err
	}
	request := ControlRequest{Version: ControlVersion, Sequence: 1, Nonce: link.Nonce, Command: command}
	if err := ControlWrite(client, request); err != nil {
		return none, err
	}
	return readResponse(client)
}

// readResponse mira las versiones antes del esquema estricto: otra generación
// puede traer campos que este lector no conoce, y nunca se aceptan.
func readResponse(r io.Reader) (Policy, error) {
	var none Policy
	data, err := ControlRead[json.RawMessage](r)
	if err != nil {
		return none, err
	}
	if err := checkVersion(data, ControlVersion); err != nil {
		return none, err
	}
	var envelope struct {
		Policy json.RawMessage `json:"policy" required:"true"`
	}
	if decodeObject(data, &envelope, false) != nil {
		return none, ErrInvalidData
	}
	if err := checkVersion(envelope.Policy, ControlVersion); err != nil {
		return none, err
	}
	var response ControlResponse
	if unmarshalWire(data, &response) != nil || response.Sequence != 1 {
		return none, ErrInvalidData
	}
	if response.Error != nil {
		switch *response.Error {
		case Rejected, InvalidCredential, Unavailable:
			return none, RemoteError{*response.Error}
		}
		return none, RemoteError{}
	}
	return response.Policy, nil
}

// ReadAccountSession es una sola lectura autenticada del ámbito de cuenta, con
// plazo total. Solo espera a que se libere la tubería: la orden no se repite.
func ReadAccountSession(link AuthorityLink, stop *pipe.Event, timeout time.Duration) (*AccountObservation, error) {
	deadline := time.Now().Add(timeout)
	client, err := pipe.Connect(link.Pipe, stop, timeout)
	for errors.Is(err, windows.ERROR_PIPE_BUSY) && time.Now().Before(deadline) && !stop.Wait(10*time.Millisecond) {
		client, err = pipe.Connect(link.Pipe, stop, timeout)
	}
	if err != nil {
		return nil, err
	}
	defer client.Close()
	client.SetDeadline(deadline)
	if err := authenticate(client, link.Image); err != nil {
		return nil, err
	}
	request := ControlRequest{Version: ControlVersion, Sequence: 1,
		Command: ControlCommand{Command: ControlCommandReadAccountSession}}
	if err := ControlWrite(client, request); err != nil {
		return nil, err
	}
	response, err := ControlRead[AccountControlResponse](client)
	if err != nil {
		return nil, err
	}
	now, err := WallMS()
	if err != nil {
		return nil, err
	}
	observation, err := response.Validate(now)
	var version VersionMismatch
	if err != nil && !errors.As(err, &version) {
		return nil, ErrInvalidData
	}
	return observation, err
}

// transient: fallos de transporte que no son una revocación.
func transient(err error) bool {
	for _, known := range []error{io.EOF, io.ErrUnexpectedEOF, os.ErrDeadlineExceeded,
		windows.ERROR_FILE_NOT_FOUND, windows.ERROR_PATH_NOT_FOUND, windows.ERROR_CONNECTION_REFUSED,
		windows.ERROR_BROKEN_PIPE, windows.ERROR_NO_DATA, windows.ERROR_CONNECTION_ABORTED,
		windows.ERROR_SEM_TIMEOUT, windows.ERROR_OPERATION_ABORTED} {
		if errors.Is(err, known) {
			return true
		}
	}
	return false
}

// cursorRights es el núcleo que se sigue y los que ya se dejaron atrás. La época
// es la hora de arranque: identifica la instancia, pero no se ordena, porque el
// reloj puede haber retrocedido entre dos arranques.
type cursorRights struct {
	epoch, revision uint64
	retired         [8]uint64
	next            int
}

// advance admite la siguiente revisión de este núcleo o un núcleo nuevo, nunca
// uno ya relevado.
func (c *cursorRights) advance(epoch, revision uint64) bool {
	switch {
	case epoch == c.epoch:
		if revision < c.revision {
			return false
		}
	case slices.Contains(c.retired[:], epoch):
		return false
	default:
		c.retired[c.next], c.next = c.epoch, (c.next+1)%len(c.retired)
		c.epoch = epoch
	}
	c.revision = revision
	return true
}

// observeFeed decide qué política queda tras una lectura. Un fallo de transporte
// conserva la anterior solo durante su vigencia original; una respuesta
// definitiva la sustituye siempre.
func observeFeed(policy Policy, err error, previous *Policy, cursor *cursorRights, now uint64) *Policy {
	var version VersionMismatch
	switch {
	case err == nil:
		if policy.ObservableAt(now) && cursor.advance(policy.Epoch, policy.Revision) {
			return &policy
		}
	case errors.As(err, &version):
		return &Policy{Version: ControlVersion, State: AccessState{Kind: AccessStateUpdateRequired}, Catalog: CatalogAccessFree}
	case transient(err):
		if previous != nil && previous.ObservableAt(now) {
			return previous
		}
	}
	return nil
}

type accountProbe struct {
	epoch    uint64
	known    bool
	failures int
}

// observe lee la cuenta de la época que confirma la lectura de derechos.
func (p *accountProbe) observe(epoch uint64, known bool, previous *AccountObservation,
	read func() (*AccountObservation, error), now func() uint64) *AccountObservation {
	if known != p.known || epoch != p.epoch {
		*p = accountProbe{epoch: epoch, known: known}
	}
	if !known || p.failures >= accountFailures {
		return nil
	}
	observation, err := read()
	if err == nil {
		p.failures = 0
		return observation
	}
	var version VersionMismatch
	if errors.Is(err, ErrInvalidData) || errors.As(err, &version) || errors.Is(err, io.EOF) ||
		errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, windows.ERROR_BROKEN_PIPE) ||
		errors.Is(err, windows.ERROR_NO_DATA) {
		p.failures++
	} else {
		p.failures = 0
	}
	if errors.Is(err, os.ErrDeadlineExceeded) || errors.Is(err, windows.ERROR_SEM_TIMEOUT) ||
		errors.Is(err, windows.ERROR_OPERATION_ABORTED) || errors.Is(err, windows.ERROR_CONNECTION_ABORTED) {
		if previous != nil && previous.Policy.Epoch == epoch && previous.Policy.ObservableAt(now()) {
			return previous
		}
	}
	return nil
}

// arrival es cuándo llegó una política, con el reloj monótono de quien lee.
type arrival struct {
	at   time.Time
	wall uint64
}

func arrivedNow() arrival { return arrival{time.Now(), wallOrNever()} }

// rebase lleva la política a la hora que marca Windows ahora, con la antigüedad
// medida en el reloj monótono: un salto de hora entre dos lecturas no la deja
// sin vigencia ni la alarga.
func (a arrival) rebase(policy Policy, now uint64) Policy {
	if a.at.IsZero() {
		return policy
	}
	jump := int64(now) - int64(a.wall) - time.Since(a.at).Milliseconds()
	if jump >= -1000 && jump <= 1000 {
		return policy
	}
	move := func(at uint64) uint64 { return uint64(max(0, int64(at)+jump)) }
	policy.CheckedAtMs = move(policy.CheckedAtMs)
	for _, end := range []**uint64{&policy.SignedUntilMs, &policy.GraceUntilMs} {
		if *end != nil {
			*end = pointer(move(**end))
		}
	}
	return policy
}

func wallOrNever() uint64 {
	now, err := WallMS()
	if err != nil {
		return math.MaxUint64
	}
	return now
}

// Feed repite la lectura de derechos, y si se pide la de cuenta, hasta Close.
type Feed struct {
	mu        sync.Mutex
	latest    *Policy
	arrived   arrival
	account   *AccountObservation
	accounted arrival

	stop    *pipe.Event
	initial chan struct{}
	workers sync.WaitGroup
	closing sync.Once
	closed  error
}

// ConnectFeed sigue los derechos del núcleo de la tubería de fotos photo, que
// tiene que ser el ejecutable coreImage.
func ConnectFeed(photo, coreImage string) (*Feed, error) {
	return startFeed(policyReader(photo, coreImage), nil)
}

// ConnectAccountFeed además observa el ámbito de cuenta.
func ConnectAccountFeed(photo, coreImage string) (*Feed, error) {
	authority := AuthorityLink{Pipe: PipeName(photo), Image: coreImage}
	return startFeed(policyReader(photo, coreImage), func(stop *pipe.Event) (*AccountObservation, error) {
		return ReadAccountSession(authority, stop, accountTimeout)
	})
}

func (f *Feed) observe(policy Policy, err error, cursor *cursorRights) {
	f.mu.Lock()
	defer f.mu.Unlock()
	now := wallOrNever()
	previous := f.current(now)
	next := observeFeed(policy, err, previous, cursor, now)
	switch {
	case next == nil:
		f.latest = nil
	case next != previous:
		f.latest, f.arrived = next, arrivedNow()
	}
}

// current es la última política en la hora de ahora. Con mu.
func (f *Feed) current(now uint64) *Policy {
	if f.latest == nil {
		return nil
	}
	policy := f.arrived.rebase(*f.latest, now)
	return &policy
}

// observed es la última cuenta en la hora de ahora. Con mu.
func (f *Feed) observedAccount(now uint64) *AccountObservation {
	if f.account == nil {
		return nil
	}
	observation := *f.account
	observation.Policy = f.accounted.rebase(observation.Policy, now)
	return &observation
}

func (f *Feed) forget() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.latest, f.account = nil, nil
}

func (f *Feed) forgetAccount() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.account = nil
}

func policyReader(photo, coreImage string) func(*pipe.Event) (Policy, error) {
	link := CoreLink{Pipe: PipeName(photo), Image: coreImage}
	return func(stop *pipe.Event) (Policy, error) {
		return RequestCore(link, ControlCommand{Command: ControlCommandRead}, stop)
	}
}

func startFeed(readPolicy func(*pipe.Event) (Policy, error),
	readAccount func(*pipe.Event) (*AccountObservation, error)) (*Feed, error) {
	stop, err := pipe.NewEvent()
	if err != nil {
		return nil, err
	}
	f := &Feed{stop: stop, initial: make(chan struct{})}
	f.workers.Go(func() {
		// Sin lector no hay quien revoque: la política se retira con él, y antes de
		// anotar el pánico en disco, que puede tardar.
		defer guard.Catch("lector de derechos", nil)
		done := false
		defer forgetUnless(&done, f.forget)
		var cursor cursorRights
		for first := true; !stop.IsSet(); first = false {
			policy, err := readPolicy(stop)
			f.observe(policy, err, &cursor)
			if first {
				close(f.initial)
			}
			if stop.Wait(feedPeriod) {
				break
			}
		}
		done = true
	})
	if readAccount == nil {
		return f, nil
	}
	f.workers.Go(func() {
		defer guard.Catch("lector de cuenta", nil)
		done := false
		defer forgetUnless(&done, f.forgetAccount)
		var probe accountProbe
		for !stop.IsSet() {
			var epoch uint64
			f.mu.Lock()
			latest := f.current(wallOrNever())
			known := latest != nil && latest.ObservableAt(wallOrNever())
			if known {
				epoch = latest.Epoch
			}
			held, previous := f.account, f.observedAccount(wallOrNever())
			f.mu.Unlock()
			observation := probe.observe(epoch, known, previous,
				func() (*AccountObservation, error) { return readAccount(stop) }, wallOrNever)
			f.mu.Lock()
			switch {
			case observation == nil:
				f.account = nil
			case observation == previous:
				f.account = held // sigue la de antes, con su llegada
			default:
				f.account, f.accounted = observation, arrivedNow()
			}
			f.mu.Unlock()
			if stop.Wait(feedPeriod) {
				break
			}
		}
		done = true
	})
	return f, nil
}

func forgetUnless(done *bool, forget func()) {
	if !*done {
		forget()
	}
}

// Policy es la última política vigente; si no la hay, ningún derecho.
func (f *Feed) Policy() Policy {
	f.mu.Lock()
	defer f.mu.Unlock()
	now := wallOrNever()
	if latest := f.current(now); latest != nil && (latest.State.Kind == AccessStateUpdateRequired || latest.ObservableAt(now)) {
		return *latest
	}
	return Policy{State: AccessState{Kind: AccessStateNoCredential}, Catalog: CatalogAccessFree}
}

// AccountObservation es la cuenta observada, si la política de derechos vigente
// la sigue respaldando.
func (f *Feed) AccountObservation() *AccountObservation {
	return f.accountAt(wallOrNever())
}

func (f *Feed) accountAt(now uint64) *AccountObservation {
	f.mu.Lock()
	defer f.mu.Unlock()
	observed, policy := f.observedAccount(now), f.current(now)
	// La lectura de derechos puede ver reiniciarse la autoridad mientras una de
	// cuenta más antigua sigue en vuelo: no la renueva.
	if observed == nil || policy == nil || policy.Epoch != observed.Policy.Epoch ||
		policy.Revision < observed.Policy.Revision ||
		observed.Policy.State.PermitsAccess() && !policy.State.PermitsAccess() ||
		!policy.ObservableAt(now) || !observed.Policy.ObservableAt(now) {
		return nil
	}
	copied := *observed
	return &copied
}

// WaitInitial espera al primer resultado, sea cual sea. Ni el plazo ni la
// ausencia son permiso.
func (f *Feed) WaitInitial(timeout time.Duration) bool {
	select {
	case <-f.initial:
		return true
	default:
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-f.initial:
		return true
	case <-timer.C:
		return false
	}
}

// Close cancela la E/S y espera a las goroutines.
func (f *Feed) Close() error {
	f.closing.Do(func() {
		f.stop.Set()
		f.workers.Wait()
		f.closed = f.stop.Close()
	})
	return f.closed
}
