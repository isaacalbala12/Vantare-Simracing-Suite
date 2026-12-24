package launcher

import (
	"testing"
	"time"

	"golang.org/x/sys/windows"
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

func alive(t *testing.T, p *Processes, profile string) bool {
	t.Helper()
	has, err := p.HasProfile(profile)
	check(t, err)
	return has
}

// Cerrar un perfil no toca lo registrado por otros.
func TestClosingTouchesOnlyTheRequestedProfile(t *testing.T) {
	p := &Processes{}
	for _, profile := range []string{"a", "b", "c"} {
		owned(t, p, profile)
	}
	check(t, p.CloseProfile("a"))
	if alive(t, p, "a") || !alive(t, p, "b") || !alive(t, p, "c") {
		t.Fatal("cierre del perfil")
	}
	check(t, p.ForceClose([]string{"b"}))
	for deadline := time.Now().Add(waitLimit); alive(t, p, "b"); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("el cierre forzado no cerró")
		}
	}
	if !alive(t, p, "c") {
		t.Fatal("cierre forzado de otro perfil")
	}
}

// Un PID propio entre varios no autoriza a reiniciar.
func TestOwnershipNeedsEveryPID(t *testing.T) {
	p := &Processes{}
	path := helperCopy(t, t.TempDir())
	process, err := command(path, []string{"helper-wait"})
	check(t, err)
	t.Cleanup(func() { _ = process.Kill() })
	identity, err := Canonicalize(path)
	check(t, err)
	p.Record("qa", "fixture", identity, process)
	mine, other := uint32(process.Pid), uint32(external(t, path).Process.Pid)
	for name, c := range map[string]struct {
		pids []uint32
		want bool
	}{"propio": {[]uint32{mine}, true}, "mezcla": {[]uint32{mine, other}, false}, "ajeno": {[]uint32{other}, false}, "ninguno": {nil, false}} {
		if got, err := p.Owns(path, c.pids); err != nil || got != c.want {
			t.Error(name, got, err)
		}
	}
	if p.Restart(path, []uint32{mine, other}) == nil || !alive(t, p, "qa") {
		t.Fatal("reinició con un proceso ajeno abierto")
	}
	// Ni el PID propio vale para otro ejecutable.
	if owns, err := p.Owns(helperCopy(t, t.TempDir()), []uint32{mine}); err != nil || owns {
		t.Fatal("propio de otra ruta", owns, err)
	}
	// Reiniciar cierra los PID pedidos y nada más.
	owned(t, p, "otra")
	check(t, p.Restart(path, []uint32{mine}))
	if alive(t, p, "qa") || !alive(t, p, "otra") {
		t.Fatal("reinicio de una app")
	}
}

// El registro tiene tope y olvida lo que ya terminó.
func TestRegistryIsBoundedAndForgetsTheDead(t *testing.T) {
	p := &Processes{}
	owned(t, p, "qa")
	one := p.started[0]
	for len(p.started) < 255 {
		p.started = append(p.started, one)
	}
	check(t, p.Available())
	p.started = append(p.started, one)
	if p.Available() == nil {
		t.Fatal("más de 256 procesos")
	}
	p.started = p.started[:1]
	check(t, one.child.process.Kill())
	for deadline := time.Now().Add(waitLimit); alive(t, p, "qa"); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("conserva un proceso muerto")
		}
	}
	if owns, err := p.Owns(one.path, []uint32{one.child.pid()}); err != nil || owns {
		t.Fatal("un proceso muerto sigue siendo propio", owns, err)
	}
	if _, err := p.Status(one.child.pid()); err == nil {
		t.Fatal("estado de un proceso olvidado")
	}
}

// Un proceso que muere mientras se enumera no cuenta como abierto.
func TestADeadProcessIsNotRunning(t *testing.T) {
	path := helperCopy(t, t.TempDir())
	external(t, path)
	if pids, err := RunningAll(path); err != nil || len(pids) != 1 {
		t.Fatal(pids, err)
	}
	previous := exitCodeOf
	t.Cleanup(func() { exitCodeOf = previous })
	exitCodeOf = func(_ windows.Handle, code *uint32) error { *code = 0; return nil }
	if pids, err := RunningAll(path); err != nil || len(pids) != 0 {
		t.Fatal("muerto contado como abierto", pids, err)
	}
}
