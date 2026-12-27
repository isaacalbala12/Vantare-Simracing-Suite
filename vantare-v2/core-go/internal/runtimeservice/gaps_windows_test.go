package runtimeservice

import (
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"vantare/core/internal/ipc"
	"vantare/core/internal/ipc/pipe"
)

// hub es el otro extremo de una conexión de h.serve.
func hub(t *testing.T, h *ServicesHost) (net.Conn, string, <-chan error) {
	t.Helper()
	client, server := net.Pipe()
	t.Cleanup(func() { client.Close(); server.Close() })
	served := make(chan error, 1)
	go func() { served <- h.serve(server); server.Close() }()
	hello, err := ipc.ServicesRead[ipc.SupervisorHello](client)
	if err != nil {
		t.Fatal(err)
	}
	return client, hello.Nonce, served
}

func send(t *testing.T, conn io.Writer, version uint32, nonce string, name string) {
	t.Helper()
	request := ipc.ServicesRequest{Version: version, Sequence: 1, Nonce: nonce, Command: command(name)}
	if err := ipc.ServicesWrite(conn, request); err != nil {
		t.Fatal(err)
	}
}

// Cada conexión exige su nonce y la versión del protocolo.
func TestTheHubMustEchoItsNonceAndVersion(t *testing.T) {
	_, previous, _ := hub(t, newHarness(t).ServicesHost)
	for name, forge := range map[string]func(nonce string) (uint32, string){
		"nonce de otra conexión": func(string) (uint32, string) { return ipc.ServicesVersion, previous },
		"otra versión":           func(nonce string) (uint32, string) { return ipc.ServicesVersion + 1, nonce },
	} {
		h := newHarness(t)
		conn, nonce, served := hub(t, h.ServicesHost)
		if nonce == previous {
			t.Fatal("nonce repetido")
		}
		version, used := forge(nonce)
		send(t, conn, version, used, ipc.ServicesCommandProbe)
		select {
		case err := <-served:
			if !errors.Is(err, errDenied) {
				t.Errorf("%s: %v", name, err)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: admitida", name)
		}
	}
}

// Solo la imagen del Hub recibe el saludo.
func TestOnlyTheHubImageIsServed(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for i, c := range []struct {
		hub    string
		served bool
	}{{self, true}, {filepath.Join(os.Getenv("SystemRoot"), "System32", "cmd.exe"), false}} {
		photo := fmt.Sprintf("vantare-services-hub-%d-%d", os.Getpid(), i)
		host, err := StartServicesHost(photo, ServicesOptions{Hub: c.hub})
		if err != nil {
			t.Fatal(err)
		}
		stop, err := pipe.NewEvent()
		if err != nil {
			t.Fatal(err)
		}
		conn, err := pipe.Connect(ServicesPipeName(photo), stop, pipe.IOTimeout)
		if err == nil {
			_, err = ipc.ServicesRead[ipc.SupervisorHello](conn)
			conn.Close()
		}
		if (err == nil) != c.served {
			t.Errorf("%s: %v", c.hub, err)
		}
		host.Close()
		stop.Close()
	}
}

// El acceso queda admitido en cuanto llega, antes de esperar al estado que puede
// tener retenido el temporizador de juego.
func TestAnAccessRequestIsAdmittedBeforeWaitingForTheState(t *testing.T) {
	h := newHarness(t)
	conn, nonce, _ := hub(t, h.ServicesHost)
	// Retenerlo antes de que serve anote la conexión lo pararía sin leer.
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		h.mu.Lock()
		if h.state.connected {
			break
		}
		h.mu.Unlock()
		if time.Now().After(deadline) {
			t.Fatal("sin conexión")
		}
	}
	defer h.mu.Unlock()
	send(t, conn, ipc.ServicesVersion, nonce, ipc.ServicesCommandAccountBegin)
	for deadline := time.Now().Add(5 * time.Second); !h.signingIn(); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("sin admisión mientras el estado está retenido")
		}
	}
}

