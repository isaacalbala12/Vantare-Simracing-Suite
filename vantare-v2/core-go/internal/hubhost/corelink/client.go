package corelink

// El Hub conecta con vantare: jamás arranca ni posee el proceso de servicios.

import (
	"encoding/json"
	"errors"
	"io"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/windows"

	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/ipc"
	"vantare/core/internal/ipc/pipe"
)

type client struct {
	conn     io.ReadWriteCloser
	nonce    string
	sequence uint64
	binary   string
	photo    string
	stop     *pipe.Event
}

var (
	errSequence  = errors.New("hub: response out of sequence")
	errTransport = errors.New("hub: services transport")
)

// connectReady espera acotado solo al abrir un pipe ocupado o arrancando; no
// reenvía ninguna petición.
func connectReady(name string, stop *pipe.Event, timeout time.Duration) (*pipe.Pipe, error) {
	for started := time.Now(); ; {
		if stop.IsSet() {
			return nil, windows.ERROR_OPERATION_ABORTED
		}
		p, err := pipe.Connect(name, stop, timeout)
		retry := errors.Is(err, windows.ERROR_FILE_NOT_FOUND) || errors.Is(err, windows.ERROR_PIPE_BUSY)
		if err == nil || !retry || time.Since(started) >= timeout {
			return p, err
		}
		stop.Wait(10 * time.Millisecond)
	}
}

func transportError(err error) *module.Error {
	if errors.Is(err, ipc.ErrInvalidData) || errors.Is(err, errSequence) || errors.Is(err, syscall.EINVAL) {
		return module.ErrRejected
	}
	return module.ErrCoreUnavailable
}

// lostLink: fallos tras los que merece la pena reconectar antes del efecto.
func lostLink(err error) bool {
	return !errors.Is(err, ipc.ErrInvalidData) && !errors.Is(err, errSequence) && !errors.As(err, new(*module.Error))
}

func incompatible(expected, found uint32) *module.Error {
	return &module.Error{Kind: "incompatible", Data: struct {
		Expected uint32 `json:"expected"`
		Found    uint32 `json:"found"`
	}{expected, found}}
}

func dialServices(binary, photo string, stop *pipe.Event) (*client, error) {
	p, err := connectReady(photo+"-hub-services", stop, responseTimeout)
	if err != nil {
		return nil, module.ErrCoreUnavailable
	}
	if peer, err := p.ServerPeer(); err != nil || !peer.IsImage(binary) {
		p.Close()
		return nil, module.ErrRejected
	}
	c, err := greet(p)
	if err != nil {
		p.Close()
		return nil, err
	}
	c.binary, c.photo, c.stop = binary, photo, stop
	return c, nil
}

func greet(conn io.ReadWriteCloser) (*client, error) {
	hello, err := ipc.ControlRead[ipc.SupervisorHello](conn)
	if err != nil {
		return nil, transportError(err)
	}
	if hello.Version != ipc.ServicesVersion {
		return nil, incompatible(ipc.ServicesVersion, hello.Version)
	}
	if len(hello.Nonce) != 64 || strings.Trim(hello.Nonce, "0123456789abcdef") != "" {
		return nil, module.ErrRejected
	}
	return &client{conn: conn, nonce: hello.Nonce}, nil
}

// once manda un comando y espera su respuesta. Los errores de versión salen ya
// como *module.Error.
func (c *client) once(command ipc.ServicesCommand) (ipc.ServicesReply, error) {
	var none ipc.ServicesReply
	c.sequence++
	err := ipc.ServicesWrite(c.conn, ipc.ServicesRequest{Version: ipc.ServicesVersion, Sequence: c.sequence, Nonce: c.nonce, Command: command})
	if err != nil {
		return none, errors.Join(errTransport, err)
	}
	raw, err := ipc.ServicesRead[json.RawMessage](c.conn)
	if err != nil {
		return none, errors.Join(errTransport, err)
	}
	if ipc.ResponseVersionMismatch(raw) {
		return none, versionMismatch(raw)
	}
	var response ipc.ServicesResponse
	if err := json.Unmarshal(raw, &response); err != nil {
		return none, errors.Join(errTransport, ipc.ErrInvalidData)
	}
	if response.Sequence != c.sequence {
		return none, errSequence
	}
	return response.Reply, nil
}

func versionMismatch(raw []byte) *module.Error {
	var header struct {
		Version *uint32 `json:"version"`
		Reply   struct {
			Policy struct {
				Version *uint32 `json:"version"`
			} `json:"policy"`
		} `json:"reply"`
	}
	if json.Unmarshal(raw, &header) != nil || header.Version == nil {
		return module.ErrRejected
	}
	expected, found := uint32(ipc.ServicesVersion), header.Version
	if *header.Version == ipc.ServicesVersion {
		expected, found = ipc.ControlVersion, header.Reply.Policy.Version
	}
	if found == nil {
		return module.ErrRejected
	}
	return incompatible(expected, *found)
}

func hostError(err error) *module.Error {
	var failure *module.Error
	if errors.As(err, &failure) {
		return failure
	}
	return transportError(err)
}

// request manda el efecto como mucho una vez: antes comprueba el enlace con un
// Probe, local e idempotente. Una respuesta perdida nunca se repite a ciegas.
func (c *client) request(command ipc.ServicesCommand, accepted time.Time, now func() time.Time) (ipc.ServicesReply, error) {
	var none ipc.ServicesReply
	if !canStart(accepted, now()) {
		return none, module.ErrBusy
	}
	reply, err := c.once(ipc.ServicesCommand{Command: ipc.ServicesCommandProbe})
	switch {
	case err != nil && lostLink(err) && !c.stop.IsSet():
		fresh, err := dialServices(c.binary, c.photo, c.stop)
		if err != nil {
			return none, err
		}
		c.conn.Close()
		*c = *fresh
	case err != nil:
		return none, hostError(err)
	case command.Command == ipc.ServicesCommandProbe:
		return reply, nil
	}
	// La cola y el Probe pueden haber gastado el plazo: se mira otra vez.
	if !canStart(accepted, now()) {
		return none, module.ErrBusy
	}
	reply, err = c.once(command)
	if err != nil {
		return none, hostError(err)
	}
	return reply, nil
}
