package supervisor

import (
	"errors"
	"os"
	"time"

	"vantare/core/internal/ipc"
	"vantare/core/internal/ipc/pipe"
)

// readAccountSession asks the authority served by image for the account scope:
// one read-only call with a total deadline, never retried.
func readAccountSession(name, image string, timeout time.Duration) (observation *ipc.AccountObservation, err error) {
	deadline := time.Now().Add(timeout)
	stop, err := pipe.NewEvent()
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, stop.Close()) }()
	conn, err := pipe.Connect(name, stop, timeout)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, conn.Close()) }()
	conn.SetDeadline(deadline)
	server, err := conn.ServerPeer()
	if err != nil {
		return nil, err
	}
	if !server.IsImage(image) {
		return nil, os.ErrPermission
	}
	request := ipc.ControlRequest{Version: ipc.ControlVersion, Sequence: 1,
		Command: ipc.ControlCommand{Command: ipc.ControlCommandReadAccountSession}}
	if err := ipc.ControlWrite(conn, request); err != nil {
		return nil, err
	}
	response, err := ipc.ControlRead[ipc.AccountControlResponse](conn)
	if err != nil {
		return nil, err
	}
	now, err := ipc.WallMS()
	if err != nil {
		return nil, err
	}
	return response.Validate(now)
}
