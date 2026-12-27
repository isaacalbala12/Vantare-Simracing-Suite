package supervisor

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
)

// Worker owns the cancellation and cleanup of a session-scoped service.
type Worker interface {
	RequestShutdown()
	PollShutdown() (bool, error)
	ForceOnExit()
}

type Service struct {
	Name      string
	Program   Program
	Policy    Policy
	Bootstrap []byte
	BootToken string
	cmd       *exec.Cmd
	input     io.WriteCloser
	handle    windows.Handle
	// ReadyRoot: instalación donde se publica que la sesión está abierta.
	ReadyRoot string
	// Wanted: si su ajuste está encendido; nil, siempre.
	Wanted func() bool
	// Env: variables que se añaden a las heredadas.
	Env []string
}

func (s *Service) spawn() error {
	cmd := exec.Command(s.Program.Path, s.Program.Args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: noWindow}
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	cmd.Env = slices.DeleteFunc(os.Environ(), func(entry string) bool {
		key, _, _ := strings.Cut(entry, "=")
		return strings.EqualFold(key, "VANTARE_BOOT_TOKEN")
	})
	cmd.Env = append(cmd.Env, s.Env...)
	if s.BootToken != "" {
		cmd.Env = append(cmd.Env, "VANTARE_BOOT_TOKEN="+s.BootToken)
	}
	input, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		input.Close()
		return err
	}
	handle, err := processHandle(cmd.Process)
	if err == nil && len(s.Bootstrap) > 0 {
		_, err = input.Write(s.Bootstrap)
	}
	if err != nil {
		cmd.Process.Kill()
		cmd.Wait()
		if heldExit(cmd.ProcessState.ExitCode()) {
			err = errors.Join(err, windows.ERROR_SHARING_VIOLATION)
		}
		return err
	}
	s.cmd, s.input, s.handle = cmd, input, handle
	logf("%s en marcha (pid %d)", s.Name, cmd.Process.Pid)
	return nil
}

// heldError: el ejecutable no se pudo abrir porque otro lo tiene cogido.
func heldError(err error) bool {
	return errors.Is(err, windows.ERROR_ACCESS_DENIED) || errors.Is(err, windows.ERROR_SHARING_VIOLATION) ||
		errors.Is(err, windows.ERROR_LOCK_VIOLATION)
}

// heldExit: lo mismo visto por el cargador de Windows, que mata al hijo al no
// poder abrir un archivo suyo (acceso denegado, uso compartido o bloqueo).
func heldExit(code int) bool {
	switch windows.NTStatus(uint32(code)) {
	case windows.STATUS_ACCESS_DENIED, windows.STATUS_SHARING_VIOLATION, windows.STATUS_FILE_LOCK_CONFLICT:
		return true
	}
	return false
}

func (s *Service) eof() {
	if s.input != nil {
		_ = s.input.Close()
		s.input = nil
	}
}

func (s *Service) collect() (int, error) {
	s.eof()
	err := s.cmd.Wait()
	code := -1
	if s.cmd.ProcessState != nil {
		code = s.cmd.ProcessState.ExitCode()
	}
	s.cmd, s.handle = nil, 0
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		err = nil
	}
	return code, err
}

func (s *Service) poll() (bool, int, error) {
	if s.cmd == nil {
		return false, 0, nil
	}
	ready, err := signaled(s.handle)
	if !ready || err != nil {
		return false, 0, err
	}
	code, err := s.collect()
	return true, code, err
}

