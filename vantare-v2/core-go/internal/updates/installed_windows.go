package updates

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"vantare/core/internal/guard"
)

// Installer es el producto instalado: el lanzador raíz (--root) y la sesión de
// la generación activa (--session).
type Installer struct {
	Engine  InstallEngine
	Feed    Feed
	Channel string
	// Session ejecuta la supervisión de la generación activa.
	Session func(root string, args []string, binDir string) (int, error)
	// Signal avisa a la instancia en marcha.
	Signal func(kind, instance string) error
	// OfferRepair pregunta al usuario si quiere reparar.
	OfferRepair func() error
	// NotifyBusy avisa de que otro programa tiene archivos cogidos; sin él solo
	// se anota.
	NotifyBusy func() error

	// Plazos del arranque por confirmar; cero usa los del producto.
	confirmWait, stopWait time.Duration
}

func (i *Installer) instance() string { return "native-" + i.Channel }

func (i *Installer) repair() {
	if err := i.OfferRepair(); err != nil {
		logf("no se pudo ofrecer la reparación: %v", err)
	}
}

// Reintentos de algo ocupado, además de los del propio motor.
const (
	busyTries = 3
	busyPause = 500 * time.Millisecond
)

func patiently(op func() error) error {
	err := op()
	for try := 0; try < busyTries && busy(err); try++ {
		time.Sleep(busyPause)
		err = op()
	}
	return err
}

// fail termina un arranque que no puede seguir. Si algo está ocupado avisa y no
// toca nada; si no, ofrece reparar.
func (i *Installer) fail(err error) (int, error) {
	if !busy(err) {
		i.repair()
	} else if i.NotifyBusy != nil {
		if notice := i.NotifyBusy(); notice != nil {
			logf("no se pudo avisar de que la instalación está ocupada: %v", notice)
		}
	}
	return 1, err
}

func (i *Installer) alreadyRunning() (int, error) {
	if err := i.Signal("launcher-open-hub", i.instance()); err != nil {
		logf("no se pudo pedir el Hub a la instancia en marcha: %v", err)
	}
	return 0, nil
}

// Run atiende los modos --root y --session.
func (i *Installer) Run(args []string) (int, error) {
	if len(args) < 3 {
		return 1, errors.New("Se requiere modo, -Root y ruta absoluta")
	}
	background := len(args) == 4 && args[3] == "--background"
	if args[1] != "-Root" || !filepath.IsAbs(args[2]) || len(args) > 3 && !background {
		return 1, errors.New("Argumentos de instalación inválidos")
	}
	switch args[0] {
	case "--root":
		return i.boot(args[2], background)
	case "--session":
		return i.session(args[2])
	}
	return 1, errors.New("Argumentos de instalación inválidos")
}

func (i *Installer) active(root string) (Installed, string, error) {
	view, err := i.Engine.Active(root)
	if err != nil {
		return Installed{}, "", err
	}
	if view.Generation == "" {
		return Installed{}, "", errors.New("Falta instalación activa")
	}
	if view.Version == "" {
		return Installed{}, "", errors.New("Falta manifiesto activo")
	}
	if view.Engine != 2 {
		return Installed{}, "", errors.New("Motor anterior: ejecuta Reparar con el Setup nuevo")
	}
	if !LowerHex(view.Generation, 32) {
		return Installed{}, "", errors.New("Referencia de generación inválida")
	}
	return view, filepath.Join(root, "generations", view.Generation), nil
}

func (i *Installer) session(root string) (int, error) {
	view, generation, err := i.active(root)
	if err != nil {
		return 1, err
	}
	exe, err := os.Executable()
	if err != nil {
		return 1, err
	}
	bin := filepath.Join(generation, "bin")
	actual, err := os.Stat(exe)
	if err != nil {
		return 1, err
	}
	expected, err := os.Stat(filepath.Join(bin, "vantare.exe"))
	if err != nil {
		return 1, err
	}
	if !os.SameFile(actual, expected) {
		return 1, errors.New("La sesión no es la generación activa")
	}
	if os.Getenv("VANTARE_NATIVE_DATA_ROOT") != view.Data {
		return 1, errors.New("Raíz de datos de sesión incompatible")
	}
	return i.Session(root, []string{
		"--instancia", i.instance(),
		"--launcher-file", filepath.Join(view.Data, "Vantare", "native", "launcher.json"),
		"--", "--live", "--", "--start-hidden",
	}, bin)
}

// child es una sesión lanzada por la raíz; done se cierra cuando ha salido.
type child struct {
	cmd  *exec.Cmd
	done chan struct{}
	err  error
}

func start(cmd *exec.Cmd) (*child, error) {
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	// Si la espera cae, la sesión cuenta como terminada con fallo.
	c := &child{cmd: cmd, done: make(chan struct{}), err: errors.New("la espera de la sesión terminó con pánico")}
	guard.Go("espera de la sesión", func() {
		defer close(c.done)
		c.err = cmd.Wait()
	})
	return c, nil
}

func (c *child) exited() bool {
	select {
	case <-c.done:
		return true
	default:
		return false
	}
}

