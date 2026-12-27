package hubhost

// El proceso de la interfaz: se arranca, se autentica y se le sirve una sesión.

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"vantare/core/internal/guard"

	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/hubhost/process"
	"vantare/core/internal/ipc/pipe"
)

const (
	admissionTimeout = 15 * time.Second
	ioSlice          = 100 * time.Millisecond
)

var (
	errUIGone   = errors.New("hub: the UI left")
	errDenied   = errors.New("hub: unexpected UI peer")
	errAdmitted = errors.New("hub: the UI did not connect in time")
)

// Assembly es lo que se monta cuando la interfaz ya está admitida.
type Assembly struct {
	Core interface {
		Core
		io.Closer
	}
	Modules []module.Module
	Boot    func() Boot  // tras montar los módulos
	Confirm Confirmation // nil fuera de una instalación
}

// Launch es un arranque del anfitrión.
type Launch struct {
	Args Args
	// UI es el ejecutable de Electron (ya verificado) y sus argumentos.
	UI     string
	UIArgs []string
	// Assemble monta el enlace con el núcleo y los módulos.
	Assemble func() (Assembly, error)
	// ControlClosed: el dueño ha soltado la entrada de control.
	ControlClosed func() bool
}

func randomID() (string, error) {
	var b [32]byte
	_, err := rand.Read(b[:])
	return hex.EncodeToString(b[:]), err
}

// uiEnvironment es la lista cerrada de lo que hereda Electron.
func uiEnvironment(temporary, name, token, data string) []string {
	var env []string
	for _, key := range []string{"SystemRoot", "SystemDrive", "WINDIR", "PATH", "PATHEXT", "COMSPEC", "LOCALAPPDATA",
		"APPDATA", "USERPROFILE", "NUMBER_OF_PROCESSORS", "PROCESSOR_ARCHITECTURE", "SESSIONNAME"} {
		if value, ok := os.LookupEnv(key); ok {
			env = append(env, key+"="+value)
		}
	}
	return append(env, "TEMP="+temporary, "TMP="+temporary,
		"VANTARE_HUB_PIPE="+name, "VANTARE_HUB_TOKEN="+token, "VANTARE_HUB_DATA_DIR="+data)
}

// authenticated: {"kind":"authenticate","token":…} exacto.
func authenticated(message []byte, token string) bool {
	var auth struct {
		Kind  string `json:"kind"`
		Token string `json:"token"`
	}
	return module.Decode(message, &auth) == nil && auth.Kind == "authenticate" &&
		subtle.ConstantTimeCompare([]byte(auth.Token), []byte(token)) == 1
}

// Run arranca la interfaz, le sirve la sesión y devuelve el código de salida.
func Run(l Launch) (uint8, error) {
	data := l.Args.Env.DataDir
	temporary := filepath.Join(data, "hub-ui", "tmp")
	if err := os.MkdirAll(temporary, 0o755); err != nil {
		return 0, err
	}
	token, err := randomID()
	if err != nil {
		return 0, err
	}
	name, err := randomID()
	if err != nil {
		return 0, err
	}
	name = "vantare-hub-ui-" + name
	stop, err := pipe.NewEvent()
	if err != nil {
		return 0, err
	}
	defer stop.Close()
	listener, err := pipe.NewListener(name, stop, ioSlice)
	if err != nil {
		return 0, err
	}
	conn, err := listener.Instance()
	if err != nil {
		return 0, err
	}
	nul, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		conn.Close()
		return 0, err
	}
	defer nul.Close()
	child, err := process.Spawn(l.UI, l.UIArgs, uiEnvironment(temporary, name, token, data), nul)
	if err != nil {
		conn.Close()
		return 0, err
	}
	// Cerrada la tubería antes, la interfaz puede irse sola antes de recogerla.
	release := func() {
		stop.Set() // suelta ya la lectura en curso
		_ = conn.Close()
		_ = child.Close()
	}
	reader := &Reader{}
	admitted, err := l.admit(child, conn, reader, stop, token)
	if err != nil || !admitted {
		release()
		return 0, err
	}
	code, err := l.serve(child, conn, reader)
	release()
	if err != nil {
		return 0, err
	}
	// Soltar módulos, enlace e interfaz tarda lo bastante para que el dueño
	// empiece a parar: se mira el código una vez más.
	return codeForOwner(code, l.Args.Controlled, l.ControlClosed), nil
}

func exited(child *process.Child) bool {
	_, done, err := child.Exited(0)
	return done || err != nil
}

