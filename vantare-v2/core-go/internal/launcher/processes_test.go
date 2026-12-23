package launcher

import (
	"testing"
	"time"
)

// owned registra un proceso de prueba vivo y devuelve su espera.
func owned(t *testing.T, p *Processes, profile string) func() {
	t.Helper()
	path := helperCopy(t, t.TempDir())
	process, err := command(path, []string{"helper-wait"})
	check(t, err)
	identity, err := Canonicalize(path)
	check(t, err)
	p.Record(profile, "fixture", identity, process)
	t.Cleanup(func() { _ = process.Kill() })
	return func() { _, _ = process.Wait() }
}

// El residente no espera a un registro ocupado: lo desconoce y sigue.
func TestBusyRegistryNeverBlocksTheResident(t *testing.T) {
	p := &Processes{}
	exited := owned(t, p, "closing")
	p.mu.Lock()
	done := make(chan error, 2)
	go func() {
		_, err := p.LiveProfiles([]string{"closing"})
		done <- err
		done <- p.ForceClose([]string{"closing"})
	}()
	for range 2 {
		select {
		case err := <-done:
			if err == nil {
				t.Error("un registro ocupado se dio por observado")
			}
		case <-time.After(waitLimit):
			t.Fatal("bloqueado con el registro ocupado")
		}
	}
	// El cierre forzado reintenta: si se libera a tiempo, cierra.
	time.AfterFunc(25*time.Millisecond, p.mu.Unlock)
	check(t, p.ForceClose([]string{"closing"}))
	exited()
}
