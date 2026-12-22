//go:build windows

package main

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"vantare/core/internal/domain"
	"vantare/core/internal/engineer"
	"vantare/core/internal/flows"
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
}

func (f *fakeRights) Engineer() bool                 { return f.granted.Load() }
func (f *fakeRights) WaitInitial(time.Duration) bool { return f.answered }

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

// Sin cliente de derechos el binario no concede nada.
func TestUnwiredRightsFailClosed(t *testing.T) {
	a, _ := args(t)
	var out bytes.Buffer
	if err := run(a, strings.NewReader(""), &out, io.Discard); err == nil || out.Len() != 0 {
		t.Fatal(err)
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
	if !errors.Is(err, errDenied) || !strings.Contains(radio.String(), "laps.completed") {
		t.Fatal(err, radio.String())
	}
	if saved, err := engineer.LoadCursor(cursor); err != nil || *saved != journal.Tail() {
		t.Fatal(saved, err)
	}
}
