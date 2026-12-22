// Package pipe implements the Windows local IPC transport.
package pipe

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const IOTimeout = 5 * time.Second
const buffer = 64 << 10

type Peer struct {
	PID   uint32
	Image string
}

func (p Peer) IsImage(expected string) bool {
	if p.Image == "" || expected == "" {
		return false
	}
	a, err := canonical(p.Image)
	if err != nil {
		return false
	}
	b, err := canonical(expected)
	return err == nil && strings.EqualFold(a, b)
}
func canonical(path string) (string, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(path)
}
func peer(pid uint32) (Peer, error) {
	if pid == 0 {
		return Peer{}, os.ErrPermission
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return Peer{}, err
	}
	defer windows.CloseHandle(h)
	var buf [32 * 1024]uint16
	size := uint32(len(buf))
	if err = windows.QueryFullProcessImageName(h, 0, &buf[0], &size); err != nil {
		return Peer{}, err
	}
	return Peer{pid, windows.UTF16ToString(buf[:size])}, nil
}

// Event is a manual-reset stop signal. Close it after its waiters have returned.
type Event struct {
	handle windows.Handle
	once   sync.Once
}

func NewEvent() (*Event, error) {
	h, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		return nil, err
	}
	return &Event{handle: h}, nil
}
func (e *Event) Set()        { _ = windows.SetEvent(e.handle) }
func (e *Event) IsSet() bool { return e.Wait(0) }
func (e *Event) Wait(timeout time.Duration) bool {
	rc, err := windows.WaitForSingleObject(e.handle, millis(timeout))
	return err == nil && rc == windows.WAIT_OBJECT_0
}
func (e *Event) Close() error {
	var err error
	e.once.Do(func() { err = windows.CloseHandle(e.handle) })
	return err
}
func millis(d time.Duration) uint32 {
	return uint32(min(max(d.Milliseconds(), 0), int64(windows.INFINITE-1)))
}

type Pipe struct {
	mu       sync.Mutex
	handle   windows.Handle
	done     windows.Handle
	stop     *Event
	timeout  time.Duration
	deadline time.Time
}

func newPipe(h windows.Handle, stop *Event, timeout time.Duration) (*Pipe, error) {
	done, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		_ = windows.CloseHandle(h)
		return nil, err
	}
	return &Pipe{handle: h, done: done, stop: stop, timeout: timeout}, nil
}
func (p *Pipe) SetTimeout(timeout time.Duration) { p.mu.Lock(); p.timeout = timeout; p.mu.Unlock() }
func (p *Pipe) SetDeadline(deadline time.Time)   { p.mu.Lock(); p.deadline = deadline; p.mu.Unlock() }
func (p *Pipe) Close() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.handle == 0 {
		return nil
	}
	err := errors.Join(windows.CloseHandle(p.handle), windows.CloseHandle(p.done))
	p.handle = 0
	return err
}

// Windows owns the buffer and OVERLAPPED until completion, including cancellation.
func (p *Pipe) overlapped(wait uint32, data []byte, start func(*windows.Overlapped) error) (int, error) {
	if p.handle == 0 {
		return 0, os.ErrClosed
	}
	if p.stop.IsSet() {
		return 0, windows.ERROR_CONNECTION_ABORTED
	}
	if err := windows.ResetEvent(p.done); err != nil {
		return 0, err
	}
	ov := windows.Overlapped{HEvent: p.done}
	var pin runtime.Pinner
	pin.Pin(&ov)
	if len(data) != 0 {
		pin.Pin(&data[0])
	}
	defer pin.Unpin()
	if err := start(&ov); err != nil {
		if errors.Is(err, windows.ERROR_PIPE_CONNECTED) {
			return 0, nil
		}
		if !errors.Is(err, windows.ERROR_IO_PENDING) {
			return 0, err
		}
	}
	rc, waitErr := windows.WaitForMultipleObjects([]windows.Handle{p.done, p.stop.handle}, false, wait)
	finished := waitErr == nil && rc == windows.WAIT_OBJECT_0
	if !finished {
		_ = windows.CancelIoEx(p.handle, &ov)
	}
	var transferred uint32
	err := windows.GetOverlappedResult(p.handle, &ov, &transferred, true)
	if err == nil {
		return int(transferred), nil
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
	p.mu.Lock()
	defer p.mu.Unlock()
	_, err := p.overlapped(windows.INFINITE, nil, func(ov *windows.Overlapped) error { return windows.ConnectNamedPipe(p.handle, ov) })
	return err
}
func (p *Pipe) ClientPeer() (Peer, error) { return p.otherPeer(windows.GetNamedPipeClientProcessId) }
func (p *Pipe) ServerPeer() (Peer, error) { return p.otherPeer(windows.GetNamedPipeServerProcessId) }
func (p *Pipe) otherPeer(find func(windows.Handle, *uint32) error) (Peer, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.handle == 0 {
		return Peer{}, os.ErrClosed
	}
	var pid uint32
	if err := find(p.handle, &pid); err != nil {
		return Peer{}, err
	}
	return peer(pid)
}
func (p *Pipe) timeoutMS() (uint32, error) {
	timeout := p.timeout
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
	p.mu.Lock()
	defer p.mu.Unlock()
	wait, err := p.timeoutMS()
	if err != nil {
		return 0, err
	}
	data = data[:min(len(data), int(^uint32(0)))]
	n, err := p.overlapped(wait, data, func(ov *windows.Overlapped) error {
		var immediate uint32
		return windows.ReadFile(p.handle, data, &immediate, ov)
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
	p.mu.Lock()
	defer p.mu.Unlock()
	wait, err := p.timeoutMS()
	if err != nil {
		return 0, err
	}
	data = data[:min(len(data), int(^uint32(0)))]
	return p.overlapped(wait, data, func(ov *windows.Overlapped) error {
		var immediate uint32
		return windows.WriteFile(p.handle, data, &immediate, ov)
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
	if name == "" || strings.ContainsAny(name, "\\/") {
		return nil, os.ErrInvalid
	}
	return windows.UTF16PtrFromString("\\\\.\\pipe\\" + name)
}

type Listener struct {
	name    *uint16
	sd      *windows.SECURITY_DESCRIPTOR
	stop    *Event
	timeout time.Duration
	first   bool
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
	return &Listener{name: path, sd: sd, stop: stop, timeout: timeout, first: true}, nil
}
func (l *Listener) Instance() (*Pipe, error) {
	sa := windows.SecurityAttributes{Length: uint32(unsafe.Sizeof(windows.SecurityAttributes{})), SecurityDescriptor: l.sd}
	flags := uint32(windows.PIPE_ACCESS_DUPLEX | windows.FILE_FLAG_OVERLAPPED)
	if l.first {
		flags |= windows.FILE_FLAG_FIRST_PIPE_INSTANCE
	}
	h, err := windows.CreateNamedPipe(l.name, flags, windows.PIPE_REJECT_REMOTE_CLIENTS, windows.PIPE_UNLIMITED_INSTANCES, buffer, buffer, 0, &sa)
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
	if stop.IsSet() {
		return nil, windows.ERROR_CONNECTION_ABORTED
	}
	h, err := windows.CreateFile(path, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_OVERLAPPED|windows.SECURITY_SQOS_PRESENT|windows.SECURITY_ANONYMOUS, 0)
	if err != nil {
		return nil, err
	}
	return newPipe(h, stop, timeout)
}
