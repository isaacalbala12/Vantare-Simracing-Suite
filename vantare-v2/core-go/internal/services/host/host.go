// Package host es el servidor exclusivo de la tubería de services, con ACL,
// identidad del otro extremo y plazos.
package host

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"syscall"
	"time"

	"golang.org/x/sys/windows"

	"vantare/core/internal/guard"
	"vantare/core/internal/ipc"
	"vantare/core/internal/ipc/pipe"
	"vantare/core/internal/services"
)

// idle cierra el proceso si el Hub no pide nada.
const idle = 5 * time.Minute

// Options identifica la tubería y al único padre admitido.
type Options struct {
	Pipe        string
	ParentPID   uint32
	ParentImage string
}

// Handler atiende una orden.
type Handler func(ipc.ServicesCommand) ipc.ServicesReply

func validate(request *ipc.ServicesRequest, nonce string, previous uint64) error {
	if request.Version != ipc.ServicesVersion {
		return services.ErrVersion
	}
	if request.Nonce != nonce || request.Sequence <= previous {
		return services.ErrProtocol
	}
	return nil
}

// Serve escribe el nonce en stdout, atiende a su padre y termina cuando stdin
// se cierra.
func Serve(options Options, stdin io.Reader, stdout io.Writer, handle Handler) error {
	stop, err := pipe.NewEvent()
	if err != nil {
		return services.ErrProtocol
	}
	// No se cierra: la goroutine que vigila stdin puede señalarlo después.
	listener, err := pipe.NewListener(options.Pipe, stop, idle)
	if err != nil {
		return services.ErrProtocol
	}
	p, err := listener.Instance()
	if err != nil {
		return services.ErrProtocol
	}
	defer p.Close()
	nonce, err := services.RandomID()
	if err != nil {
		return err
	}
	// El nonce solo cruza el stdout heredado, nunca registros ni argumentos.
	if _, err := fmt.Fprintln(stdout, nonce); err != nil {
		return services.ErrProtocol
	}
	if f, ok := stdout.(interface{ Sync() error }); ok {
		_ = f.Sync()
	}
	guard.Go("vigilante de stdin", func() {
		var one [1]byte
		_, _ = stdin.Read(one[:])
		stop.Set()
	})
	if err := p.Accept(); err != nil {
		if stop.IsSet() {
			fmt.Fprintln(os.Stderr, "services-shutdown")
			return nil
		}
		return services.CoreError{Failure: services.ClassifyCore(err)}
	}
	peer, err := p.ClientPeer()
	if err != nil {
		return services.ErrProtocol
	}
	if peer.PID != options.ParentPID || !peer.IsImage(options.ParentImage) {
		return services.ErrDenied
	}
	exit, err := session(p, nonce, stop.IsSet, handle)
	if err != nil {
		code := "services-channel-failed"
		var core services.CoreError
		switch {
		case errors.Is(err, services.ErrVersion):
			code = "services-version-incompatible"
		case errors.Is(err, services.ErrProtocol):
			code = "services-protocol-invalid"
		case errors.As(err, &core):
			code = core.Failure.Diagnostic()
		}
		fmt.Fprintln(os.Stderr, "services-channel "+code)
		return err
	}
	fmt.Fprintln(os.Stderr, exit)
	return nil
}

const (
	exitIdle         = "services-idle"
	exitDisconnected = "services-disconnected"
	exitShutdown     = "services-shutdown"
)

func gone(err error) bool {
	return errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, syscall.EPIPE) ||
		errors.Is(err, windows.ERROR_BROKEN_PIPE) || errors.Is(err, windows.ERROR_NO_DATA) ||
		errors.Is(err, windows.ERROR_CONNECTION_ABORTED) || errors.Is(err, windows.ERROR_PIPE_NOT_CONNECTED)
}

// session: un plazo antes del primer byte es inactividad; un marco a medias, un fallo.
func session(rw io.ReadWriter, nonce string, stopped func() bool, handle Handler) (string, error) {
	transport := func(err error) error { return services.CoreError{Failure: services.ClassifyCore(err)} }
	reader := bufio.NewReader(rw)
	var sequence uint64
	for !stopped() {
		if _, err := reader.Peek(1); err != nil {
			switch {
			case stopped():
				return exitShutdown, nil
			case errors.Is(err, os.ErrDeadlineExceeded):
				return exitIdle, nil
			case gone(err):
				return exitDisconnected, nil
			}
			return "", transport(err)
		}
		data, err := ipc.ServicesRead[json.RawMessage](reader)
		if err != nil {
			return "", transport(err)
		}
		// El sobre se mira antes de decodificar órdenes de otra versión.
		var envelope struct {
			Version *uint64 `json:"version"`
		}
		if json.Unmarshal(data, &envelope) == nil && envelope.Version != nil && *envelope.Version != ipc.ServicesVersion {
			return "", services.ErrVersion
		}
		var request ipc.ServicesRequest
		if json.Unmarshal(data, &request) != nil {
			return "", services.ErrProtocol
		}
		if err := validate(&request, nonce, sequence); err != nil {
			return "", err
		}
		sequence = request.Sequence
		closed := request.Command.Command == ipc.ServicesCommandShutdown
		response := ipc.ServicesResponse{Version: ipc.ServicesVersion, Sequence: sequence, Reply: handle(request.Command)}
		if err := ipc.ServicesWrite(rw, response); err != nil {
			// Una respuesta perdida no repite la acción.
			if gone(err) {
				return exitDisconnected, nil
			}
			return "", transport(err)
		}
		if closed {
			break
		}
	}
	return exitShutdown, nil
}
