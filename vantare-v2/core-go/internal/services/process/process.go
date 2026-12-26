// Package process es el cliente del proceso de services: lo arranca, verifica su
// identidad y habla con él. Cerrar la entrada o Close lo termina.
package process

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/windows"

	"vantare/core/internal/guard"
	"vantare/core/internal/ipc"
	"vantare/core/internal/ipc/pipe"
)

// ConnectionError es el fallo cerrado de una petición.
type ConnectionError struct {
	kind    uint8
	timeout bool
}

var (
	ErrProtocol = ConnectionError{kind: 1}
	ErrVersion  = ConnectionError{kind: 2}
	ErrSequence = ConnectionError{kind: 3}
)

func disconnected(err error) ConnectionError {
	return ConnectionError{timeout: errors.Is(err, os.ErrDeadlineExceeded)}
}

func (e ConnectionError) Error() string {
	switch e {
	case ErrProtocol, ErrSequence:
		return "respuesta de servicios inválida"
	case ErrVersion:
		return ipc.VersionErrorMessage
	}
	return "servicios desconectado"
}

// Diagnostic es la etiqueta para registros.
func (e ConnectionError) Diagnostic() string {
	switch {
	case e == ErrProtocol:
		return "services-protocol-invalid"
	case e == ErrVersion:
		return "services-version-incompatible"
	case e == ErrSequence:
		return "services-sequence-invalid"
	case e.timeout:
		return "services-transport-timeout"
	}
	return "services-disconnected"
}

// Format impide que un volcado enseñe el nonce.
func (Client) Format(f fmt.State, _ rune) { _, _ = io.WriteString(f, "Client([redacted])") }

// Client es propiedad de un único trabajador de E/S.
type Client struct {
	command  *exec.Cmd
	stdin    io.WriteCloser
	pipe     *pipe.Pipe
	stop     *pipe.Event
	nonce    string
	sequence uint64
	exited   chan struct{}
}

// Start arranca el binario. root vacío usa la carpeta por defecto; core nil, el
// modo sin núcleo.
func Start(binary, root string, core *ipc.CoreLink) (*Client, error) {
	parent, err := os.Executable()
	if err != nil {
		return nil, errors.New("supervisor no identificado")
	}
	var photo string
	if core != nil {
		var ok bool
		if photo, ok = strings.CutSuffix(core.Pipe, "-rights"); !ok {
			return nil, errors.New("IPC inválido")
		}
	} else if photo, err = pipe.DefaultPipeName(); err != nil {
		return nil, errors.New("IPC no disponible")
	}
	name := photo + "-services"
	args := []string{name, strconv.Itoa(os.Getpid()), parent}
	if root != "" {
		args = append(args, root)
	}
	if core != nil {
		args = append(args, "--managed")
	}
	command := exec.Command(binary, args...)
	command.Stderr = os.Stderr
	command.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x0800_0000} // CREATE_NO_WINDOW
	stdin, err1 := command.StdinPipe()
	stdout, err2 := command.StdoutPipe()
	if err1 != nil || err2 != nil {
		return nil, errors.New("bootstrap no disponible")
	}
	if command.Start() != nil {
		return nil, errors.New("proceso de servicios no instalado")
	}
	c := &Client{command: command, stdin: stdin, exited: make(chan struct{})}
	err = c.connect(binary, name, stdout, core)
	guard.Go("espera de servicios", func() {
		_, _ = command.Process.Wait()
		close(c.exited)
	})
	if err != nil {
		c.Close()
		return nil, err
	}
	return c, nil
}

func (c *Client) connect(binary, name string, stdout io.Reader, core *ipc.CoreLink) error {
	if core != nil && ipc.ControlWrite(c.stdin, *core) != nil {
		return errors.New("bootstrap no disponible")
	}
	line := make(chan string, 1)
	// Termina cuando el hijo escribe su línea o cierra su salida (Close lo mata).
	guard.Go("saludo de servicios", func() {
		text, _ := bufio.NewReader(io.LimitReader(stdout, 65)).ReadString('\n')
		line <- text
	})
	var nonce string
	select {
	case nonce = <-line:
	case <-time.After(pipe.IOTimeout):
		return errors.New("bootstrap agotado")
	}
	nonce = strings.TrimRight(nonce, "\r\n")
	if len(nonce) != 64 || strings.Trim(nonce, "0123456789abcdef") != "" {
		return errors.New("bootstrap inválido")
	}
	stop, err := pipe.NewEvent()
	if err != nil {
		return errors.New("IPC no disponible")
	}
	c.stop, c.nonce = stop, nonce
	// Descubrimiento, token y userinfo pueden gastar 8 s cada uno.
	if c.pipe, err = pipe.Connect(name, stop, 30*time.Second); err != nil {
		return errors.New("IPC no disponible")
	}
	peer, err := c.pipe.ServerPeer()
	if err != nil {
		return errors.New("servicio no identificado")
	}
	if int(peer.PID) != c.command.Process.Pid || !peer.IsImage(binary) {
		return errors.New("servicio no admitido")
	}
	return nil
}

// Request envía una orden y espera su respuesta.
func (c *Client) Request(command ipc.ServicesCommand) (ipc.ServicesReply, error) {
	c.sequence++
	return exchange(c.pipe, c.nonce, c.sequence, command)
}

func exchange(rw io.ReadWriter, nonce string, sequence uint64, command ipc.ServicesCommand) (ipc.ServicesReply, error) {
	var none ipc.ServicesReply
	err := ipc.ServicesWrite(rw, ipc.ServicesRequest{Version: ipc.ServicesVersion, Sequence: sequence, Nonce: nonce, Command: command})
	if err != nil {
		return none, disconnected(err)
	}
	data, err := ipc.ServicesRead[json.RawMessage](rw)
	if errors.Is(err, ipc.ErrInvalidData) {
		return none, ErrProtocol
	}
	if err != nil {
		return none, disconnected(err)
	}
	if ipc.ResponseVersionMismatch(data) {
		return none, ErrVersion
	}
	var response ipc.ServicesResponse
	if json.Unmarshal(data, &response) != nil {
		return none, ErrProtocol
	}
	if response.Sequence != sequence {
		return none, ErrSequence
	}
	return response.Reply, nil
}

// Probe es local y sin efectos: se usa antes de enviar algo que muta.
func (c *Client) Probe() error {
	_, err := c.Request(ipc.ServicesCommand{Command: ipc.ServicesCommandStatus})
	return err
}

// Cancel interrumpe una petición en curso desde otra goroutine.
func (c *Client) Cancel() { c.stop.Set() }

// SetBackground deja la renovación en carrera por debajo de los procesos del piloto.
func (c *Client) SetBackground() error {
	handle, err := windows.OpenProcess(windows.PROCESS_SET_INFORMATION, false, uint32(c.command.Process.Pid))
	if err != nil {
		return err
	}
	defer windows.CloseHandle(handle)
	return windows.SetPriorityClass(handle, windows.BELOW_NORMAL_PRIORITY_CLASS)
}

// PID del proceso hijo.
func (c *Client) PID() int { return c.command.Process.Pid }

// Running indica si el hijo sigue vivo.
func (c *Client) Running() bool {
	select {
	case <-c.exited:
		return false
	default:
		return true
	}
}

// Close termina solo su propio hijo y lo recoge.
func (c *Client) Close() {
	if c.stop != nil {
		c.stop.Set()
	}
	_ = c.stdin.Close()
	_ = c.command.Process.Kill()
	<-c.exited
	if c.pipe != nil {
		_ = c.pipe.Close()
	}
	if c.stop != nil {
		_ = c.stop.Close()
	}
}
