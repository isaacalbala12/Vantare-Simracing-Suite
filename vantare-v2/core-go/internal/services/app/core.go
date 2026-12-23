package app

import (
	"fmt"
	"os"

	"vantare/core/internal/ipc"
	"vantare/core/internal/ipc/pipe"
	"vantare/core/internal/services"
)

func (a *App) coreCommand(command string, credential string) (ipc.Policy, error) {
	if a.core == nil {
		return ipc.Policy{}, services.ErrUnconfigured
	}
	stop, err := pipe.NewEvent()
	if err != nil {
		return ipc.Policy{}, err
	}
	defer stop.Close()
	policy, err := ipc.RequestCore(*a.core, ipc.ControlCommand{Command: command, Credential: credential}, stop)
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