// ready espera a que la sesión publique el token de este arranque.
func ready(root string, c *child, token string, limit time.Duration) bool {
	deadline := time.Now().Add(limit)
	for !c.exited() {
		raw, err := ReadLimited(filepath.Join(root, "session-ready"), int64(len(token)))
		if err == nil && string(raw) == token {
			return true
		}
		if !time.Now().Before(deadline) {
			break
		}
		select {
		case <-c.done:
		case <-time.After(50 * time.Millisecond):
		}
	}
	return false
}

func (i *Installer) boot(requested string, background bool) (int, error) {
	// Antes de necesitar el motor: un Setup en marcha tiene los ejecutables
	// cogidos y este cerrojo.
	var lock *os.File
	if found, err := pathExists(filepath.Join(requested, ".vantare-native")); err == nil && found {
		lock, err = ExclusiveFile(filepath.Join(requested, ".bootstrap.lock"))
		if busy(err) {
			return i.alreadyRunning()
		}
	}
	defer func() {
		if lock != nil {
			lock.Close()
		}
	}()
	var root string
	err := patiently(func() (err error) {
		root, err = i.Engine.OpenRoot(requested)
		return err
	})
	if err != nil {
		// Sin motor o sin instalación reconocible no hay nada más que hacer.
		return i.fail(err)
	}
	if lock == nil {
		lock, err = ExclusiveFile(filepath.Join(root, ".bootstrap.lock"))
		if err != nil {
			return i.alreadyRunning()
		}
	}
	for range 3 {
		pending := filepath.Join(root, "staging", "pending.json")
		exists, err := pathExists(pending)
		if err != nil {
			return 1, err
		}
		if exists {
			if _, err := i.Apply(root); err != nil {
				logf("actualización pendiente: %v", err)
				// Ocupada, se aplica en otro arranque.
				if !busy(err) {
					if _, err := RemoveOptional(pending); err != nil {
						logf("retirar la actualización pendiente: %v", err)
					}
				}
			}
		}
		var discarded bool
		err = patiently(func() (err error) {
			discarded, err = i.Engine.DiscardStaleBootMarker(root)
			return err
		})
		if err != nil {
			return i.fail(err)
		}
		if discarded {
			logf("se retiró un arranque pendiente de una generación ya revertida")
		}
		var generation string
		err = patiently(func() (err error) {
			if _, generation, err = i.active(root); err != nil {
				return err
			}
			return i.Engine.RecoverLauncher(root)
		})
		if err != nil {
			// Una versión por confirmar que ni se puede leer no llegará a
			// arrancar: se vuelve atrás sin rechazarla, el daño es del disco.
			pending, markerErr := pathExists(filepath.Join(root, "boot-pending.json"))
			if busy(err) || markerErr != nil || !pending {
				return i.fail(errors.Join(err, markerErr))
			}
			logf("versión por confirmar no utilizable: %v", err)
			if err := i.recover(root, false); err != nil {
				return 1, err
			}
			continue
		}
		if err := cleanupLaunchers(root); err != nil {
			return 1, err
		}
		for _, signal := range []string{"hub-ready", "session-ready"} {
			if _, err := RemoveOptional(filepath.Join(root, signal)); err != nil {
				return 1, err
			}
		}
		unconfirmed, err := pathExists(filepath.Join(root, "boot-pending.json"))
		if err != nil {
			return 1, err
		}
		token := randomID()
		var session *child
		err = patiently(func() (err error) {
			session, err = start(sessionCommand(root, generation, token, background))
			return err
		})
		if err != nil {
			if busy(err) {
				return i.fail(err)
			}
			if !unconfirmed {
				return 1, err
			}
			logf("sesión nueva: %v", err)
			if err := i.recover(root, true); err != nil {
				return 1, err
			}
			continue
		}
		if unconfirmed {
			retry, err := i.confirm(root, session, token)
			if err != nil {
				return 1, err
			}
			if retry {
				continue
			}
		}
		i.registration(root)
		<-session.done
		if session.err == nil {
			return 0, nil
		}
		var exit *exec.ExitError
		if !errors.As(session.err, &exit) {
			return 1, session.err
		}
		if exit.ExitCode() != 10 {
			return 1, nil
		}
	}
	return 1, errors.New("Demasiados reinicios consecutivos; ejecuta Reparar")
}

func sessionCommand(root, generation, token string, background bool) *exec.Cmd {
	args := []string{"--session", "-Root", root}
	startup := "VANTARE_INTERACTIVE_STARTUP=1"
	if background {
		args = append(args, "--background")
		startup = "VANTARE_BACKGROUND_STARTUP=1"
	}
	cmd := exec.Command(filepath.Join(generation, "bin", "vantare.exe"), args...)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	data := filepath.Join(generation, "data")
	cmd.Env = append(os.Environ(),
		"VANTARE_BETA_ROOT="+root, "VANTARE_BOOT_TOKEN="+token,
		"VANTARE_NATIVE_DATA_ROOT="+data,
		"VANTARE_APPEARANCE_FILE="+filepath.Join(data, "hub", "appearance.json"), startup)
	return cmd
}

