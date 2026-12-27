package runtimeservice

import (
	"fmt"
	"os"
	"testing"
	"time"

	"vantare/core/internal/ipc"
	"vantare/core/internal/ipc/pipe"
)

// Un pánico atendiendo al Hub cae solo esa parte: el proceso sigue, el cerrojo
// queda libre y el cierre termina.
func TestAPanicServingTheHubDoesNotTakeTheProcessDown(t *testing.T) {
	photo := fmt.Sprintf("vantare-services-panic-%d", os.Getpid())
	host, err := StartServicesHost(photo, ServicesOptions{
		ReadPolicy: func(ipc.CoreLink, *pipe.Event) (ipc.Policy, error) { panic("política") },
		Accept:     func(pipe.Peer, string) bool { return true },
	})
	if err != nil {
		t.Fatal(err)
	}
	stop, err := pipe.NewEvent()
	if err != nil {
		t.Fatal(err)
	}
	defer stop.Close()
	conn, err := pipe.Connect(ServicesPipeName(photo), stop, pipe.IOTimeout)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	hello, err := ipc.ServicesRead[ipc.SupervisorHello](conn)
	if err != nil {
		t.Fatal(err)
	}
	err = ipc.ServicesWrite(conn, ipc.ServicesRequest{Version: ipc.ServicesVersion, Sequence: 1, Nonce: hello.Nonce, Command: command(ipc.ServicesCommandProbe)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ipc.ServicesRead[ipc.ServicesResponse](conn); err == nil {
		t.Fatal("la petición que cayó no puede responder")
	}
	for deadline := time.Now().Add(10 * time.Second); !host.mu.TryLock(); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("el estado quedó bloqueado")
		}
	}
	host.mu.Unlock()
	host.Close()
	// La tubería no queda abierta: el nombre vuelve a estar libre.
	again, err := StartServicesHost(photo, ServicesOptions{})
	if err != nil {
		t.Fatal(err)
	}
	again.Close()
}

// El hilo de estado cae sin tirar el núcleo y el cierre no lo espera.
func TestAPanicWritingTheStatusDoesNotTakeTheProcessDown(t *testing.T) {
	p := spawnStatusWith(func(*status, *gate) error { panic("disco") })
	p.replace(status{})
	select {
	case <-p.done:
	case <-time.After(10 * time.Second):
		t.Fatal("no terminó")
	}
	p.finish()
}
