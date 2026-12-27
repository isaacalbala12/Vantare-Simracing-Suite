package services

import (
	"errors"
	"io"
	"os"

	"golang.org/x/sys/windows"

	"vantare/core/internal/ipc"
)

// ClassifyCore reduce un fallo de tubería a un motivo cerrado: un fallo de
// transporte no es una revocación.
func ClassifyCore(err error) CoreFailure {
	var core CoreError
	var version ipc.VersionMismatch
	var remote ipc.RemoteError
	switch {
	case errors.As(err, &core):
		return core.Failure
	case errors.As(err, &remote):
		switch remote.Code {
		case ipc.Rejected:
			return CoreRejected
		case ipc.InvalidCredential:
			return CoreInvalidCredential
		case ipc.Unavailable:
			return CoreUnavailable
		}
		return CoreUnknownLegacy
	case errors.As(err, &version):
		return CoreVersion
	case errors.Is(err, os.ErrDeadlineExceeded):
		return CoreTimeout
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		return CoreEOF
	case errors.Is(err, windows.ERROR_BROKEN_PIPE), errors.Is(err, windows.ERROR_NO_DATA):
		return CorePeerGone
	case errors.Is(err, windows.ERROR_CONNECTION_ABORTED), errors.Is(err, windows.ERROR_PIPE_NOT_CONNECTED),
		errors.Is(err, windows.ERROR_NETNAME_DELETED):
		return CoreDisconnected
	case errors.Is(err, os.ErrPermission):
		return CoreIdentity
	case errors.Is(err, ipc.ErrInvalidData):
		return CoreProtocol
	}
	return CoreTransport
}