func (s *Service) force(grace time.Duration) (bool, error) {
	if s.cmd == nil {
		return true, nil
	}
	if done, code, err := s.poll(); done || err != nil {
		if done && err == nil {
			reportClose(s.Name, code)
		}
		return done, err
	}
	if err := s.cmd.Process.Kill(); err != nil {
		// Windows lo niega si el proceso ya está terminando: falta poco para que salga.
		if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
			_, _ = windows.WaitForSingleObject(s.handle, 2_000)
		}
		if done, code, waitErr := s.poll(); done && waitErr == nil {
			reportClose(s.Name, code)
			return true, nil
		}
		return false, err
	}
	code, err := s.collect()
	if err != nil {
		return true, err
	}
	if code == 0 {
		reportClose(s.Name, code)
		return true, nil
	}
	logf("%s no terminó en %s: se le mata", s.Name, grace)
	return true, fmt.Errorf("cierre forzado de %s tras %s", s.Name, grace)
}

func reportClose(name string, code int) {
	if code == 0 {
		logf("%s cerrado", name)
	} else {
		logf("%s cerró con exit code: %d", name, code)
	}
}
func logf(format string, args ...any) { fmt.Fprintf(os.Stderr, "vantare: "+format+"\n", args...) }

type driver struct {
	machine                *Session
	services               []Service
	workers                []Worker
	stop, closing, openHub windows.Handle
	primary, closed        error
	opened                 bool // ya se publicó session-ready
}

func supervise(services []Service, workers []Worker, stopEvent, closingEvent, hubEvent windows.Handle, grace time.Duration, allowed func() bool, setupError error) (int, error) {
	policies := make([]Policy, len(services))
	hubIndex := -1
	for i, s := range services {
		policies[i] = s.Policy
		if s.Name == "Hub" {
			hubIndex = i
		}
	}
	d := driver{machine: NewSession(policies, grace, time.Now()), services: services, workers: workers, stop: stopEvent, closing: closingEvent, openHub: hubEvent}
	defer func() {
		for i := range d.services {
			s := &d.services[i]
			if s.cmd != nil {
				if _, err := s.force(grace); err != nil {
					logf("%s: no se pudo recoger al salir: %v", s.Name, err)
				}
			}
		}
	}()
	if setupError != nil {
		d.fail(setupError)
	}
	for {
		for i, s := range d.services {
			if s.Wanted != nil {
				d.machine.want(i, s.Wanted())
			}
		}
		if !d.machine.stopping {
			if d.openHub != 0 && hubIndex >= 0 {
				if ready, err := signaled(d.openHub); err != nil {
					d.fail(err)
				} else if ready {
					d.step(event{kind: openHub, index: hubIndex})
				}
			}
			if !d.machine.stopping {
				d.wait(0)
			}
		}
		workersDone := false
		if d.machine.stopping {
			workersDone = d.pollWorkers()
		}
		d.step(event{kind: tick, permitted: allowed != nil && allowed(), workersDone: workersDone})
		d.observe()
		d.announceOpened(time.Now())
		if d.machine.finished {
			break
		}
		d.wait(d.machine.waitFor(time.Now()))
	}
	if d.primary != nil {
		return 1, d.primary
	}
	code := 0
	switch d.machine.reason {
	case Finished:
		logf("%s terminó: se cierra todo", d.services[d.machine.reasonIndex].Name)
	case Exhausted:
		logf("%s: presupuesto de reinicios agotado, se para", d.services[d.machine.reasonIndex].Name)
		code = 1
	}
	if d.closed != nil {
		return 1, d.closed
	}
	return code, nil
}

func (d *driver) fail(err error) {
	if d.machine.stopping {
		d.closeError(err)
		return
	}
	d.primary = err
	d.step(event{kind: stop, reason: Failed})
}

func (d *driver) closeError(err error) {
	if d.closed == nil {
		d.closed = err
	}
}

