package hubhost

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/hubhost/transport"
	"vantare/core/internal/ipc/pipe"
)

type closingCore struct {
	*fakeCore
	closed bool
}

func (c *closingCore) Close() error { c.closed = true; return nil }

// vanishingCore tiene juego la primera vez que se le pregunta y luego no.
type vanishingCore struct {
	closingCore
	asked bool
}

func (c *vanishingCore) SourceConnected(time.Time) bool {
	first := !c.asked
	c.asked = true
	return first
}

// Un proceso de verdad hace de Electron sobre una tubería de verdad: admisión,
// saludo, una petición y el cierre de la ventana.
func TestTheHostServesARealChildOverARealPipe(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		behaviour string
		source    bool
		code      uint8
		failed    bool
	}{
		"ventana":           {behaviour: "close", code: 0},
		"ventana con juego": {behaviour: "close", source: true, code: 11},
		// El supervisor suelta el Hub mientras Electron termina de irse (#2940).
		"suelta al irse":   {behaviour: "linger", source: true, code: 0},
		"credencial falsa": {behaviour: "intruder", failed: true},
		"interfaz que cae": {behaviour: "crash", failed: true},
		// Otro proceso de la misma imagen, con la credencial buena.
		"otro proceso": {behaviour: "peer", failed: true},
		// El juego se va entre la X y la respuesta: ya no se suelta solo el Hub.
		"juego que se va": {behaviour: "close", code: 0},
	} {
		t.Run(name, func(t *testing.T) {
			// La lista cerrada del entorno no deja pasar la orden: va como argumento.
			core := &closingCore{fakeCore: &fakeCore{status: module.CoreStatus{Rights: module.Connected}, source: c.source}}
			gone := filepath.Join(t.TempDir(), "gone")
			released := func() bool { _, err := os.Stat(gone); return err == nil }
			var assembled interface {
				Core
				io.Closer
			} = core
			if name == "juego que se va" {
				assembled = &vanishingCore{closingCore: *core}
				core = &assembled.(*vanishingCore).closingCore
			}
			code, err := Run(Launch{
				Args:          Args{Env: module.Env{DataDir: t.TempDir()}, Controlled: c.behaviour == "linger"},
				UI:            self,
				UIArgs:        []string{"-test.run=TestElectronHelper", "--", gone, c.behaviour},
				ControlClosed: released,
				Assemble: func() (Assembly, error) {
					return Assembly{Core: assembled, Modules: []module.Module{transport.Module{}},
						Boot: func() Boot { return Boot{Palette: "vantare", Scheme: "dark", Zoom: 100} }}, nil
				},
			})
			if (err != nil) != c.failed || code != c.code {
				t.Fatal(code, err)
			}
			if !c.failed && !core.closed {
				t.Fatal("the link is released")
			}
		})
	}
}

func TestElectronHelper(t *testing.T) {
	name := os.Getenv("VANTARE_HUB_PIPE")
	if name == "" || len(os.Args) < 2 {
		t.Skip("helper")
	}
	behaviour := os.Args[len(os.Args)-1]
	if behaviour == "peer" {
		other := exec.Command(os.Args[0], "-test.run=TestElectronHelper", "--", os.Args[len(os.Args)-2], "close")
		_ = other.Run()
		os.Exit(0)
	}
	stop, err := pipe.NewEvent()
	if err != nil {
		os.Exit(2)
	}
	var conn *pipe.Pipe
	for range 100 {
		if conn, err = pipe.Connect(name, stop, 5*time.Second); err == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err != nil {
		os.Exit(3)
	}
	token := os.Getenv("VANTARE_HUB_TOKEN")
	if behaviour == "intruder" {
		token = strings.Repeat("0", len(token))
	}
	reader := &Reader{}
	send := func(message string) {
		if WriteFrame(conn, []byte(message)) != nil {
			os.Exit(4)
		}
	}
	until := func(kind string) {
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
			message, err := reader.Next(conn)
			if err != nil {
				os.Exit(0) // el anfitrión colgó
			}
			var head struct{ Kind string }
			if message != nil && json.Unmarshal(message, &head) == nil && head.Kind == kind {
				return
			}
		}
		os.Exit(5)
	}
	send(`{"kind":"authenticate","token":"` + token + `"}`)
	until("hello")
	send(`{"kind":"hello","version":74}`)
	if behaviour == "deferred" {
		start := time.Now()
		for id := 1; id <= 10; id++ {
			send(fmt.Sprintf(`{"kind":"request","id":%d,"request":{"method":"fast"}}`, id))
			until("response")
		}
		if time.Since(start) >= 10*ioSlice {
			os.Exit(7)
		}
	}
	send(`{"kind":"request","id":1,"request":{"method":"core.get"}}`)
	until("response")
	if behaviour == "crash" {
		os.Exit(9)
	}
	send(`{"kind":"request","id":2,"request":{"method":"window.close"}}`)
	until("closeRequested")
	send(`{"kind":"closeAnswer","allow":true}`)
	if behaviour == "linger" {
		// Solo cuando el anfitrión ya ha colgado: nada antes lo ve suelto.
		for _, err := reader.Next(conn); err == nil; _, err = reader.Next(conn) {
		}
		if os.WriteFile(os.Args[len(os.Args)-2], nil, 0o600) != nil {
			os.Exit(6)
		}
		os.Exit(0)
	}
	time.Sleep(100 * time.Millisecond)
	os.Exit(0)
}
