package runtimeservice

import (
	"errors"

	"vantare/core/internal/ipc"
	"vantare/core/internal/services/process"
)

// processHelper adapta el cliente real del proceso auxiliar.
type processHelper struct{ *process.Client }

func startProcessHelper(binary, root string, core ipc.CoreLink) (Helper, error) {
	client, err := process.Start(binary, root, &core)
	if err != nil {
		return nil, err
	}
	return processHelper{client}, nil
}

func (h processHelper) Request(command ipc.ServicesCommand) (ipc.ServicesReply, error) {
	reply, err := h.Client.Request(command)
	return reply, helperError(err)
}

// helperError: solo un fallo de transporte permite arrancar otro auxiliar.
func helperError(err error) error {
	var failed process.ConnectionError
	if !errors.As(err, &failed) {
		return err
	}
	return &HelperError{
		Reconnect:  failed != process.ErrProtocol && failed != process.ErrVersion && failed != process.ErrSequence,
		Message:    failed.Error(),
		Diagnostic: failed.Diagnostic(),
	}
}
