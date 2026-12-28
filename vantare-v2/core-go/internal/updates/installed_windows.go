package updates

import (
	"encoding/json"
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
	// Version es la del lanzador, para su registro.
	Version string
	// OfferRepair pregunta al usuario si quiere reparar.
	OfferRepair func() error
	// AskPrevious pregunta si se abre la versión anterior, con sus datos de date.
	AskPrevious func(version, date string) (bool, error)
	// NotifyBack cuenta una vuelta atrás automática.
	NotifyBack func(message string) error
	// NotifyBusy avisa de que otro programa tiene archivos cogidos; sin él solo
	// se anota.
	NotifyBusy func() error
	// GameOpen dice si hay un juego abierto: entonces no se baja ni se instala.
	GameOpen func() bool
}

func (i *Installer) gameOpen() bool { return i.GameOpen != nil && i.GameOpen() }

func (i *Installer) instance() string { return "native-" + i.Channel }

// repair ofrece lo que hay cuando Vantare no abre; back: se ha vuelto a la
// versión anterior porque la persona lo ha elegido.
func (i *Installer) repair(root string) (back bool) {
	if i.AskPrevious != nil {
		version, date, err := i.Engine.Previous(root, false)
		yes := false
		if err == nil && version != "" {
			yes, err = i.AskPrevious(version, date)
		}
		if err == nil && yes {
			if version, _, err = i.Engine.Previous(root, true); err == nil && version != "" {
				return true
			}
		}
		if err != nil {
			logf("volver a la versión anterior: %v", err)
		}
	}
	if err := i.OfferRepair(); err != nil {
		logf("no se pudo ofrecer la reparación: %v", err)
	}
	return false
}

