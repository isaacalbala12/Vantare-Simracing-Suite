package lmu

import (
	"bytes"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"vantare/core/internal/adapter"
	"vantare/core/internal/domain"
)

func TestWindowsReadOnlyMapping(t *testing.T) {
	raw, _ := frame47(t)
	for _, size := range []uint32{4096, objectOutSize} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			name := fmt.Sprintf("Local\\Vantare-ReadOnly-Test-%d-%d", os.Getpid(), size)
			wide, err := windows.UTF16PtrFromString(name)
			if err != nil {
				t.Fatal(err)
			}
			producer, err := windows.CreateFileMapping(windows.InvalidHandle, nil, windows.PAGE_READWRITE, 0, size, wide)
			if err != nil {
				t.Fatal(err)
			}
			defer windows.CloseHandle(producer)
			var consumer runningSource
			defer consumer.Close()
			err = consumer.mapReadOnly(name)
			if size != objectOutSize {
				if err == nil {
					t.Fatal("se mapeó un objeto más corto que el layout")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			address, err := windows.MapViewOfFile(producer, windows.FILE_MAP_WRITE, 0, 0, uintptr(size))
			if err != nil {
				t.Fatal(err)
			}
			defer windows.UnmapViewOfFile(address)
			copy(unsafe.Slice(*(**byte)(unsafe.Pointer(&address)), size), raw)
			var protection windows.MemoryBasicInformation
			if err := windows.VirtualQuery(consumer.address, &protection, unsafe.Sizeof(protection)); err != nil {
				t.Fatal(err)
			}
			if protection.Protect != windows.PAGE_READONLY {
				t.Fatalf("protección: %#x", protection.Protect)
			}
			destination, scratch := make([]byte, size), make([]byte, size)
			if err := readStable(destination, scratch, func(dst []byte) error {
				copy(dst, consumer.view)
				return nil
			}); err != nil || !bytes.Equal(destination, raw) {
				t.Fatalf("copia del mapping: %v", err)
			}
		})
	}
}

type scriptedSource struct {
	frame         []byte
	err           error
	reads, closes int
}

func (s *scriptedSource) read(destination, _ []byte) error {
	s.reads++
	copy(destination, s.frame)
	return s.err
}

func (s *scriptedSource) Close() error { s.closes++; return nil }

func TestLiveCadenceAndReconnect(t *testing.T) {
	raw, build := frame47(t)
	first := &scriptedSource{frame: raw}
	second := &scriptedSource{frame: raw}
	opens := 0
	l := newLive(func() (frameSource, string, error) {
		opens++
		switch opens {
		case 1:
			return nil, "", adapter.ErrDisconnected
		case 2:
			return first, build, nil
		default:
			return second, build, nil
		}
	})
	defer l.Close()
	if _, ok, err := l.Poll(0); ok || !errors.Is(err, adapter.ErrDisconnected) {
		t.Fatalf("apertura: %v", err)
	}
	if _, ok, err := l.Poll(time.Second - 1); ok || !errors.Is(err, adapter.ErrDisconnected) || opens != 1 {
		t.Fatalf("espera: %v, aperturas %d", err, opens)
	}
	connected := time.Second
	if o, ok, err := l.Poll(connected); !ok || err != nil || o.State.SourceState != domain.SourceStateLive {
		t.Fatalf("primera foto: %v", err)
	}
	next, _ := l.NextPoll()
	if next%readInterval != 0 || next <= connected {
		t.Fatalf("fase inicial %v", next)
	}
	if _, ok, err := l.Poll(next - 1); ok || err != nil || first.reads != 1 {
		t.Fatalf("lectura prematura: %v, lecturas %d", err, first.reads)
	}
	if _, ok, err := l.Poll(next); ok || err != nil || first.reads != 2 {
		t.Fatalf("duplicado: %v, lecturas %d", err, first.reads)
	}
	late := next + 10*readInterval + 1
	first.err = errUnstable
	if _, ok, err := l.Poll(late); ok || err != nil || first.reads != 3 {
		t.Fatalf("lectura rasgada: %v", err)
	}
	next, _ = l.NextPoll()
	if next != late+readInterval-late%readInterval {
		t.Fatalf("fase tras retraso: %v", next)
	}
	first.err = adapter.ErrDisconnected
	if _, ok, err := l.Poll(next); ok || !errors.Is(err, adapter.ErrDisconnected) || first.closes != 1 {
		t.Fatalf("desconexión: %v", err)
	}
	retry, _ := l.NextPoll()
	if retry != next+retryInterval {
		t.Fatalf("reintento %v", retry)
	}
	if _, ok, err := l.Poll(retry - 1); ok || !errors.Is(err, adapter.ErrDisconnected) || opens != 2 {
		t.Fatalf("reintento prematuro: %v", err)
	}
	if o, ok, err := l.Poll(retry); !ok || err != nil || o.State.SourceState != domain.SourceStateStale || opens != 3 {
		t.Fatalf("reconexión: %v, estado %v", err, o.State.SourceState)
	}
}

