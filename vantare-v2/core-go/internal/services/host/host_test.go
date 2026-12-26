package host

import (
	"bytes"
	"io"
	"os"
	"testing"

	"vantare/core/internal/ipc"
	"vantare/core/internal/services"
)

type wire struct {
	in       *bytes.Reader
	readErr  error
	writeErr error
}

func (w *wire) Read(p []byte) (int, error) {
	if w.in.Len() == 0 {
		return 0, w.readErr
	}
	return w.in.Read(p)
}

func (w *wire) Write(p []byte) (int, error) {
	if w.writeErr != nil {
		return 0, w.writeErr
	}
	return len(p), nil
}

func frame(t *testing.T, value any) []byte {
	var out bytes.Buffer
	if err := ipc.ServicesWrite(&out, value); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func status(version uint32, sequence uint64) ipc.ServicesRequest {
	return ipc.ServicesRequest{Version: version, Sequence: sequence, Nonce: "fixture",
		Command: ipc.ServicesCommand{Command: ipc.ServicesCommandStatus}}
}

func run(t *testing.T, w *wire) (string, error, int) {
	dispatched := 0
	exit, err := session(w, "fixture", func() bool { return false }, func(ipc.ServicesCommand) ipc.ServicesReply {
		dispatched++
		return ipc.ServicesReply{Result: ipc.ServicesReplyClosed}
	})
	return exit, err, dispatched
}

func TestSessionExits(t *testing.T) {
	for _, c := range []struct {
		name              string
		input             []byte
		readErr, writeErr error
		exit              string
		err               error
		dispatched        int
	}{
		{name: "inactividad", readErr: os.ErrDeadlineExceeded, exit: exitIdle},
		{name: "cierre", readErr: io.EOF, exit: exitDisconnected},
		{name: "marco a medias", input: []byte{1}, readErr: os.ErrDeadlineExceeded, err: services.CoreError{Failure: services.CoreTimeout}},
		{name: "respuesta perdida", input: frame(t, status(ipc.ServicesVersion, 1)), readErr: io.EOF, writeErr: io.ErrUnexpectedEOF, exit: exitDisconnected, dispatched: 1},
		{name: "otra versión", input: frame(t, map[string]any{"version": ipc.ServicesVersion - 1, "sequence": 1, "nonce": "fixture", "command": map[string]string{"command": "TransferRights"}}), readErr: io.EOF, err: services.ErrVersion},
		{name: "orden desconocida", input: frame(t, map[string]any{"version": ipc.ServicesVersion, "sequence": 1, "nonce": "fixture", "command": map[string]string{"command": "TransferRights"}}), readErr: io.EOF, err: services.ErrProtocol},
		{name: "secuencia repetida", input: append(frame(t, status(ipc.ServicesVersion, 2)), frame(t, status(ipc.ServicesVersion, 2))...), readErr: io.EOF, err: services.ErrProtocol, dispatched: 1},
	} {
		exit, err, dispatched := run(t, &wire{bytes.NewReader(c.input), c.readErr, c.writeErr})
		if exit != c.exit || err != c.err || dispatched != c.dispatched {
			t.Error(c.name, exit, err, dispatched)
		}
	}
	request := status(ipc.ServicesVersion, 1)
	if validate(&request, "other", 0) != services.ErrProtocol || validate(&request, "fixture", 0) != nil {
		t.Fatal("nonce")
	}
}
