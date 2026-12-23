package launcher

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/windows"
)

// child es un proceso creado por nosotros. Guarda el handle original de
// CreateProcess: nunca se reabre ni se cierra nada a partir de un PID.
type child struct {
	process *os.Process
	state   *os.ProcessState // con el proceso ya recogido
}

func (c *child) pid() uint32 { return uint32(c.process.Pid) }

// poll devuelve nil mientras siga vivo; al terminar lo recoge sin bloquear.
func (c *child) poll() (*uint32, error) {
	if c.state == nil {
		var event uint32
		var waitErr error
		if err := c.process.WithHandle(func(handle uintptr) {
			event, waitErr = windows.WaitForSingleObject(windows.Handle(handle), 0)
		}); err != nil {
			return nil, err
		}
		if waitErr != nil || event != windows.WAIT_OBJECT_0 {
			return nil, waitErr
		}
		if err := c.wait(); err != nil {
			return nil, err
		}
	}
	code := uint32(c.state.ExitCode())
	return &code, nil
}

func (c *child) wait() error {
	state, err := c.process.Wait()
	c.state = state
	return err
}

// release suelta el handle sin cerrar el proceso.
func (c *child) release() {
	if c.state == nil {
		_ = c.process.Release()
	}
}

// exitText es el Display de ExitStatus de Rust en Windows.
func exitText(code uint32) string {
	if code&0x8000_0000 != 0 {
		return fmt.Sprintf("exit code: %#x", code)
	}
	return fmt.Sprintf("exit code: %d", code)
}

type started struct {
	profile, app, path string
	child              *child
}

const startedLimit = 256

// Processes es el registro de procesos iniciados en esta sesión. Un PID
// observado nunca concede cierre: solo los handles guardados aquí.
type Processes struct {
	mu      sync.Mutex
	started []started
}

// Available recoge los terminados y comprueba que cabe otro.
func (p *Processes) Available() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := p.reap(); err != nil {
		return err
	}
	if len(p.started) >= startedLimit {
		return errors.New("límite de procesos iniciados alcanzado")
	}
	return nil
}

// Record toma la propiedad de un proceso ya arrancado; path es su identidad canónica.
func (p *Processes) Record(profile, app, path string, process *os.Process) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.started = append(p.started, started{profile, app, path, &child{process: process}})
}

// Status devuelve el código de salida, o nil si sigue vivo.
func (p *Processes) Status(pid uint32) (*uint32, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, s := range p.started {
		if s.child.pid() == pid {
			code, err := s.child.poll()
			if err != nil {
				return nil, fmt.Errorf("observar proceso iniciado: %w", err)
			}
			return code, nil
		}
	}
	return nil, errors.New("proceso iniciado no registrado")
}

// Owns indica si todos los PID vivos de ese ejecutable son nuestros.
func (p *Processes) Owns(path string, pids []uint32) (bool, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.owns(path, pids)
}

func (p *Processes) owns(path string, pids []uint32) (bool, error) {
	if err := p.reap(); err != nil {
		return false, err
	}
	expected, err := Canonicalize(path)
	if err != nil {
		return false, fmt.Errorf("identidad de app: %w", err)
	}
	for _, pid := range pids {
		if !slices.ContainsFunc(p.started, func(s started) bool {
			return s.child.pid() == pid && equalASCII(s.path, expected)
		}) {
			return false, nil
		}
	}
	return len(pids) > 0, nil
}

var errRegistryBusy = errors.New("procesos Launcher ocupados")

// LiveProfiles observa de una sola vez qué perfiles conservan procesos vivos.
// No espera: con el registro ocupado devuelve un error.
func (p *Processes) LiveProfiles(profiles []string) ([]bool, error) {
	if !p.mu.TryLock() {
		return nil, errRegistryBusy
	}
	defer p.mu.Unlock()
	if err := p.reap(); err != nil {
		return nil, err
	}
	live := make([]bool, len(profiles))
	for _, s := range p.started {
		i := slices.Index(profiles, s.profile)
		if i < 0 {
			return nil, errors.New("registro de procesos con un perfil no reconciliado")
		}
		for ; i < len(profiles); i++ {
			live[i] = live[i] || profiles[i] == s.profile
		}
	}
	return live, nil
}

// HasProfile indica si el perfil tiene procesos propios vivos.
func (p *Processes) HasProfile(profile string) (bool, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := p.reap(); err != nil {
		return false, err
	}
	return slices.ContainsFunc(p.started, func(s started) bool { return s.profile == profile }), nil
}

// CloseProfile termina y recoge solo las apps iniciadas por el perfil.
func (p *Processes) CloseProfile(profile string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.close(func(s started) bool { return s.profile == profile }, true)
}

// ForceClose pide terminar las apps de esos perfiles sin esperar su salida.
// Con el registro ocupado reintenta tres veces a 20 ms y se rinde.
func (p *Processes) ForceClose(profiles []string) error {
	for attempt := 0; !p.mu.TryLock(); attempt++ {
		if attempt == 3 {
			return errRegistryBusy
		}
		time.Sleep(20 * time.Millisecond)
	}
	defer p.mu.Unlock()
	return p.close(func(s started) bool { return slices.Contains(profiles, s.profile) }, false)
}

// Restart cierra una app abierta solo si todos sus PID son nuestros.
func (p *Processes) Restart(path string, pids []uint32) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	owned, err := p.owns(path, pids)
	if err != nil {
		return err
	}
	if !owned {
		return errors.New("no se puede reiniciar una app abierta fuera de Vantare")
	}
	return p.close(func(s started) bool { return slices.Contains(pids, s.child.pid()) }, true)
}

func (p *Processes) close(matches func(started) bool, wait bool) error {
	var failures []string
	for _, s := range p.started {
		if !matches(s) {
			continue
		}
		if err := func() error {
			code, err := s.child.poll()
			if err != nil || code != nil {
				return err
			}
			if err := s.child.process.Kill(); err != nil {
				// Pudo terminar solo entre la observación y la orden.
				if code, pollErr := s.child.poll(); pollErr != nil || code == nil {
					return err
				}
			}
			if wait && s.child.state == nil {
				return s.child.wait()
			}
			return nil
		}(); err != nil {
			failures = append(failures, fmt.Sprintf("cerrar %s: %v", s.app, err))
		}
	}
	if err := p.reap(); err != nil {
		return err
	}
	if len(failures) > 0 {
		return errors.New(strings.Join(failures, "; "))
	}
	return nil
}

func (p *Processes) reap() error {
	var failed error
	p.started = slices.DeleteFunc(p.started, func(s started) bool {
		code, err := s.child.poll()
		if err != nil && failed == nil {
			failed = fmt.Errorf("observar proceso iniciado: %w", err)
		}
		return code != nil
	})
	return failed
}