// confirm confirma la generación nueva cuando su sesión publica que está
// abierta (ventana contestando y overlays asentados). Si no, para la
// sesión y vuelve a la anterior; retry pide arrancar otra vez.
func (i *Installer) confirm(root string, session *child, token string) (retry bool, err error) {
	wait, stop := i.confirmWait, i.stopWait
	if wait == 0 {
		wait, stop = time.Minute, 15*time.Second
	}
	opened := ready(root, session, token, wait)
	if opened {
		err := patiently(func() error { return i.Engine.Confirm(root) })
		if err == nil {
			return false, nil
		}
		logf("confirmar generación: %v", err)
		// La respuesta se puede perder con el marcador ya retirado: manda el
		// disco. Y ocupado no dice nada de una versión que ya está abierta.
		pending, markerErr := pathExists(filepath.Join(root, "boot-pending.json"))
		if busy(err) || markerErr == nil && !pending {
			return false, nil
		}
	}
	// Una versión que salió sola sin abrir queda rechazada; lo demás se reintenta.
	rejected := !opened && session.exited()
	if err := i.Signal("launcher-stop", i.instance()); err != nil && !rejected {
		logf("parar la sesión sin confirmar: %v", err)
	}
	select {
	case <-session.done:
	case <-time.After(stop):
		if err := session.cmd.Process.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
			logf("forzar la salida de la sesión sin confirmar: %v", err)
		}
		<-session.done
	}
	return true, i.recover(root, rejected)
}

func (i *Installer) recover(root string, reject bool) error {
	var restored bool
	err := patiently(func() (err error) {
		restored, err = i.Engine.Rollback(root, reject)
		return err
	})
	if err != nil {
		_, err = i.fail(err)
		return err
	}
	if !restored {
		i.repair()
		return errors.New("Falló el arranque; ejecuta Reparar")
	}
	i.registration(root)
	return nil
}

func (i *Installer) registration(root string) {
	status := filepath.Join(root, "registration-status.json")
	err := i.Engine.SyncRegistration(root)
	if err == nil {
		if _, err := RemoveOptional(status); err != nil {
			logf("retirar el aviso de Windows: %v", err)
		}
		return
	}
	logf("registro: %v", err)
	if err := publishJSON(status, map[string]any{"schema": 1, "state": "warning", "message": err.Error()}); err != nil {
		logf("no se pudo registrar el aviso de Windows: %v", err)
	}
}

func cleanupLaunchers(root string) error {
	entries, err := os.ReadDir(root)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		name := entry.Name()
		old, isOld := strings.CutPrefix(name, "Vantare-")
		old, oldSuffix := strings.CutSuffix(old, ".old")
		temporary, isTemporary := strings.CutPrefix(name, "launcher-")
		temporary, temporarySuffix := strings.CutSuffix(temporary, ".tmp")
		if name == "Vantare.exe.old" ||
			isOld && oldSuffix && LowerHex(strings.ToLower(old), 32) ||
			isTemporary && temporarySuffix && LowerHex(strings.ToLower(temporary), 32) {
			if _, err := RemoveOptional(filepath.Join(root, name)); err != nil {
				logf("retirar un lanzador antiguo: %v", err)
			}
		}
	}
	return nil
}

// Turnos de 50 ms que la adopción espera a otra operación: dos segundos.
const (
	adoptionWaits = 40
	adoptionPause = 50 * time.Millisecond
)

// AdoptRecordings trae las grabaciones de esta generación a la carpeta única de
// la instalación antes de arrancar (ADR 0111 §4). Nada aquí detiene la sesión.
func (i *Installer) AdoptRecordings(root string) {
	if data := os.Getenv("VANTARE_NATIVE_DATA_ROOT"); data != "" {
		i.adoptRecordings(root, filepath.Join(data, "hub", "recordings"), time.Sleep)
	}
}

func (i *Installer) adoptRecordings(root, own string, wait func(time.Duration)) {
	if nothingToAdopt(own) {
		return
	}
	for waits := 0; ; waits++ {
		view, _, err := i.active(root)
		if err == nil {
			err = i.Engine.AdoptRecordings(root, view.Generation)
		}
		if err == nil {
			return
		}
		if waits < adoptionWaits && errors.Is(err, ErrBusy) {
			wait(adoptionPause)
			continue
		}
		note := fmt.Sprintf("Grabaciones: no se han traído al arrancar; se reintenta en el próximo arranque. Motivo: %v", err)
		i.Engine.LogOnce(root, note)
		logf("%s", note)
		return
	}
}

// nothingToAdopt: la carpeta no existe o solo tiene el estado de la grabadora.
func nothingToAdopt(own string) bool {
	dir, err := os.Open(own)
	if err != nil {
		return errors.Is(err, os.ErrNotExist)
	}
	defer dir.Close()
	for {
		names, err := dir.Readdirnames(16)
		for _, name := range names {
			if name != "recording-status.json" {
				return false
			}
		}
		if err != nil {
			return errors.Is(err, io.EOF)
		}
	}
}