// El inicio de sesión y la compra abandonados sueltan los servicios a los 10 min.
func TestSignInAndPurchaseWindowsLastTenMinutes(t *testing.T) {
	h := newHarness(t)
	h.setSigningIn(true)
	h.helper.replies[ipc.ServicesCommandPurchase] = ipc.ServicesReply{Result: ipc.ServicesReplyCheckout}
	h.do(ipc.ServicesCommandPurchase)
	begin := h.clock
	for _, c := range []struct {
		after  time.Duration
		within bool
	}{{10*time.Minute - time.Millisecond, true}, {10 * time.Minute, false}} {
		h.clock = begin.Add(c.after)
		if h.signingIn() != c.within || (h.state.origin(h.clock) == originPurchase) != c.within {
			t.Errorf("a %v: acceso %v, compra %v", c.after, h.signingIn(), h.state.origin(h.clock))
		}
	}
}

func TestPruneKeepsAReadOnlyRecordingWithItsWal(t *testing.T) {
	dir := t.TempDir()
	db := filepath.Join(dir, "series-1-1.duckdb")
	for _, path := range []string{db, wal(db)} {
		if err := os.WriteFile(path, []byte("datos"), 0o666); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chmod(db, 0o444); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(db, 0o666) })
	report := pruned(t, dir, at2000, 1, maxBytes)
	if len(report.Items) != 1 || report.Items[0].Result != "error" || !exists(db) || !exists(wal(db)) {
		t.Fatalf("%+v", report.Items)
	}
}

func TestOnlyOwnOldTemporariesAreSwept(t *testing.T) {
	dir := t.TempDir()
	old := time.Now().Add(-11 * time.Minute)
	files := map[string]struct {
		age   time.Time
		swept bool
	}{
		"recording-status.1-2.tmp":     {old, true},
		"recording-volume.3-4.tmp":     {old, true},
		"recording-volume.3-4.link":    {old, true},
		"recording-status.5-6.tmp":     {time.Now().Add(-9 * time.Minute), false},
		"recording-status.a-b.tmp":     {old, false},
		"recording-status.1-2.link":    {old, false},
		"recording-status.1-2.tmp.bak": {old, false},
		"otro.1-2.tmp":                 {old, false},
		statusFile:                     {old, false},
	}
	for name, f := range files {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, nil, 0o666); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, f.age, f.age); err != nil {
			t.Fatal(err)
		}
	}
	cleanTemporary(dir)
	for name, f := range files {
		if exists(filepath.Join(dir, name)) == f.swept {
			t.Errorf("%s: barrido %v", name, !f.swept)
		}
	}
}

// El estado solo sustituye al anterior si el disco confirma el temporal.
func TestAStatusThatIsNotSyncedDoesNotReplaceTheOld(t *testing.T) {
	previous := syncFile
	defer func() { syncFile = previous }()
	s := newStatus(t.TempDir(), 1, pruneReport{})
	syncFile = func(*os.File) error { return errors.New("disco") }
	if err := s.persist(nil); err == nil || exists(filepath.Join(s.directory, statusFile)) {
		t.Fatalf("publicado sin confirmar: %v", err)
	}
}

func TestAVolumeWithoutHardLinksDisablesOnlyTheRecording(t *testing.T) {
	previous := linkFile
	defer func() { linkFile = previous }()
	linkFile = func(string, string) error { return errors.New("sin enlaces") }
	dir := t.TempDir()
	r := StartSeriesRecording(dir, 3, self)
	defer r.Finish()
	state, cause := said(t, dir)
	if r.worker != nil || state != "degraded" || cause != "volumen sin enlaces duros (NTFS/ReFS)" {
		t.Fatal(state, cause)
	}
}

// Una cola desconectada es un writer caído, aunque storage no haya fallado.
func TestADisconnectedQueueEndsTheRecording(t *testing.T) {
	t.Setenv(fakeEnv, "1")
	dir := t.TempDir()
	r := StartSeriesRecording(dir, 4, self)
	defer r.Finish()
	r.queue.Close()
	r.acquire(1, 130)
	if event := r.RecordingEvent(); !r.failed || event == nil || event.State != ipc.RecordingEventStateNotStarted {
		t.Fatal(r.failed, event)
	}
	eventually(t, dir, "degraded", writerDown)
}
