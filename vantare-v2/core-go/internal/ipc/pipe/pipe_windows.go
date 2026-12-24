// Package pipe es el transporte local de Windows (ipc/src/pipe.rs): E/S
// solapada con plazo y cancelación, acceso solo del usuario actual, rechazo de
// clientes remotos e identificación del otro extremo.
package pipe

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// IOTimeout es el plazo por operación; rige también el saludo y el silencio del
// productor.
const IOTimeout = 5 * time.Second
const buffer = 64 << 10

type Peer struct {
	PID   uint32
	Image string
}

// IsImage compara las rutas reales (alias, nombres cortos, uniones y enlaces
// resueltos). Si alguna no se puede resolver, no hay confianza.
func (p Peer) IsImage(expected string) bool { return p.IsAny(expected) }

// IsAny es IsImage contra varias rutas. Empieza por la escrita igual, que casi
// siempre es la buena: cada comparación abre un ejecutable en disco, y los
// derechos se leen cuatro veces por segundo desde cada proceso.
func (p Peer) IsAny(expected ...string) bool {
	image, err := finalPath(p.Image)
	if err != nil {
		return false
	}
	for _, same := range []bool{true, false} {
		for _, path := range expected {
			if equalFoldASCII(path, p.Image) != same {
				continue
			}
			if want, err := finalPath(path); err == nil && equalFoldASCII(image, want) {
				return true
			}
		}
	}
	return false
}

// growing llama a read con un búfer que basta para casi cualquier ruta y, si
// dice que no, con el máximo de Windows.
func growing(read func([]uint16) (int, error)) (string, error) {
	buf := make([]uint16, windows.MAX_PATH)
	n, err := read(buf)
	if errors.Is(err, windows.ERROR_INSUFFICIENT_BUFFER) || err == nil && n >= len(buf) {
		buf = make([]uint16, 32*1024)
		n, err = read(buf)
	}
	if err != nil {
		return "", err
	}
	if n >= len(buf) {
		return "", os.ErrInvalid
	}
	return windows.UTF16ToString(buf[:n]), nil
}

// finalPath es Path::canonicalize de Rust: la ruta que Windows da del fichero
// abierto.
func finalPath(path string) (string, error) {
	if path == "" {
		return "", os.ErrNotExist
	}
	path, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return "", err
	}
	h, err := windows.CreateFile(name, 0, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return "", err
	}
	defer windows.CloseHandle(h)
	return growing(func(buf []uint16) (int, error) {
		n, err := windows.GetFinalPathNameByHandle(h, &buf[0], uint32(len(buf)), 0)
		return int(n), err
	})
}

func equalFoldASCII(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	lower := func(c byte) byte {
		if 'A' <= c && c <= 'Z' {
			return c + 'a' - 'A'
		}
		return c
	}
	for i := range len(a) {
		if lower(a[i]) != lower(b[i]) {
			return false
		}
	}
	return true
}

func peer(pid uint32) (Peer, error) {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return Peer{}, err
	}
	defer windows.CloseHandle(h)
	image, err := growing(func(buf []uint16) (int, error) {
		size := uint32(len(buf))
		err := windows.QueryFullProcessImageName(h, 0, &buf[0], &size)
		return int(size), err
	})
	if err != nil {
		return Peer{}, err
	}
	return Peer{pid, image}, nil
}

// Event es una señal de parada de reinicio manual. El handle tiene un solo
// dueño: Close lo cierra cuando lo suelta el último que esperaba, y desde
// entonces nada vuelve a tocarlo (Windows reutiliza el valor enseguida).
type Event struct {
	mu     sync.Mutex // protege handle, users y closed
	handle windows.Handle
	users  int
	closed bool
}

func NewEvent() (*Event, error) {
	h, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		return nil, err
	}
	return &Event{handle: h}, nil
}

// use presta el handle para esperarlo; false si ya está cerrado.
func (e *Event) use() (windows.Handle, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return 0, false
	}
	e.users++
	return e.handle, true
}