// tellBack cuenta la vuelta atrás que acaba de decidir el motor, sin retrasar el
// arranque.
func (i *Installer) tellBack(root string) {
	var status struct{ State, Message string }
	raw, err := ReadLimited(filepath.Join(root, "update-status.json"), documentLimit)
	if err != nil || json.Unmarshal(raw, &status) != nil || status.State != "rollback" || i.NotifyBack == nil {
		return
	}
	guard.Go("aviso de vuelta atrás", func() {
		if err := i.NotifyBack(status.Message); err != nil {
			logf("no se pudo avisar de la vuelta atrás: %v", err)
		}
	})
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
// toca nada; si no, ofrece la anterior o reparar. again: volver a preguntar.
func (i *Installer) fail(root string, err error) (code int, again bool, _ error) {
	if !busy(err) {
		if i.repair(root) {
			return 0, true, nil
		}
	} else if i.NotifyBusy != nil {
		if notice := i.NotifyBusy(); notice != nil {
			logf("no se pudo avisar de que la instalación está ocupada: %v", notice)
		}
	}
	return 1, false, err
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
		keepLog(args[2], i.Version)
		return i.boot(args[2], background)
	case "--session":
		relayLog()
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

// published: el archivo de señal tiene el testigo de este arranque.
func published(root, name, token string) bool {
	raw, err := ReadLimited(filepath.Join(root, name), int64(len(token)))
	return err == nil && string(raw) == token
}

// ready espera, mientras la sesión viva, a que publique que está abierta.
func ready(root string, c *child, token string) bool {
	for !c.exited() {
		if published(root, "session-ready", token) {
			return true
		}
		select {
		case <-c.done:
		case <-time.After(50 * time.Millisecond):
		}
	}
	return published(root, "session-ready", token)
}

// Arranques seguidos como mucho: los de una prueba, su vuelta atrás y los
// reinicios que pida la sesión.
const launches = 8

// boot pregunta al instalador qué arrancar y le cuenta lo que pasa. No decide
// ni escribe estado: un error, un corte o un plazo agotado no cambian nada.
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
	root := requested
	for range launches {
		pending := filepath.Join(root, "staging", "pending.json")
		exists, err := pathExists(pending)
		if err != nil {
			code, _, err := i.fail(root, err)
			return code, err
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
		trial, err := pathExists(filepath.Join(root, "boot-pending.json"))
		if err != nil {
			logf("mirar si hay una versión a prueba: %v", err)
		}
		var next Start
		err = patiently(func() (err error) {
			next, err = i.Engine.Boot(root)
			return err
		})
		if err == nil && lock == nil {
			lock, err = ExclusiveFile(filepath.Join(root, ".bootstrap.lock"))
			if busy(err) {
				return i.alreadyRunning()
			}
			if err != nil {
				code, _, err := i.fail(root, err)
				return code, err
			}
		}
		switch {
		case err != nil:
		case next.Action == "open":
			return i.alreadyRunning()
		case next.Action == "repair":
			err = errors.New(next.Reason)
		case next.Action != "start" || !LowerHex(next.Generation, 32):
			err = errors.New("Respuesta del motor desconocida")
		}
		if err != nil {
			code, again, err := i.fail(root, err)
			if again {
				continue
			}
			return code, err
		}
		if trial && !next.Trial {
			i.tellBack(root)
		}
		if err := cleanupLaunchers(root); err != nil {
			logf("retirar lanzadores antiguos: %v", err)
		}
		code, again, err := i.launch(root, next, background)
		if !again {
			return code, err
		}
	}
	code, _, err := i.fail(root, errors.New("Demasiados reinicios consecutivos; ejecuta Reparar"))
	return code, err
}

// note anota en el instalador lo que ha pasado con una prueba. Si falla, no ha
// cambiado nada: el testigo sigue ahí para el próximo arranque.
func (i *Installer) note(what, root, generation string, op func(string, string) error) {
	err := patiently(func() error { return op(root, generation) })
	if err != nil {
		logf("anotar que la versión %s: %v", what, err)
	}
}

// launch arranca la sesión de next y la espera. again pide volver a preguntar.
func (i *Installer) launch(root string, next Start, background bool) (code int, again bool, err error) {
	// La primera mitad dice de qué generación es; la otra, de qué arranque.
	token := next.Generation[:16] + randomID()[:16]
	generation := filepath.Join(root, "generations", next.Generation)
	var session *child
	err = patiently(func() (err error) {
		session, err = start(sessionCommand(root, generation, token, background))
		return err
	})
	if err != nil {
		if busy(err) || !next.Trial {
			return i.fail(root, err)
		}
		// No llegar a arrancar es un intento sin abrir.
		logf("sesión nueva: %v", err)
		i.note("no arrancó", root, next.Generation, i.Engine.Started)
		return 0, true, nil
	}
	opened := !next.Trial
	if next.Trial {
		i.note("se ha lanzado", root, next.Generation, i.Engine.Started)
		if opened = ready(root, session, token); opened {
			i.note("abrió", root, next.Generation, i.Engine.Opened)
		}
	}
	if opened {
		i.registration(root)
	}
	<-session.done
	var exit *exec.ExitError
	switch {
	case session.err == nil:
		// Cerrada por el usuario con el Hub ya abierto no es un intento fallido.
		if !opened && published(root, "hub-ready", token) {
			i.note("la cerró el usuario", root, next.Generation, i.Engine.Closed)
		}
		return 0, false, nil
	case !opened:
		return 0, true, nil
	case errors.As(session.err, &exit) && exit.ExitCode() == 10:
		return 0, true, nil
	// Una confirmada que se cierra sola sin que el Hub haya contestado: quien ha
	// hecho doble clic no ha visto nada.
	case !published(root, "hub-ready", token) && !published(root, "session-ready", token):
		code, again, err = i.fail(root, session.err)
		if exit != nil {
			err = nil // Su código ya lo dice.
		}
		return code, again, err
	case exit == nil:
		return 1, false, session.err
	}
	return 1, false, nil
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
		if name == "Vantare.exe.old" || name == "Vantare.old.exe" ||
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