func (d *driver) step(e event) {
	pending := d.machine.step(e, time.Now())
	for len(pending) > 0 {
		a := pending[0]
		pending = pending[1:]
		switch a.kind {
		case stopWorkers:
			d.requestWorkers()
		case forceWorkers:
			logf("plazo global agotado: worker de sesión no respondió; salida forzada")
			d.requestWorkers()
			for _, w := range d.workers {
				if w != nil {
					w.ForceOnExit()
				}
			}
			d.workers = nil
			d.closeError(errors.New("worker de sesión fuera de plazo"))
		default:
			s := &d.services[a.index]
			switch a.kind {
			case spawn:
				if d.machine.stopping || d.machine.children[a.index].state != spawning {
					continue
				}
				outcome := event{kind: started, index: a.index}
				if err := s.spawn(); err != nil {
					logf("%s: no arranca: %v", s.Name, err)
					outcome.kind, outcome.held = spawnFailed, heldError(err)
				}
				pending = append(pending, d.machine.step(outcome, time.Now())...)
			case closeChild:
				logf("EOF solicitado: %s", s.Name)
				s.eof()
			case kill:
				if d.machine.children[a.index].state != killing {
					continue
				}
				done, err := s.force(d.machine.grace)
				if err != nil {
					logf("%s no se pudo cerrar: %v", s.Name, err)
					switch {
					case !d.machine.stopping:
						logf("%s revocado: cierre fallido: %v", s.Name, err)
					case s.Policy.Producer:
						d.closeError(err)
					}
				}
				pending = append(pending, d.machine.step(event{kind: killed, index: a.index, success: done}, time.Now())...)
			case giveUp:
				logf("%s: reinicios agotados, se queda parado", s.Name)
			case hold:
				logf("%s: archivo retenido (¿antivirus?); no cuenta como reinicio, otro intento en %s", s.Name, a.delay)
			case backoff:
				logf("%s: reinicio en %s", s.Name, a.delay)
			}
		}
	}
}

func (d *driver) requestWorkers() {
	if d.closing != 0 {
		if err := windows.SetEvent(d.closing); err != nil {
			logf("avisar del cierre: %v", err)
		}
	}
	for _, w := range d.workers {
		if w != nil {
			// Who takes the deadline gets it before the order to stop.
			if bounded, ok := w.(interface{ closeBy(time.Time) }); ok {
				bounded.closeBy(d.machine.deadline)
			}
			w.RequestShutdown()
		}
	}
}

func (d *driver) pollWorkers() bool {
	allDone := true
	for i, w := range d.workers {
		if w == nil {
			continue
		}
		done, err := w.PollShutdown()
		if err != nil {
			d.closeError(err)
		}
		if done && err == nil {
			d.workers[i] = nil
		} else {
			allDone = false
		}
	}
	return allDone
}

func (d *driver) observe() {
	for i := range d.services {
		s := &d.services[i]
		done, code, err := s.poll()
		if err != nil {
			if s.Policy.Optional || s.Policy.Persistent {
				logf("%s: %v", s.Name, err)
			} else {
				d.fail(err)
				continue
			}
		}
		if !done {
			continue
		}
		c := d.machine.children[i]
		if c.state == closing || c.state == killing {
			reportClose(s.Name, code)
		} else if code != 0 {
			logf("%s cayó: exit code: %d", s.Name, code)
		} else if !s.Policy.StopOnSuccess {
			logf("%s salió: no se reinicia", s.Name)
		}
		e := event{kind: exited, index: i, success: code == 0, held: heldExit(code)}
		if s.Name == "Hub" {
			switch code {
			case 10:
				e.kind, e.reason = stop, Stopped
			case 11:
				e.kind = detached
			}
		}
		d.step(e)
	}
}

func (d *driver) wait(timeout time.Duration) {
	var handles [16]windows.Handle
	waiting := handles[:0]
	listen := !d.machine.stopping && d.stop != 0
	if listen {
		waiting = append(waiting, d.stop)
	}
	for _, s := range d.services {
		if s.handle != 0 {
			waiting = append(waiting, s.handle)
		}
	}
	status, err := waitOn(waiting, timeout)
	if err != nil {
		d.fail(err)
		time.Sleep(min(timeout, 25*time.Millisecond))
	} else if listen && status == windows.WAIT_OBJECT_0 {
		d.step(event{kind: stop, reason: Stopped})
	}
}