func (e *Event) release() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.users--
	_ = e.closeIdle()
}

// closeIdle requiere mu.
func (e *Event) closeIdle() error {
	if !e.closed || e.users > 0 || e.handle == 0 {
		return nil
	}
	err := windows.CloseHandle(e.handle)
	e.handle = 0
	return err
}

// Set despierta a los que esperan; sin handle no hace nada.
func (e *Event) Set() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.handle != 0 {
		_ = windows.SetEvent(e.handle)
	}
}

func (e *Event) IsSet() bool { return e.Wait(0) }

// Wait devuelve true si la parada está pedida; cerrada cuenta como pedida.
func (e *Event) Wait(timeout time.Duration) bool {
	h, ok := e.use()
	if !ok {
		return true
	}
	defer e.release()
	rc, err := windows.WaitForSingleObject(h, millis(timeout))
	return err == nil && rc == windows.WAIT_OBJECT_0
}

// Close se puede repetir. No espera a nadie.
func (e *Event) Close() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.closed = true
	return e.closeIdle()
}

func millis(d time.Duration) uint32 {
	return uint32(min(max(d.Milliseconds(), 0), int64(windows.INFINITE-1)))
}

// Pipe es un extremo con E/S solapada: cada operación espera como mucho el plazo
// y termina antes si se activa la señal de parada. Se puede leer y escribir a la
// vez; de cada sentido, una operación a la vez.
type Pipe struct {
	handle windows.Handle // lo cambia Close con los dos sentidos tomados
	stop   *Event
	abort  *Event // corta las escrituras, para siempre
	rd, wr half

	mu           sync.Mutex // protege los plazos
	timeout      time.Duration
	writeTimeout time.Duration // cero: timeout
	deadline     time.Time
}

// half es un sentido. Lo que el kernel usa durante una operación vive aquí, para
// no reservar memoria en cada una.
type half struct {
	mu          sync.Mutex
	done        windows.Handle
	ov          windows.Overlapped
	pin         runtime.Pinner
	waits       [3]windows.Handle
	transferred uint32
}

func newPipe(h windows.Handle, stop *Event, timeout time.Duration) (*Pipe, error) {
	p := &Pipe{handle: h, stop: stop, timeout: timeout}
	var readErr, writeErr, abortErr error
	p.rd.done, readErr = windows.CreateEvent(nil, 1, 0, nil)
	p.wr.done, writeErr = windows.CreateEvent(nil, 1, 0, nil)
	p.abort, abortErr = NewEvent()
	if err := errors.Join(readErr, writeErr, abortErr); err != nil {
		_ = p.Close()
		return nil, err
	}
	return p, nil
}
func (p *Pipe) SetTimeout(timeout time.Duration) { p.mu.Lock(); p.timeout = timeout; p.mu.Unlock() }
func (p *Pipe) SetDeadline(deadline time.Time)   { p.mu.Lock(); p.deadline = deadline; p.mu.Unlock() }

// SetWriteTimeout da a las escrituras un plazo distinto del de las lecturas.
func (p *Pipe) SetWriteTimeout(timeout time.Duration) {
	p.mu.Lock()
	p.writeTimeout = timeout
	p.mu.Unlock()
}

// AbortWrites corta la escritura en curso y las que vengan. No espera a nadie.
func (p *Pipe) AbortWrites() { p.abort.Set() }

// Close espera a las operaciones en curso.
func (p *Pipe) Close() error {
	p.rd.mu.Lock()
	defer p.rd.mu.Unlock()
	p.wr.mu.Lock()
	defer p.wr.mu.Unlock()
	if p.handle == 0 {
		return nil
	}
	errs := []error{windows.CloseHandle(p.handle)}
	for _, done := range []windows.Handle{p.rd.done, p.wr.done} {
		if done != 0 {
			errs = append(errs, windows.CloseHandle(done))
		}
	}
	if p.abort != nil {
		errs = append(errs, p.abort.Close())
	}
	p.handle = 0
	return errors.Join(errs...)
}

