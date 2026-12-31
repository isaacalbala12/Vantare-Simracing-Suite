//go:build windows

package main

import (
	"bytes"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"vantare/core/internal/domain"
	"vantare/core/internal/engineer"
	"vantare/core/internal/flows"
	"vantare/core/internal/ipc"
	"vantare/core/internal/ipc/pipe"
)

func TestOptions(t *testing.T) {
	o, err := parseOptions(strings.Fields("--stream --cursor c --locale pt-BR --clips k --settings s --pipe-name n --core-image i"))
	if err != nil || !o.stream || o.clips != "k" || o.locale != engineer.LocalePtBr || o.settings != "s" || o.pipe != "n" || o.coreImage != "i" {
		t.Fatal(o, err)
	}
	for _, bad := range []string{"--stream", "", "--locale zz --cursor c", "--pipe --stream --cursor c", "--clips",
		"--pipe --cursor c --settings", "--pipe --cursor c --settings a --settings b"} {
		if _, err := parseOptions(strings.Fields(bad)); err == nil {
			t.Error(bad)
		}
	}
}

type fakeRights struct {
	answered bool
	granted  atomic.Bool
	queries  atomic.Int32
	mu       sync.Mutex
	waited   []time.Duration
}

func (f *fakeRights) Engineer() bool { f.queries.Add(1); return f.granted.Load() }
func (f *fakeRights) Close() error   { return nil }

func (f *fakeRights) WaitInitial(timeout time.Duration) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.waited = append(f.waited, timeout)
	return f.answered
}

func (f *fakeRights) waits() []time.Duration {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.waited
}

func grant(t *testing.T, f *fakeRights) {
	previous := connectRights
	connectRights = func(string, string) (rights, error) { return f, nil }
	t.Cleanup(func() { connectRights = previous })
}

func run(args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	return execute(args, stdin, stdout, stderr, make(chan struct{}), make(chan os.Signal))
}

func args(t *testing.T) ([]string, string) {
	cursor := filepath.Join(t.TempDir(), "cursor.json")
	t.Setenv("VANTARE_NATIVE_DATA_ROOT", t.TempDir())
	return []string{"--stream", "--cursor", cursor, "--pipe-name", "engineer-test", "--core-image", "core.exe"}, cursor
}

func TestStreamWithoutRightsEmitsNothing(t *testing.T) {
	for name, f := range map[string]*fakeRights{"sin respuesta": {}, "denegado": {answered: true}} {
		a, cursor := args(t)
		grant(t, f)
		var out bytes.Buffer
		if err := run(a, strings.NewReader(""), &out, io.Discard); err == nil || out.Len() != 0 {
			t.Error(name, err, out.Len())
		}
		if _, err := os.Stat(cursor); err == nil {
			t.Error(name, "consumió el cursor")
		}
	}
}

// rightsHost es un núcleo de prueba: responde en la tubería de control de pipe.
func rightsHost(t *testing.T, photo string, engineerGrant *atomic.Bool) {
	t.Helper()
	stop, err := pipe.NewEvent()
	if err != nil {
		t.Fatal(err)
	}
	listener, err := pipe.NewListener(ipc.PipeName(photo), stop, pipe.IOTimeout)
	if err != nil {
		t.Fatal(err)
	}
	server, err := listener.Instance()
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for revision := uint64(1); ; revision++ {
			// Falla si el cliente se fue antes de aceptarlo: se sigue sirviendo.
			accepted := server.Accept()
			if stop.IsSet() {
				server.Close()
				return
			}
			next, err := listener.Instance()
			if err != nil {
				t.Error(err)
				server.Close()
				return
			}
			if _, err := ipc.ReadRequest(server); accepted == nil && err == nil {
				policy := ipc.Policy{Version: ipc.ControlVersion, Epoch: 1, Revision: revision, CheckedAtMs: ipc.NowMS(),
					State: ipc.AccessState{Kind: ipc.AccessStateActive}, Catalog: ipc.CatalogAccessPro,
					Engineer: engineerGrant.Load()}
				if ipc.ControlWrite(server, ipc.ControlResponse{Version: ipc.ControlVersion, Sequence: 1, Policy: policy}) == nil {
					_, _ = io.Copy(io.Discard, server) // el cliente cierra primero
				}
			}
			server.Close()
			server = next
		}
	}()
	t.Cleanup(func() { stop.Set(); <-done; stop.Close() })
}

