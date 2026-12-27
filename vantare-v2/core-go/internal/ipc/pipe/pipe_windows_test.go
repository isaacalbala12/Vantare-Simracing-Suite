package pipe

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

var testSequence atomic.Uint64

func testListener(t *testing.T, timeout time.Duration) (string, *Event, *Listener, *Pipe) {
	t.Helper()
	name := fmt.Sprintf("vantare-test-go-%d-%d", os.Getpid(), testSequence.Add(1))
	stop, err := NewEvent()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stop.Set(); _ = stop.Close() })
	listener, err := NewListener(name, stop, timeout)
	if err != nil {
		t.Fatal(err)
	}
	server, err := listener.Instance()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Close() })
	return name, stop, listener, server
}
func TestACLAndFirstInstance(t *testing.T) {
	name, stop, listener, server := testListener(t, IOTimeout)
	descriptor, err := windows.GetSecurityInfo(server.handle, windows.SE_KERNEL_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	sid, err := currentUserSID()
	if err != nil {
		t.Fatal(err)
	}
	sddl := descriptor.String()
	// Windows abrevia al escribir SDDL el SID del Administrador integrado (RID
	// 500) como LA.
	trustee := strings.TrimSuffix(sddl[strings.LastIndex(sddl, ";")+1:], ")")
	if !strings.HasPrefix(sddl, "D:P(") || strings.Count(sddl, "(") != 1 ||
		(trustee != sid && !(trustee == "LA" && strings.HasSuffix(sid, "-500"))) {
		t.Fatalf("la DACL no concede acceso exclusivamente al usuario actual: %s", sddl)
	}
	impostor, err := NewListener(name, stop, IOTimeout)
	if err != nil {
		t.Fatal(err)
	}
	if duplicate, err := impostor.Instance(); err == nil {
		duplicate.Close()
		t.Fatal("un segundo listener adquirió el nombre")
	}
	next, err := listener.Instance()
	if err != nil {
		t.Fatal(err)
	}
	defer next.Close()
}
func TestPeersAndCancellation(t *testing.T) {
	name, stop, _, server := testListener(t, 100*time.Millisecond)
	client, err := Connect(name, stop, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if err = server.Accept(); err != nil {
		t.Fatal(err)
	}
	image, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, get := range []func() (Peer, error){server.ClientPeer, client.ServerPeer} {
		peer, err := get()
		if err != nil || peer.PID != uint32(os.Getpid()) || !peer.IsImage(image) || peer.IsImage(image+".missing") {
			t.Fatalf("PID/imagen inválido: %v", err)
		}
	}
	if _, err = client.Write([]byte("ok")); err != nil {
		t.Fatal(err)
	}
	var data [2]byte
	if _, err = io.ReadFull(server, data[:]); err != nil || string(data[:]) != "ok" {
		t.Fatalf("E/S: %q, %v", data, err)
	}
	if _, err = server.Read(data[:]); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("plazo: %v", err)
	}
	wait := make(chan error, 1)
	go func() { _, err := client.Read(data[:]); wait <- err }()
	stop.Set()
	select {
	case err = <-wait:
		if !errors.Is(err, windows.ERROR_CONNECTION_ABORTED) {
			t.Fatalf("cancelación: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("cancelación bloqueada")
	}
}
func TestSilentAcceptStops(t *testing.T) {
	_, stop, _, server := testListener(t, IOTimeout)
	done := make(chan error, 1)
	go func() { done <- server.Accept() }()
	stop.Set()
	select {
	case err := <-done:
		if !errors.Is(err, windows.ERROR_CONNECTION_ABORTED) {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("Accept quedó bloqueado")
	}
}

// connected es un servidor conectado con su cliente.
func connected(t *testing.T) (server, client *Pipe) {
	t.Helper()
	name, stop, _, server := testListener(t, 150*time.Millisecond)
	client, err := Connect(name, stop, 150*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { client.Close() })
	if err := server.Accept(); err != nil {
		t.Fatal(err)
	}
	return server, client
}

func TestCloseIsEndOfStream(t *testing.T) {
	server, client := connected(t)
	if _, err := server.Write([]byte("hola")); err != nil {
		t.Fatal(err)
	}
	var data [4]byte
	if _, err := io.ReadFull(client, data[:]); err != nil || string(data[:]) != "hola" {
		t.Fatal(string(data[:]), err)
	}
	server.Close()
	if _, err := client.Read(data[:]); err != io.EOF {
		t.Fatal(err)
	}
	if _, err := server.Read(data[:]); !errors.Is(err, os.ErrClosed) {
		t.Fatal(err)
	}
}

func TestWriteToAPeerThatNeverReadsTimesOut(t *testing.T) {
	server, _ := connected(t)
	chunk := make([]byte, buffer)
	for range 100 {
		if _, err := server.Write(chunk); err != nil {
			if !errors.Is(err, os.ErrDeadlineExceeded) {
				t.Fatal(err)
			}
			return
		}
	}
	t.Fatal("el búfer de la tubería no se llenó")
}

// Por SMB local una tubería es un cliente remoto: la nuestra lo rechaza. La de
// control, sin PIPE_REJECT_REMOTE_CLIENTS, demuestra que el camino existe.
func TestRemoteClientsAreRejected(t *testing.T) {
	host, err := os.Hostname()
	if err != nil {
		t.Fatal(err)
	}
	open := func(name string) error {
		path, err := windows.UTF16PtrFromString(`\\` + host + `\pipe\` + name)
		if err != nil {
			t.Fatal(err)
		}
		h, err := windows.CreateFile(path, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING, 0, 0)
		if err == nil {
			windows.CloseHandle(h)
		}
		return err
	}
	control := fmt.Sprintf("vantare-test-go-remote-%d", os.Getpid())
	path, err := windows.UTF16PtrFromString(`\\.\pipe\` + control)
	if err != nil {
		t.Fatal(err)
	}
	h, err := windows.CreateNamedPipe(path, windows.PIPE_ACCESS_DUPLEX, 0, 1, 512, 512, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(h)
	if err := open(control); err != nil {
		t.Skip("sin SMB local no hay cliente remoto que probar:", err)
	}
	name, _, _, _ := testListener(t, IOTimeout)
	if err := open(name); !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		t.Fatalf("un cliente remoto entró o falló por otra causa: %v", err)
	}
}

func TestImageIsComparedByItsRealPath(t *testing.T) {
	dir := t.TempDir()
	real := filepath.Join(dir, "destino", "Programa.exe")
	if err := os.MkdirAll(filepath.Dir(real), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{real, filepath.Join(dir, "destino", "Otro.exe")} {
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(dir, "union")
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, filepath.Dir(real)).CombinedOutput(); err != nil {
		t.Fatal(string(out), err)
	}
	t.Cleanup(func() { os.Remove(link) })
	p := Peer{PID: 1, Image: real}
	for _, expected := range []string{real, strings.ToUpper(real), filepath.Join(link, "programa.exe")} {
		if !p.IsImage(expected) {
			t.Error("no reconoce", expected)
		}
	}
	for _, expected := range []string{"", filepath.Join(dir, "destino", "Otro.exe"), filepath.Join(dir, "no-existe.exe")} {
		if p.IsImage(expected) {
			t.Error("acepta", expected)
		}
	}
	if (Peer{}).IsImage("") {
		t.Error("un par sin imagen no es de fiar")
	}
	other := filepath.Join(dir, "destino", "Otro.exe")
	if !p.IsAny(other, filepath.Join(link, "programa.exe")) || !p.IsAny(other, real) || p.IsAny(other, "") || p.IsAny() {
		t.Error("varias rutas: vale cualquiera, y solo ellas")
	}
	// Más larga que el primer búfer.
	long := `\\?\` + dir
	for range 5 {
		long = filepath.Join(long, strings.Repeat("x", 100))
	}
	if err := os.MkdirAll(long, 0o755); err != nil {
		t.Fatal(err)
	}
	long = filepath.Join(long, "Programa.exe")
	if err := os.WriteFile(long, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if !(Peer{Image: long}).IsImage(strings.ToLower(long)) || (Peer{Image: long}).IsImage(real) {
		t.Error("ruta larga")
	}
}

// Windows reutiliza el valor de un handle cerrado en cuanto puede: ni Set ni
// Close de la señal vieja pueden tocar la nueva.
func TestClosedEventNeverTouchesAReusedHandle(t *testing.T) {
	for range 200 {
		old, err := NewEvent()
		if err != nil {
			t.Fatal(err)
		}
		value := old.handle
		if err := old.Close(); err != nil {
			t.Fatal(err)
		}
		fresh, err := NewEvent()
		if err != nil {
			t.Fatal(err)
		}
		reused := fresh.handle == value
		old.Set()
		signaled := fresh.IsSet()
		if err := errors.Join(old.Close(), fresh.Close()); err != nil {
			t.Fatal(err)
		}
		if signaled {
			t.Fatal("una señal cerrada activó la nueva")
		}
		if reused {
			return
		}
	}
	t.Skip("Windows no reutilizó ningún handle")
}

func TestCloseWaitsForTheLastWaiterBeforeReleasingTheHandle(t *testing.T) {
	stop, err := NewEvent()
	if err != nil {
		t.Fatal(err)
	}
	h, ok := stop.use()
	if !ok {
		t.Fatal("señal nueva cerrada")
	}
	if err := stop.Close(); err != nil {
		t.Fatal(err)
	}
	if rc, err := windows.WaitForSingleObject(h, 0); err != nil || rc != uint32(windows.WAIT_TIMEOUT) {
		t.Fatalf("el handle en uso se cerró: %v %v", rc, err)
	}
	stop.Set() // quien espera todavía puede despertar
	if rc, _ := windows.WaitForSingleObject(h, 0); rc != windows.WAIT_OBJECT_0 {
		t.Fatal("la señal no llegó al que esperaba")
	}
	stop.release()
	if stop.handle != 0 {
		t.Fatal("el handle no se cerró al soltarlo")
	}
	if _, ok := stop.use(); ok || !stop.IsSet() {
		t.Fatal("una señal cerrada cuenta como parada")
	}
}
