package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"vantare/core/internal/core"
	"vantare/core/internal/domain"
	"vantare/core/internal/flows"
	"vantare/core/internal/ipc"
	"vantare/core/internal/ipc/pipe"
	"vantare/core/internal/runtimeservice"
)

// scripted observa como mucho una vez y devuelve los fallos del guion.
type scripted struct {
	poll func(now time.Duration) (bool, error)
	next time.Duration
}

func (s *scripted) Poll(now time.Duration) (domain.Observation, bool, error) {
	ok, err := s.poll(now)
	o := domain.DefaultObservation()
	o.State.SourceState, o.Origin.ReceivedAt = domain.SourceStateLive, now
	return o, ok, err
}
func (s *scripted) NextPoll() (time.Duration, bool)         { return s.next, true }
func (s *scripted) FreshnessDetail(*domain.Snapshot) string { return "" }

type demandFunc func() uint64

func (f demandFunc) Revision() uint64 { return f() }
func (demandFunc) Mask() uint64       { return 1 }

func drive(t *testing.T, speed float64, adapter domain.Adapter, ctx context.Context, demand Demand,
	report func(error), cycle func(*core.Core, bool) error) {
	t.Helper()
	t.Setenv("VANTARE_NATIVE_DATA_ROOT", t.TempDir())
	c := core.New(1)
	defer c.Close()
	if report == nil {
		report = func(error) {}
	}
	if cycle == nil {
		cycle = func(*core.Core, bool) error { return nil }
	}
	if err := Drive(ctx, c, adapter, speed, demand, report, cycle); err != nil {
		t.Fatal(err)
	}
}

// El bucle despierta en el plazo de frescura aunque la fuente no pida nada.
func TestDriveWakesAtTheFreshnessDeadline(t *testing.T) {
	// A 1000x, los 500 ms de frescura son 0,5 ms reales; un frame serían 16 s. Un
	// equipo cargado puede retrasar una vuelta: sin el plazo fallarían todas.
	var waits []time.Duration
	for range 20 {
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		var polls []time.Duration
		adapter := &scripted{next: 1000 * time.Hour, poll: func(now time.Duration) (bool, error) {
			polls = append(polls, now)
			if len(polls) == 2 {
				cancel()
			}
			return len(polls) == 1, nil
		}}
		drive(t, 1000, adapter, ctx, nil, nil, nil)
		cancel()
		if len(polls) < 2 {
			t.Fatalf("lecturas: %v", polls)
		}
		if waits = append(waits, polls[1]-polls[0]); waits[len(waits)-1] <= 8*time.Second {
			return
		}
	}
	t.Fatalf("esperas: %v", waits)
}

// Nada aplaza el cierre ni la demanda más de un frame.
func TestDriveNeverSleepsLongerThanOneFrame(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
	defer cancel()
	polls := 0
	adapter := &scripted{next: time.Hour, poll: func(time.Duration) (bool, error) { polls++; return false, nil }}
	drive(t, 1, adapter, ctx, nil, nil, nil)
	if polls < 10 {
		t.Fatalf("%d vueltas en 500 ms", polls)
	}
}

// Una demanda nueva republica la foto sin esperar a otra observación.
func TestDriveRepublishesWhenTheDemandChanges(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	polls, fresh := 0, 0
	adapter := &scripted{next: time.Millisecond, poll: func(time.Duration) (bool, error) { polls++; return polls == 1, nil }}
	demand := demandFunc(func() uint64 { return uint64(min(polls, 3) / 3) })
	drive(t, 1, adapter, ctx, demand, nil, func(_ *core.Core, isFresh bool) error {
		if isFresh {
			fresh++
		}
		return nil
	})
	if fresh != 2 {
		t.Fatalf("fotos nuevas: %d", fresh)
	}
}

func TestDriveReportsAFailureOnlyWhenItsCauseChanges(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	a, b := errors.New("a"), errors.New("b")
	script := []error{a, a, b, b, nil, b, b}
	adapter := &scripted{next: time.Millisecond, poll: func(time.Duration) (bool, error) {
		if len(script) == 0 {
			cancel()
			return false, nil
		}
		err := script[0]
		script = script[1:]
		return false, err
	}}
	var reported []string
	drive(t, 1, adapter, ctx, nil, func(err error) { reported = append(reported, err.Error()) }, nil)
	if !slices.Equal(reported, []string{"a", "b", "b"}) {
		t.Fatal(reported)
	}
}

type sinks struct{ calls []string }

func (s *sinks) note(call string)                    { s.calls = append(s.calls, call) }
func (s *sinks) Check(*domain.Snapshot)              { s.note("series") }
func (s *sinks) CheckStorage()                       { s.note("storage") }
func (s *sinks) SetDisconnected(bool)                {}
func (s *sinks) RecordingEvent() *ipc.RecordingEvent { return &ipc.RecordingEvent{StartedAtMs: 7} }
func (s *sinks) SetRecordingEvent(e *ipc.RecordingEvent) {
	s.note("aviso " + strconv.FormatUint(e.StartedAtMs, 10))
}
func (s *sinks) Publish(*domain.Snapshot) error { s.note("foto"); return nil }