// overlapped lanza una operación y espera su final, el plazo, la parada o abort.
// Nunca vuelve con la operación en vuelo: el kernel usa el OVERLAPPED y el búfer
// hasta que termina o se cancela. o.mu está tomado.
func (p *Pipe) overlapped(o *half, abort *Event, wait uint32, data []byte, start func(*windows.Overlapped) error) (int, error) {
	if p.handle == 0 {
		return 0, os.ErrClosed
	}
	count := 1
	for _, e := range []*Event{p.stop, abort} {
		if e == nil {
			continue
		}
		h, open := e.use()
		if !open {
			return 0, windows.ERROR_CONNECTION_ABORTED
		}
		defer e.release()
		if e.IsSet() {
			return 0, windows.ERROR_CONNECTION_ABORTED
		}
		o.waits[count] = h
		count++
	}
	if err := windows.ResetEvent(o.done); err != nil {
		return 0, err
	}
	o.ov = windows.Overlapped{HEvent: o.done}
	o.pin.Pin(&o.ov)
	if len(data) != 0 {
		o.pin.Pin(&data[0])
	}
	defer o.pin.Unpin()
	if err := start(&o.ov); err != nil {
		if errors.Is(err, windows.ERROR_PIPE_CONNECTED) {
			return 0, nil // el cliente llegó antes que ConnectNamedPipe
		}
		if !errors.Is(err, windows.ERROR_IO_PENDING) {
			return 0, err
		}
	}
	o.waits[0] = o.done
	rc, waitErr := windows.WaitForMultipleObjects(o.waits[:count], false, wait)
	finished := waitErr == nil && rc == windows.WAIT_OBJECT_0
	if !finished {
		_ = windows.CancelIoEx(p.handle, &o.ov) // falla si ya había terminado
	}
	err := windows.GetOverlappedResult(p.handle, &o.ov, &o.transferred, true)
	if err == nil {
		return int(o.transferred), nil // también si terminó justo al cancelar
	}
	if !finished && errors.Is(err, windows.ERROR_OPERATION_ABORTED) {
		if waitErr != nil {
			return 0, waitErr
		}
		if rc == uint32(windows.WAIT_TIMEOUT) {
			return 0, os.ErrDeadlineExceeded
		}
		return 0, windows.ERROR_CONNECTION_ABORTED
	}
	return 0, err
}
func (p *Pipe) Accept() error {
	p.rd.mu.Lock()
	defer p.rd.mu.Unlock()
	_, err := p.overlapped(&p.rd, nil, windows.INFINITE, nil, func(ov *windows.Overlapped) error { return windows.ConnectNamedPipe(p.handle, ov) })
	return err
}
func (p *Pipe) ClientPeer() (Peer, error) { return p.otherPeer(windows.GetNamedPipeClientProcessId) }
func (p *Pipe) ServerPeer() (Peer, error) { return p.otherPeer(windows.GetNamedPipeServerProcessId) }
func (p *Pipe) otherPeer(find func(windows.Handle, *uint32) error) (Peer, error) {
	p.rd.mu.Lock()
	defer p.rd.mu.Unlock()
	if p.handle == 0 {
		return Peer{}, os.ErrClosed
	}
	var pid uint32
	if err := find(p.handle, &pid); err != nil {
		return Peer{}, err
	}
	return peer(pid)
}
func (p *Pipe) timeoutMS(write bool) (uint32, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	timeout := p.timeout
	if write && p.writeTimeout != 0 {
		timeout = p.writeTimeout
	}
	if !p.deadline.IsZero() {
		left := time.Until(p.deadline)
		if left <= 0 {
			return 0, os.ErrDeadlineExceeded
		}
		timeout = min(timeout, left)
	}
	return millis(timeout), nil
}
func (p *Pipe) Read(data []byte) (int, error) {
	if len(data) == 0 {
		return 0, nil
	}
	p.rd.mu.Lock()
	defer p.rd.mu.Unlock()
	wait, err := p.timeoutMS(false)
	if err != nil {
		return 0, err
	}
	data = data[:min(len(data), int(^uint32(0)))]
	n, err := p.overlapped(&p.rd, nil, wait, data, func(ov *windows.Overlapped) error {
		return windows.ReadFile(p.handle, data, nil, ov)
	})
	if errors.Is(err, windows.ERROR_BROKEN_PIPE) {
		return 0, io.EOF
	}
	if n == 0 && err == nil {
		return 0, io.EOF
	}
	return n, err
}
func (p *Pipe) Write(data []byte) (int, error) {
	if len(data) == 0 {
		return 0, nil
	}
	p.wr.mu.Lock()
	defer p.wr.mu.Unlock()
	wait, err := p.timeoutMS(true)
	if err != nil {
		return 0, err
	}
	data = data[:min(len(data), int(^uint32(0)))]
	return p.overlapped(&p.wr, p.abort, wait, data, func(ov *windows.Overlapped) error {
		return windows.WriteFile(p.handle, data, nil, ov)
	})
}