// admit espera la conexión del propio hijo y su credencial; false si el dueño
// se marcha antes.
func (l Launch) admit(child *process.Child, conn *pipe.Pipe, reader *Reader, stop *pipe.Event, token string) (bool, error) {
	deadline := time.Now().Add(admissionTimeout)
	accepted := make(chan error, 1)
	guard.Go("admisión de la interfaz", func() {
		// Sin respuesta, quien espera no volvería: un pánico la da denegada.
		err := errDenied
		defer func() { accepted <- err }()
		err = conn.Accept()
	})
	var cancelled error
	released := false
	var acceptError error
waiting:
	for {
		select {
		case acceptError = <-accepted:
			break waiting
		case <-time.After(25 * time.Millisecond):
		}
		switch {
		case l.Args.Controlled && l.ControlClosed():
			released = true
		case exited(child):
			cancelled = errUIGone
		case time.Now().After(deadline):
			cancelled = errAdmitted
		default:
			continue
		}
		stop.Set()
		<-accepted
		break
	}
	if released || cancelled != nil {
		return false, cancelled
	}
	if acceptError != nil {
		return false, acceptError
	}
	peer, err := conn.ClientPeer()
	if err != nil {
		return false, err
	}
	if peer.PID != child.PID() || !peer.IsImage(l.UI) {
		return false, errDenied
	}
	for {
		if l.Args.Controlled && l.ControlClosed() {
			return false, nil
		}
		if exited(child) {
			return false, errUIGone
		}
		if time.Now().After(deadline) {
			return false, errAdmitted
		}
		message, err := reader.Next(conn)
		if err != nil {
			return false, err
		}
		if message != nil {
			if !authenticated(message, token) {
				return false, errDenied
			}
			return true, nil
		}
	}
}

// nextTurn es lo que la sesión espera antes de volver a mirar los trabajos en
// marcha, según lo que hace que la interfaz habló. Una respuesta diferida suele
// ser de lo último que pidió: a poco de pedirlo se mira a menudo, y nunca se
// entrega con más de una octava parte de retraso. En reposo, cada ioSlice.
func nextTurn(quiet time.Duration) time.Duration {
	return min(max(quiet/8, time.Millisecond), ioSlice)
}

type heard struct {
	message []byte
	err     error
}

// listen lee la tubería en su propia goroutine, que es desde aquí la única que
// usa reader. Acaba con el primer error, tras entregarlo, o al cerrarse done; una
// lectura en curso la suelta la parada de la tubería. Sin nadie que recoja un
// mensaje no lee el siguiente.
func listen(reader *Reader, input io.Reader, done <-chan struct{}) <-chan heard {
	out := make(chan heard)
	guard.Go("lectura de la interfaz", func() {
		defer close(out)
		for {
			message, err := reader.Next(input)
			if message == nil && err == nil {
				select {
				case <-done:
					return
				default:
					continue
				}
			}
			select {
			case out <- heard{slices.Clone(message), err}:
			case <-done:
				return
			}
			if err != nil {
				return
			}
		}
	})
	return out
}

func (l Launch) serve(child *process.Child, conn *pipe.Pipe, reader *Reader) (uint8, error) {
	a, err := l.Assemble()
	if err != nil {
		return 0, err
	}
	session, err := NewSession(Options{Core: a.Core, Out: conn, Controlled: l.Args.Controlled, Confirm: a.Confirm, Modules: a.Modules})
	if err != nil {
		a.Core.Close()
		return 0, err
	}
	ended := make(chan struct{})
	defer close(ended)
	run := func() error {
		hello, err := NewHello(a.Boot(), os.Getenv("VANTARE_INTERACTIVE_STARTUP") != "", os.Getenv("VANTARE_BACKGROUND_STARTUP") != "")
		if err != nil {
			return err
		}
		if err := session.Send("hello", hello); err != nil {
			return err
		}
		incoming := listen(reader, conn, ended)
		pause := time.NewTimer(0)
		defer pause.Stop()
		last := time.Now()
		for !exited(child) {
			alive, err := session.Tick(time.Now(), l.ControlClosed)
			if err != nil || !alive {
				return err
			}
			pause.Reset(nextTurn(time.Since(last)))
			select {
			case in, open := <-incoming:
				if !open {
					return errUIGone
				}
				if in.err != nil {
					return in.err
				}
				more, err := session.Receive(in.message)
				if err != nil || !more {
					return err
				}
				last = time.Now()
			case <-pause.C:
			}
		}
		return nil
	}
	failed := run()
	session.SettleClose(time.Now())
	// El dueño puede haberse marchado después de la última mirada.
	code := codeForOwner(session.ExitCode(), l.Args.Controlled, l.ControlClosed)
	_ = session.CancelPending()
	if failed == nil {
		if status, done, err := child.Exited(0); done && status != 0 {
			failed = errUIGone
		} else if err != nil {
			failed = err
		}
	}
	released := l.Args.Controlled && l.ControlClosed()
	code, failed = conclude(code, failed, released)
	session.Close()
	a.Core.Close()
	return code, failed
}

// IsHubImage: solo la imagen instalada o preparada como vantare-hub.exe arranca.
func IsHubImage(executable string) bool {
	return strings.EqualFold(filepath.Base(executable), "vantare-hub.exe")
}