type hostSink struct{ s *sinks }

func (h hostSink) Publish(*domain.Snapshot) { h.s.note("derechos") }

type eventSink struct{ s *sinks }

func (e eventSink) Publish(*domain.Snapshot, *flows.Journal) { e.s.note("eventos") }

func TestEveryPhotoReachesEveryOutput(t *testing.T) {
	c := core.New(1)
	defer c.Close()
	product, plain := &sinks{}, &sinks{}
	full := &outputs{series: product, publisher: product, host: hostSink{product}, events: eventSink{product}}
	bare := &outputs{series: plain, publisher: plain}
	for _, o := range []*outputs{full, bare} {
		for _, fresh := range []bool{true, true, false} {
			if err := o.cycle(c, fresh); err != nil {
				t.Fatal(err)
			}
		}
	}
	photo := []string{"series", "derechos", "eventos", "aviso 7", "foto"}
	if want := slices.Concat(photo, photo, []string{"storage"}); !reflect.DeepEqual(product.calls, want) {
		t.Errorf("producto: %v", product.calls)
	}
	if want := []string{"series", "foto", "series", "foto", "storage"}; !reflect.DeepEqual(plain.calls, want) {
		t.Errorf("sin producto: %v", plain.calls)
	}
}

func TestTheCoreFeedsSeriesAndEvents(t *testing.T) {
	c := core.New(1)
	defer c.Close()
	series, journal := runtimeservice.StartSessions("", 1, nil, false), flows.NewJournal(flows.Cursor{Epoch: 1})
	connect(c, series, journal)
	if c.Series != series || c.Events != journal {
		t.Error("el núcleo no alimenta series y eventos")
	}
	bare := core.New(1)
	defer bare.Close()
	connect(bare, series, nil)
	if bare.Events != nil {
		t.Error("sin producto no hay eventos")
	}
}

// Con producto, el canal de eventos entrega las fotos solo a la imagen de
// Engineer, y al cancelar la grabación queda cerrada.
func TestServeConnectsEventsOnlyForEngineerAndClosesTheRecording(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for name, engineer := range map[string]string{"engineer": self, "otro": filepath.Join(os.Getenv("SystemRoot"), "System32", "cmd.exe")} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("VANTARE_NATIVE_DATA_ROOT", t.TempDir())
			recordings := t.TempDir()
			pipeName := "vantare-app-" + name + "-" + strconv.Itoa(os.Getpid())
			args := Args{Replay: "../../../testdata/rust-port/lmu47-high-rate-60s.tar.gz", Speed: 1, Simulator: "lmu",
				Pipe: pipeName, EngineerImage: engineer, SeriesDir: recordings}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			done := make(chan error, 1)
			go func() { done <- Serve(ctx, args, &Product{}) }()
			photos(t, pipeName, 2, done, "lmu", 47)
			client, err := flows.ConnectEvents(flows.EventPipeName(pipeName), nil, func(pipe.Peer) bool { return true })
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			wait := 2 * time.Second
			if engineer == self {
				wait = 20 * time.Second
			}
			received := false
			for deadline := time.Now().Add(wait); !received && time.Now().Before(deadline); {
				frame, ok, err := client.Next(100 * time.Millisecond)
				if err != nil {
					t.Fatal(err)
				}
				if ok {
					received = frame.Snapshot != nil && frame.Snapshot.Sequence > 0
					if err := client.Ack(frame.Cursor()); err != nil {
						t.Fatal(err)
					}
				}
			}
			if received != (engineer == self) {
				t.Errorf("fotos por el canal de eventos: %v", received)
			}
			client.Close()
			cancel()
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(filepath.Join(recordings, "recording-status.json"))
			var status struct{ State string }
			if err == nil {
				err = json.Unmarshal(data, &status)
			}
			if err != nil || !strings.EqualFold(status.State, "stopped") {
				t.Errorf("estado de grabación: %s %v", data, err)
			}
		})
	}
}

// Tras una señal hay 4 s para cerrar en orden; cerrado a tiempo, no se fuerza.
func TestASignalForcesTheExitOnlyAfterFourSeconds(t *testing.T) {
	for _, closed := range []bool{false, true} {
		finished, signaled := make(chan struct{}), make(chan os.Signal, 1)
		elapsed := make(chan time.Time, 1)
		var asked time.Duration
		exit := -1
		signaled <- os.Interrupt
		forceExit(finished, signaled, func(d time.Duration) <-chan time.Time {
			asked = d
			if closed {
				close(finished)
			} else {
				elapsed <- time.Time{}
			}
			return elapsed
		}, func(code int) { exit = code })
		if asked != 4*time.Second || closed == (exit == 1) {
			t.Errorf("cerrado=%v: plazo %v, salida %d", closed, asked, exit)
		}
	}
}
