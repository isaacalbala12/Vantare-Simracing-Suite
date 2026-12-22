package lmu

import (
	"bytes"
	"errors"
	"fmt"
	"os"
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
