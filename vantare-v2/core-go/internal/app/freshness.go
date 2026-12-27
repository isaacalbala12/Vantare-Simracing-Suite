// Registro local de transiciones de frescura (ipc/src/freshness.rs): una línea
// por cambio, sin telemetría ni identidad del piloto. Fallar al escribirlo nunca
// cambia la frescura ni detiene la adquisición.

package app

import (
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"time"

	"vantare/core/internal/domain"
	"vantare/core/internal/guard"
	"vantare/core/internal/ipc"
)

type freshness struct {
	source            domain.SourceState
	inputs, positions domain.Capability
}

func freshnessState(s *domain.Snapshot) freshness {
	return freshness{s.State.SourceState, s.State.Capabilities.DriverInputs, s.State.Capabilities.Positions}
}

var (
	sourceStates = [...]string{"Waiting", "Live", "Paused", "Stale", "Lost"}
	capabilities = [...]string{"Unsupported", "Supported", "WithData", "Fresh"}
	sourceKinds  = [...]string{"Live", "Replay"}
)

// lineSink escribe fuera del bucle de adquisición: abrir el archivo puede tardar
// segundos (visto: 6,5 s en un stat) y quien lee stderr puede no leer. Con la
// cola llena se pierde diagnóstico, nunca una foto.
type lineSink struct {
	lines      chan string
	stop, done chan struct{}
}

const (
	pendingLines = 32
	sinkFlush    = time.Second
	// maxFreshnessLog: al pasarlo, el registro anterior queda en freshness.log.1.
	maxFreshnessLog = 1 << 20
)

// writeTransition se sustituye en las pruebas.
var writeTransition = func(line string) {
	_, _ = io.WriteString(os.Stderr, line) // sin consola no hay donde avisar
	if err := appendLog(line); err != nil {
		fmt.Fprintln(os.Stderr, "registro de frescura:", err)
	}
}

func startSink(name string, write func(string)) *lineSink {
	l := &lineSink{make(chan string, pendingLines), make(chan struct{}), make(chan struct{})}
	guard.Go(name, func() {
		defer close(l.done)
		for {
			select {
			case line := <-l.lines:
				write(line)
			case <-l.stop:
				for {
					select {
					case line := <-l.lines:
						write(line)
					default:
						return
					}
				}
			}
		}
	})
	return l
}

func (l *lineSink) put(line string) {
	select {
	case l.lines <- line:
	default:
	}
}

// Write nunca espera: es la salida de log mientras el núcleo atiende.
func (l *lineSink) Write(p []byte) (int, error) {
	l.put(string(p))
	return len(p), nil
}

// close da un plazo a lo pendiente; una escritura atascada no retiene el cierre.
func (l *lineSink) close() {
	close(l.stop)
	select {
	case <-l.done:
	case <-time.After(sinkFlush):
	}
}

// detach saca del camino del bucle lo que se escriba con log hasta que se llame
// a la función devuelta.
func detach() (*lineSink, func()) {
	previous := log.Writer()
	sink := startSink("salida de errores", func(line string) { _, _ = io.WriteString(previous, line) })
	log.SetOutput(sink)
	return sink, func() {
		log.SetOutput(previous)
		sink.close()
	}
}

func startTransitionLog() *lineSink { return startSink("registro de frescura", writeTransition) }

func (l *lineSink) record(component string, previous freshness, s *domain.Snapshot, reason, detail string) {
	current := freshnessState(s)
	if current.source == domain.SourceStateLive && domain.PlayerClockFrozen(s) && previous.inputs != current.inputs {
		reason = domain.ReasonPlayerClockFrozen.Text()
	}
	if detail == "" {
		detail = "sin detalle del adaptador"
	}
	sourceTime := "None"
	if s.Origin.HasSourceTime {
		sourceTime = s.Origin.SourceTime.String()
	}
	line := fmt.Sprintf("%d pid=%d %s %s->%s inputs=%s->%s positions=%s->%s epoch=%d seq=%d source=%s/%s source_time=%s received_at=%s reason=%s detail=%s\n",
		time.Now().Unix(), os.Getpid(), component,
		sourceStates[previous.source], sourceStates[current.source],
		capabilities[previous.inputs], capabilities[current.inputs],
		capabilities[previous.positions], capabilities[current.positions],
		s.Epoch, s.Sequence, s.Origin.Source.Simulator, sourceKinds[s.Origin.Source.Kind],
		sourceTime, s.Origin.ReceivedAt, reason, detail)
	l.put(line)
}

func logRoot() (string, error) {
	if os.Getenv("VANTARE_NATIVE_DATA_ROOT") == "" && os.Getenv("LOCALAPPDATA") == "" {
		return filepath.Join(os.TempDir(), "Vantare", "native", "logs"), nil
	}
	root, err := ipc.RootFromEnv()
	if err != nil {
		return "", err
	}
	return root.Logs(), nil
}

func appendLog(line string) error {
	dir, err := logRoot()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	path := filepath.Join(dir, "freshness.log")
	flags := os.O_CREATE | os.O_APPEND | os.O_WRONLY
	if info, err := os.Stat(path); err == nil && info.Size()+int64(len(line)) > maxFreshnessLog {
		if os.Rename(path, path+".1") != nil {
			flags |= os.O_TRUNC // otro lo tiene abierto: el tope manda
		}
	}
	file, err := os.OpenFile(path, flags, 0o600)
	if err != nil {
		return err
	}
	_, err = file.WriteString(line)
	return errors.Join(err, file.Close())
}
