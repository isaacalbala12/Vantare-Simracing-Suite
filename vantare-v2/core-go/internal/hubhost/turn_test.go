package hubhost

import (
	"errors"
	"io"
	"os"
	"testing"
	"time"

	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/hubhost/transport"
)

// promptCore contesta cada petición a los servicios un milisegundo después.
type promptCore struct {
	closingCore
	ready chan uint32
}

func (c *promptCore) Request(id uint32, _ any, _ time.Time) error {
	time.AfterFunc(time.Millisecond, func() { c.ready <- id })
	return nil
}

func (c *promptCore) Reply(time.Time) (uint32, any, error, bool) {
	select {
	case id := <-c.ready:
		return id, struct{}{}, nil, true
	default:
		return 0, nil, nil, false
	}
}

// Una respuesta que llega aparte no espera a que la interfaz vuelva a hablar: el
// hijo encadena diez y se va mal si tardan lo que diez lecturas vacías.
func TestADeferredAnswerDoesNotWaitForTheUI(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	core := &promptCore{closingCore: closingCore{fakeCore: &fakeCore{status: module.CoreStatus{Rights: module.Connected}}},
		ready: make(chan uint32, 1)}
	code, err := Run(Launch{
		Args: Args{Env: module.Env{DataDir: t.TempDir()}}, UI: self,
		UIArgs:        []string{"-test.run=TestElectronHelper", "--", "", "deferred"},
		ControlClosed: func() bool { return false },
		Assemble: func() (Assembly, error) {
			return Assembly{Core: core, Modules: []module.Module{remoteModule{}, transport.Module{}},
				Boot: func() Boot { return Boot{Palette: "vantare", Scheme: "dark", Zoom: 100} }}, nil
		},
	})
	if err != nil || code != 0 {
		t.Fatal(code, err)
	}
}

func TestTheSessionLooksOftenOnlyRightAfterARequest(t *testing.T) {
	for quiet, want := range map[time.Duration]time.Duration{
		0: time.Millisecond, 80 * time.Millisecond: 10 * time.Millisecond, 800 * time.Millisecond: ioSlice, time.Hour: ioSlice,
	} {
		if got := nextTurn(quiet); got != want {
			t.Errorf("%s: %s, want %s", quiet, got, want)
		}
	}
}

// Lo leído aparte llega entero, en orden y con su error al final; sin nadie que
// lo recoja, la goroutine se va.
func TestTheUIIsReadInOrderUntilItsError(t *testing.T) {
	input, output := io.Pipe()
	go func() {
		for _, m := range []string{"uno", "dos", "tres"} {
			_ = WriteFrame(output, []byte(m))
		}
		_ = output.Close()
	}()
	incoming := listen(&Reader{}, input, make(chan struct{}))
	for _, want := range []string{"uno", "dos", "tres"} {
		if in := <-incoming; in.err != nil || string(in.message) != want {
			t.Fatal(string(in.message), in.err)
		}
	}
	if in := <-incoming; !errors.Is(in.err, io.ErrUnexpectedEOF) {
		t.Fatal(in)
	}
	if _, open := <-incoming; open {
		t.Fatal("the listener outlives its input")
	}

	input, output = io.Pipe()
	done := make(chan struct{})
	incoming = listen(&Reader{}, input, done)
	_ = WriteFrame(output, []byte("nadie"))
	close(done)
	_ = output.Close() // en la de verdad, la parada de la tubería suelta la lectura
	for range incoming {
	}
}
