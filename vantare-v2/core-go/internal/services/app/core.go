package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"time"

	"golang.org/x/sys/windows"

	"vantare/core/internal/ipc"
	"vantare/core/internal/ipc/pipe"
	"vantare/core/internal/services"
)

// connect espera solo mientras la tubería está ocupada o arrancando; nunca
// reenvía una orden.
func connect(name string, stop *pipe.Event) (*pipe.Pipe, error) {
	started := time.Now()
	for {
		p, err := pipe.Connect(name, stop, pipe.IOTimeout)
		busy := errors.Is(err, windows.ERROR_FILE_NOT_FOUND) || errors.Is(err, windows.ERROR_PIPE_BUSY)
		if err == nil || !busy || time.Since(started) >= pipe.IOTimeout {
			return p, err
		}
		stop.Wait(10 * time.Millisecond)
	}
}

// request hace una sola RPC autenticada contra el núcleo.
func request(link *ipc.CoreLink, command ipc.ControlCommand) (ipc.Policy, error) {
	var none ipc.Policy
	stop, err := pipe.NewEvent()
	if err != nil {
		return none, err
	}
	defer stop.Close()
	p, err := connect(link.Pipe, stop)
	if err != nil {
		return none, err
	}
	defer p.Close()
	peer, err := p.ServerPeer()
	if err != nil {
		return none, err
	}
	if !peer.IsImage(link.Image) {
		return none, os.ErrPermission
	}
	if err := ipc.ControlWrite(p, ipc.ControlRequest{Version: ipc.ControlVersion, Sequence: 1, Nonce: link.Nonce, Command: command}); err != nil {
		return none, err
	}
	data, err := ipc.ControlRead[json.RawMessage](p)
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
	if json.Unmarshal(data, &response) != nil || response.Sequence != 1 {
		return none, ipc.ErrInvalidData
	}
	if response.Error != nil {
		// Ningún texto del otro extremo llega a registros ni errores.
		failure := services.CoreUnknownLegacy
		switch *response.Error {
		case ipc.Rejected:
			failure = services.CoreRejected
		case ipc.InvalidCredential:
			failure = services.CoreInvalidCredential
		case ipc.Unavailable:
			failure = services.CoreUnavailable
		}
		return none, services.CoreError{Failure: failure}
	}
	return response.Policy, nil
}

func (a *App) coreCommand(command string, credential string) (ipc.Policy, error) {
	if a.core == nil {
		return ipc.Policy{}, services.ErrUnconfigured
	}
	policy, err := request(a.core, ipc.ControlCommand{Command: command, Credential: credential})
	if err != nil {
		failure := services.ClassifyCore(err)
		fmt.Fprintln(os.Stderr, "services-core "+failure.Diagnostic())
		if failure == services.CoreInvalidCredential {
			return policy, services.ErrVersion
		}
		return policy, services.CoreError{Failure: failure}
	}
	return policy, nil
}
