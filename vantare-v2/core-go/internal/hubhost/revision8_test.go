//go:build windows

package hubhost

// Revisión 8 de #3049: prueba que HOY FALLA.

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/ipc/pipe"
)

type picture struct{ size int }

func (picture) Methods() []string { return []string{"preview.render"} }
func (picture) Topics() []string  { return nil }
func (p picture) Request(module.Host, uint32, string, json.RawMessage) (any, error) {
	return struct {
		PNG string `json:"pngBase64"`
	}{strings.Repeat("A", p.size)}, nil
}

type idleCore struct{ Core }

func (idleCore) Status(time.Time) module.CoreStatus                  { return module.CoreStatus{} }
func (idleCore) SourceConnected(time.Time) bool                      { return false }
func (idleCore) Reply(time.Time) (id uint32, r any, e error, k bool) { return }

// El plazo de 100 ms es para no dormirse leyendo, pero Pipe lo aplica también al
// escribir. Un mensaje que no cabe en los 64 KiB de la tubería necesita que
// Electron lea; si está ocupado un instante (el juego cargando, el equipo que
// despierta), la escritura caduca, la sesión acaba con error y el Hub se cierra
// con lo que hubiera sin guardar.
func TestRevision8ABusyUIDoesNotLoseTheSession(t *testing.T) {
	for _, c := range []struct {
		name  string
		size  int
		busy  time.Duration
		count int
	}{
		{"control: imagen grande, interfaz atenta", 300 << 10, 0, 1},
		{"control: mensaje pequeño, interfaz ocupada", 10 << 10, 300 * time.Millisecond, 1},
		{"imagen grande, interfaz ocupada 300 ms", 300 << 10, 300 * time.Millisecond, 1},
		{"seis respuestas de 20 KiB, interfaz ocupada 300 ms", 20 << 10, 300 * time.Millisecond, 6},
	} {
		t.Run(c.name, func(t *testing.T) {
			stop, err := pipe.NewEvent()
			if err != nil {
				t.Fatal(err)
			}
			defer stop.Close()
			name, err := randomID()
			if err != nil {
				t.Fatal(err)
			}
			// Igual que Run.
			listener, err := pipe.NewListener("vantare-test-"+name, stop, ioSlice)
			if err != nil {
				t.Fatal(err)
			}
			conn, err := listener.Instance()
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			ui, err := pipe.Connect("vantare-test-"+name, stop, 5*time.Second)
			if err != nil {
				t.Fatal(err)
			}
			defer ui.Close()
			if err := conn.Accept(); err != nil {
				t.Fatal(err)
			}
			session, err := NewSession(Options{Core: idleCore{}, Out: conn, Modules: []module.Module{picture{c.size}}})
			if err != nil {
				t.Fatal(err)
			}
			defer session.Close()
			answered := make(chan bool, 1)
			go func() {
				messages := []string{`{"kind":"hello","version":74}`}
				for id := range c.count {
					messages = append(messages, fmt.Sprintf(`{"kind":"request","id":%d,"request":{"method":"preview.render"}}`, id+1))
				}
				for _, m := range messages {
					if WriteFrame(ui, []byte(m)) != nil {
						answered <- false
						return
					}
				}
				time.Sleep(c.busy)
				reader := &Reader{}
				for got := 0; got < c.count; {
					message, err := reader.Next(ui)
					if err != nil {
						answered <- false
						return
					}
					if message != nil {
						got++
					}
				}
				answered <- true
			}()
			// El bucle de serve.
			reader := &Reader{}
			for served := 0; served < 1+c.count; {
				message, err := reader.Next(conn)
				if err != nil {
					t.Fatal(err)
				}
				if message == nil {
					continue
				}
				served++
				if _, err := session.Receive(message); err != nil {
					t.Fatalf("la sesión acaba y el Hub se cierra: %v", err)
				}
			}
			if !<-answered {
				t.Fatal("la interfaz no recibe la respuesta")
			}
		})
	}
}