// El arranque real: cliente de derechos contra un núcleo de prueba autenticado
// por su imagen.
func TestStreamStartsOnlyWithTheExpectedCoreGrant(t *testing.T) {
	image, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name, image string
		grant, host bool
		starts      bool
	}{
		{"concedido", image, true, true, true},
		{"denegado", image, false, true, false},
		{"otro ejecutable", image + ".otro", true, true, false},
		{"sin núcleo", image, true, false, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			a, _ := args(t)
			name := fmt.Sprintf("vantare-test-engineer-%d-%s", os.Getpid(), rand.Text())
			a = append(a[:len(a)-4], "--pipe-name", name, "--core-image", c.image)
			var grant atomic.Bool
			grant.Store(c.grant)
			if c.host {
				rightsHost(t, name, &grant)
			}
			var out bytes.Buffer
			err := run(a, strings.NewReader(""), &out, io.Discard)
			if c.starts {
				if err != nil || out.Len() == 0 {
					t.Fatal(err, out.Len())
				}
			} else if !errors.Is(err, errDenied) || out.Len() != 0 {
				t.Fatal(err, out.Len())
			}
		})
	}
}

func TestStreamSpeaksAcknowledgesAndStopsWhenAuthorityIsLost(t *testing.T) {
	a, cursor := args(t)
	f := &fakeRights{answered: true}
	f.granted.Store(true)
	grant(t, f)
	input, feed := io.Pipe()
	output, sink := io.Pipe()
	var radio bytes.Buffer
	done := make(chan error, 1)
	go func() {
		err := run(a, input, sink, &radio)
		sink.Close()
		done <- err
	}()
	t.Cleanup(func() { feed.Close() })
	if hello, err := flows.ReadHello(output); err != nil || hello != nil {
		t.Fatal(hello, err)
	}
	journal := flows.NewJournal(flows.Cursor{Epoch: 1})
	photo := func(sequence uint64, laps uint32) *domain.Snapshot {
		s := &domain.Snapshot{Epoch: 1, Sequence: sequence}
		s.State.SourceState = domain.SourceStateLive
		s.State.Player = &domain.Player{Car: 7}
		s.State.Cars = []domain.Car{{ID: 7, Laps: domain.Reliable(laps)}}
		s.State.Flags = domain.Reliable([]domain.Flag{{Kind: domain.FlagKind{Tag: domain.FlagKindYellow}, Scope: domain.FlagScope{Tag: domain.FlagScopeSession}}})
		return s
	}
	send := func(frame flows.Frame) flows.Cursor {
		t.Helper()
		if err := flows.WriteFrame(feed, &frame); err != nil {
			t.Fatal(err)
		}
		ack, err := flows.ReadAck(output)
		if err != nil {
			t.Fatal(err)
		}
		return ack
	}
	first := photo(1, 0)
	base := send(flows.Frame{Snapshot: first, Tail: journal.Tail()})
	second := photo(2, 1)
	journal.Observe(first, second)
	delivery, err := flows.NewConsumer(base).Poll(journal)
	if err != nil {
		t.Fatal(err)
	}
	if ack := send(flows.Frame{Snapshot: second, Tail: journal.Tail(), Delivery: delivery}); ack != journal.Tail() {
		t.Fatal(ack)
	}
	f.granted.Store(false)
	select {
	case err = <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("sin autoridad no terminó")
	}
	if !errors.Is(err, errDenied) || !strings.Contains(radio.String(), "flags.yellow") {
		t.Fatal(err, radio.String())
	}
	if saved, err := engineer.LoadCursor(cursor); err != nil || *saved != journal.Tail() {
		t.Fatal(saved, err)
	}
}
