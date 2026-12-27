package ipc

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"vantare/core/internal/ipc/pipe"
)

// El plazo de la lectura de cuenta es total: un servidor que gotea no lo renueva.
func TestAccountReadDeadlineIsNotRenewedByADrippingServer(t *testing.T) {
	name := pipeName("drip")
	stop, err := pipe.NewEvent()
	if err != nil {
		t.Fatal(err)
	}
	listener, err := pipe.NewListener(PipeName(name), stop, testWait)
	if err != nil {
		t.Fatal(err)
	}
	server, err := listener.Instance()
	if err != nil {
		t.Fatal(err)
	}
	const total = 2 * time.Second
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer server.Close()
		if server.Accept() != nil {
			return
		}
		if _, err := ReadRequest(server); err != nil {
			t.Error(err)
			return
		}
		// La longitud enseguida, un byte casi al final del plazo y silencio: la
		// lectura que empieza entonces solo tiene lo que queda del total.
		if _, err := server.Write(binary.LittleEndian.AppendUint32(nil, 100)); err != nil {
			return
		}
		time.Sleep(total - total/10)
		if _, err := server.Write([]byte{' '}); err != nil {
			return
		}
		_, _ = io.Copy(io.Discard, server) // hasta que el cliente cierre
	}()
	defer func() { stop.Set(); <-done; _ = stop.Close() }()
	began := time.Now()
	_, err = ReadAccountSession(AuthorityLink{Pipe: PipeName(name), Image: ownImage(t)}, stop, total)
	if !errors.Is(err, os.ErrDeadlineExceeded) || time.Since(began) > total+total/2 {
		t.Fatal(err, time.Since(began))
	}
}

func TestAResponseWithAnotherSequenceIsRefused(t *testing.T) {
	for _, sequence := range []uint64{0, 2} {
		var frame bytes.Buffer
		if err := ControlWrite(&frame, ControlResponse{Version: ControlVersion, Sequence: sequence, Policy: active(1, 1, 10_000)}); err != nil {
			t.Fatal(err)
		}
		if _, err := readResponse(&frame); !errors.Is(err, ErrInvalidData) {
			t.Error(sequence, err)
		}
		account := AccountControlResponse{Version: ControlVersion, Sequence: sequence}
		if _, err := account.Validate(10_000); err == nil {
			t.Error("cuenta", sequence)
		}
	}
}

// Solo la vista de triage puede pasar del límite corriente de 128 KiB.
func TestOnlyATriagePreviewMayExceedTheFrameLimit(t *testing.T) {
	read := func(result string, size int) error {
		body := `{"result":"` + result + `","pad":"` + strings.Repeat("a", size) + `"}`
		var frame bytes.Buffer
		if err := writeFramed(&frame, []byte(body)); err != nil {
			t.Fatal(err)
		}
		_, err := ServicesRead[map[string]any](io.Reader(&frame))
		return err
	}
	if err := read("Error", MaxFrame-100); err != nil {
		t.Error(err)
	}
	if err := read("Error", MaxFrame); !errors.Is(err, ErrInvalidData) {
		t.Error(err)
	}
	if err := read(ServicesReplyTriagePreview, MaxFrame); err != nil {
		t.Error(err)
	}
	if err := read(ServicesReplyTriagePreview, MaxTriageFrame); !errors.Is(err, ErrInvalidData) {
		t.Error(err)
	}
}
