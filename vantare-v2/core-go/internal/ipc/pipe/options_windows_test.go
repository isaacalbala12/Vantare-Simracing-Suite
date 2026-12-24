package pipe

import (
	"errors"
	"runtime"
	"testing"

	"golang.org/x/sys/windows"
)

// Un cliente remoto no se puede probar sin SMB local: se comprueba con qué se
// crea cada instancia.
func TestEveryInstanceRefusesRemoteClients(t *testing.T) {
	original := createNamedPipe
	defer func() { createNamedPipe = original }()
	type options struct{ open, mode uint32 }
	var created []options
	createNamedPipe = func(name *uint16, open, mode, instances, out, in, wait uint32, sa *windows.SecurityAttributes) (windows.Handle, error) {
		if sa == nil || sa.SecurityDescriptor == nil {
			t.Error("instancia sin DACL propia")
		}
		created = append(created, options{open, mode})
		return original(name, open, mode, instances, out, in, wait, sa)
	}
	_, _, listener, _ := testListener(t, IOTimeout)
	next, err := listener.Instance()
	if err != nil {
		t.Fatal(err)
	}
	defer next.Close()
	const duplex = windows.PIPE_ACCESS_DUPLEX | windows.FILE_FLAG_OVERLAPPED
	want := []options{{duplex | windows.FILE_FLAG_FIRST_PIPE_INSTANCE, windows.PIPE_REJECT_REMOTE_CLIENTS},
		{duplex, windows.PIPE_REJECT_REMOTE_CLIENTS}}
	if len(created) != 2 || created[0] != want[0] || created[1] != want[1] {
		t.Fatalf("%#x", created)
	}
}

// El servidor no puede hacerse pasar por quien se conecta: el cliente solo
// presta una identidad anónima.
func TestTheServerCannotImpersonateTheClient(t *testing.T) {
	server, client := connected(t)
	if _, err := client.Write([]byte{1}); err != nil {
		t.Fatal(err)
	}
	var one [1]byte
	if _, err := server.Read(one[:]); err != nil {
		t.Fatal(err)
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	impersonate := windows.NewLazySystemDLL("advapi32.dll").NewProc("ImpersonateNamedPipeClient")
	if ok, _, err := impersonate.Call(uintptr(server.handle)); ok == 0 {
		t.Fatal(err)
	}
	defer func() {
		if err := windows.RevertToSelf(); err != nil {
			t.Fatal(err)
		}
	}()
	var token windows.Token
	err := windows.OpenThreadToken(windows.CurrentThread(), windows.TOKEN_QUERY, true, &token)
	if err == nil {
		token.Close()
	}
	if !errors.Is(err, windows.ERROR_CANT_OPEN_ANONYMOUS) {
		t.Fatal("el servidor obtuvo la identidad del cliente:", err)
	}
}
