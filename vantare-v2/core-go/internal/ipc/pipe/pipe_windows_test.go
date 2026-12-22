package pipe

import (
	"errors"
	"fmt"
	"io"
	"os"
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