func currentUserSID() (string, error) {
	token, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return "", err
	}
	sid := token.User.Sid.String()
	if sid == "" {
		return "", os.ErrPermission
	}
	return sid, nil
}
func DefaultPipeName() (string, error) {
	sid, err := currentUserSID()
	if err != nil {
		return "", err
	}
	return "vantare-core-" + sid, nil
}
func pipePath(name string) (*uint16, error) {
	return windows.UTF16PtrFromString("\\\\.\\pipe\\" + name)
}

// createNamedPipe deja ver a las pruebas con qué opciones se crea la tubería.
var createNamedPipe = windows.CreateNamedPipe

type Listener struct {
	name    *uint16
	sd      *windows.SECURITY_DESCRIPTOR
	stop    *Event
	timeout time.Duration
	first   bool
	// Buffer es lo que cabe sin que lo lean. Más de un mensaje es retraso que se
	// acumula delante de un lector lento; menos, obliga a escribir a trozos.
	Buffer uint32
}

func NewListener(name string, stop *Event, timeout time.Duration) (*Listener, error) {
	path, err := pipePath(name)
	if err != nil {
		return nil, err
	}
	if stop == nil {
		return nil, os.ErrInvalid
	}
	sid, err := currentUserSID()
	if err != nil {
		return nil, err
	}
	sd, err := windows.SecurityDescriptorFromString("D:P(A;;GA;;;" + sid + ")")
	if err != nil {
		return nil, err
	}
	return &Listener{name: path, sd: sd, stop: stop, timeout: timeout, first: true, Buffer: buffer}, nil
}
func (l *Listener) Instance() (*Pipe, error) {
	sa := windows.SecurityAttributes{Length: uint32(unsafe.Sizeof(windows.SecurityAttributes{})), SecurityDescriptor: l.sd}
	flags := uint32(windows.PIPE_ACCESS_DUPLEX | windows.FILE_FLAG_OVERLAPPED)
	if l.first {
		flags |= windows.FILE_FLAG_FIRST_PIPE_INSTANCE
	}
	h, err := createNamedPipe(l.name, flags, windows.PIPE_REJECT_REMOTE_CLIENTS, windows.PIPE_UNLIMITED_INSTANCES, l.Buffer, l.Buffer, 0, &sa)
	if err != nil {
		return nil, err
	}
	l.first = false
	return newPipe(h, l.stop, l.timeout)
}
func Connect(name string, stop *Event, timeout time.Duration) (*Pipe, error) {
	path, err := pipePath(name)
	if err != nil {
		return nil, err
	}
	if stop == nil {
		return nil, os.ErrInvalid
	}
	h, err := windows.CreateFile(path, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_OVERLAPPED|windows.SECURITY_SQOS_PRESENT|windows.SECURITY_ANONYMOUS, 0)
	if err != nil {
		return nil, err
	}
	return newPipe(h, stop, timeout)
}
