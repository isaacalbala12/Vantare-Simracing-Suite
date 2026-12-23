package services

import (
	"testing"

	"vantare/core/internal/ipc"
)

// Un rechazo del núcleo no es un fallo de transporte.
func TestClassifyCoreRemoteCodes(t *testing.T) {
	for code, want := range map[string]CoreFailure{
		ipc.Rejected: CoreRejected, ipc.InvalidCredential: CoreInvalidCredential,
		ipc.Unavailable: CoreUnavailable, "": CoreUnknownLegacy,
	} {
		if got := ClassifyCore(ipc.RemoteError{Code: code}); got != want {
			t.Errorf("%q: %s", code, got.Diagnostic())
		}
	}
}