func TestProcessNameAndVersionArePinnedExactly(t *testing.T) {
	for name, want := range map[string]bool{
		"Le Mans Ultimate.exe": true, "LE MANS ULTIMATE.EXE": true, "Xe Mans Ultimate.exe": false,
		"Le Mans Ultimate.exe.bak": false, "Le Manſ Ultimate.exe": false,
	} {
		same(t, name, isLMU(name), want)
	}
	same(t, "formato", formatVersion(1<<16|4, 1<<16|3), "1.4.1.3")
	for _, version := range []string{"1.3.0.0", "1.4.0.0", "1.4.1.3", "1.4.2.0"} {
		same(t, version, verifiedBuild(version, version), true)
	}
	for _, pair := range [][2]string{{"1.4.2.1", "1.4.2.1"}, {"1.4.1.3", "1.4.0.0"}, {"1.4.1.2", "1.4.1.2"}} {
		same(t, pair[0]+"/"+pair[1], verifiedBuild(pair[0], pair[1]), false)
	}
}

// El handle retenido ve morir al proceso aunque su PID se reutilice, y la
// lectura deja de devolver la memoria que quedó mapeada.
func TestRetainedHandleDetectsProcessExit(t *testing.T) {
	child := exec.Command("cmd", "/C", "more")
	child.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	input, err := child.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = input.Close()
		_ = child.Wait()
	}()
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE, false, uint32(child.Process.Pid))
	if err != nil {
		t.Fatal(err)
	}
	source := &runningSource{process: handle, view: make([]byte, objectOutSize)}
	defer source.Close()
	destination, scratch := make([]byte, objectOutSize), make([]byte, objectOutSize)
	if err := source.read(destination, scratch); err != nil {
		t.Fatalf("proceso vivo: %v", err)
	}
	if err := input.Close(); err != nil {
		t.Fatal(err)
	}
	if err := child.Wait(); err != nil {
		t.Fatal(err)
	}
	if err := source.read(destination, scratch); !errors.Is(err, adapter.ErrDisconnected) {
		t.Errorf("proceso muerto: %v", err)
	}
}

// Una lectura que falla una vez sí y otra no: sin errores, que el núcleo apunta
// uno a uno, y un solo aviso. Si falla siempre, se dice a los 500 ms.
func TestARejectedReadBetweenGoodOnesIsNotAChange(t *testing.T) {
	var logged bytes.Buffer
	defer log.SetOutput(log.Writer())
	log.SetOutput(&logged)
	good, build := frame47(t)
	bad := slices.Clone(good)
	put32(bad, 1736, -5) // un número de coches imposible
	if new(frame).admit(bad, build) == nil {
		t.Fatal("la lectura mala se admite")
	}
	source := &scriptedSource{frame: good}
	l := newLive(func() (frameSource, string, error) { return source, build, nil })
	defer l.Close()
	poll := func(now time.Duration, frame []byte) error {
		source.frame = frame
		_, _, err := l.Poll(now)
		return err
	}
	now := time.Duration(0)
	// Primero diez segundos parado, sin nada nuevo que publicar.
	for ; now < 10*time.Second; now += readInterval {
		if err := poll(now, good); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; now < 40*time.Second; now += readInterval {
		if i++; poll(now, [][]byte{bad, good}[i%2]) != nil {
			t.Fatalf("a los %v cuenta como un cambio", now)
		}
	}
	if n := strings.Count(logged.String(), "lectura descartada"); n != 1 {
		t.Fatalf("%d avisos", n)
	}
	start := now
	for poll(now, bad) == nil {
		if now += readInterval; now > start+2*stallLimit {
			t.Fatal("una fuente siempre mala no se dice nunca")
		}
	}
	if now < start+stallLimit-2*readInterval {
		t.Fatalf("se dice a los %v", now-start)
	}
}

func TestSharedMemoryPathDoesNotAllocate(t *testing.T) {
	raw, build := frame47(t)
	source := &scriptedSource{frame: raw}
	l := newLive(func() (frameSource, string, error) { return source, build, nil })
	defer l.Close()
	if _, ok, err := l.Poll(0); !ok || err != nil {
		t.Fatal(err)
	}
	dst, scratch := make([]byte, objectOutSize), make([]byte, objectOutSize)
	copyFrame := func(target []byte) error { copy(target, raw); return nil }
	var f frame
	if err := f.admit(raw, build); err != nil || f.count != 47 {
		t.Fatalf("%d coches, %v", f.count, err)
	}
	now := time.Duration(0)
	if allocations := testing.AllocsPerRun(20, func() {
		if err := readStable(dst, scratch, copyFrame); err != nil {
			t.Fatal(err)
		}
		if err := f.admit(dst, build); err != nil {
			t.Fatal(err)
		}
		// Una lectura repetida, sin nada que publicar.
		now += readInterval
		if _, ok, err := l.Poll(now); ok || err != nil {
			t.Fatal(ok, err)
		}
	}); allocations != 0 {
		t.Errorf("reservas por foto: %v", allocations)
	}
}

func TestOpenErrorsTellSeveralGamesFromNone(t *testing.T) {
	var rejected adapter.RejectedError
	if err := openError(errSeveralProcesses); !errors.As(err, &rejected) {
		t.Errorf("varios: %v", err)
	}
	for _, cause := range []error{adapter.ErrDisconnected, windows.ERROR_FILE_NOT_FOUND, windows.ERROR_ACCESS_DENIED} {
		same(t, cause.Error(), openError(cause), error(adapter.ErrDisconnected))
	}
}
