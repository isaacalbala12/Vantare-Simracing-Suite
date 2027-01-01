//go:build windows

// vantare-engineer es el proceso bajo demanda de radio y voz: consume el journal
// del núcleo, sin interfaz, lectura del juego, red ni síntesis.
package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"time"

	"vantare/core/internal/engineer"
	"vantare/core/internal/flows"
	"vantare/core/internal/guard"
	"vantare/core/internal/ipc"
	"vantare/core/internal/services/diagnostics"
)

// Las fija el enlazador en los paquetes publicados.
var (
	version = "0.0.0"
	channel = "development"
)

const (
	usage = "uso: --pipe | --stream; --cursor R [--pipe-name N] [--core-image R] [--locale es|en|it|pt-BR] [--clips CARPETA] [--settings RUTA]"
	poll  = 50 * time.Millisecond
	// Un ciclo de lectura de derechos más el arranque del publicador.
	initialRights = 10 * time.Second
	staleAfter    = 500 * time.Millisecond
)

type options struct {
	stream                                   bool
	cursor, pipe, clips, coreImage, settings string
	locale                                   engineer.Locale
}

func parseOptions(args []string) (options, error) {
	var o options
	mode := false
	for i := 0; i < len(args); i++ {
		flag := args[i]
		if (flag == "--stream" || flag == "--pipe") && !mode {
			mode, o.stream = true, flag == "--stream"
			continue
		}
		target := map[string]*string{"--cursor": &o.cursor, "--clips": &o.clips, "--core-image": &o.coreImage,
			"--pipe-name": &o.pipe, "--settings": &o.settings}[flag]
		if target == nil && flag != "--locale" || flag == "--settings" && o.settings != "" {
			return o, errors.New(usage)
		}
		if i+1 == len(args) {
			return o, fmt.Errorf("falta el valor de %s", flag)
		}
		i++
		if target != nil {
			*target = args[i]
			continue
		}
		locale, ok := engineer.ParseLocale(args[i])
		if !ok {
			return o, errors.New("locale: es|en|it|pt-BR")
		}
		o.locale = locale
	}
	if o.cursor == "" {
		return o, errors.New("ambos modos requieren --cursor R")
	}
	return o, nil
}

// rights es la concesión que publica el núcleo autenticado.
type rights interface {
	// Engineer es false sin respuesta, caducada o denegada.
	Engineer() bool
	WaitInitial(time.Duration) bool
	Close() error
}

// feed es el Feed de ipc visto como concesión de Engineer.
type feed struct{ *ipc.Feed }

func (f feed) Engineer() bool { return f.Policy().Engineer }

type events interface {
	Next(time.Duration) (flows.Frame, bool, error)
	Ack(flows.Cursor) error
	Close()
}

// connectRights sigue los derechos del núcleo autenticado; sin respuesta vigente
// no se concede nada.
var connectRights = func(pipeName, coreImage string) (rights, error) {
	granted, err := ipc.ConnectFeed(pipeName, coreImage)
	if err != nil {
		return nil, err
	}
	return feed{granted}, nil
}

var connectEvents = func(pipeName, coreImage string, cursor *flows.Cursor) (events, error) {
	return flows.ConnectEvents(flows.EventPipeName(pipeName), cursor,
		func(peer ipc.Peer) bool { return peer.IsImage(coreImage) })
}

func main() {
	defer diagnostics.CapturePanic()
	if len(os.Args) > 1 && os.Args[1] == "--version" {
		fmt.Printf("Vantare Native %s (%s)\n", version, channel)
		return
	}
	runtime.GOMAXPROCS(2) // como el núcleo: con uno por procesador, siete hilos más y nada que hacer
	// MCI ata cada clip al hilo que lo abrió.
	runtime.LockOSThread()
	stop := make(chan struct{})
	interrupt := make(chan os.Signal, 1)
	signal.Notify(interrupt, os.Interrupt)
	if err := execute(os.Args[1:], os.Stdin, os.Stdout, os.Stderr, stop, interrupt); err != nil {
		fmt.Fprintf(os.Stderr, "Engineer: %v\n", err)
		os.Exit(1)
	}
}

type consumer struct {
	options options
	radio   *engineer.Radio
	local   *engineer.Local
	start   time.Time
	warning string // cursor sin guardar
}

func execute(args []string, stdin io.Reader, stdout, stderr io.Writer, stop chan struct{}, interrupt <-chan os.Signal) error {
	o, err := parseOptions(args)
	if err != nil {
		return err
	}
	stderr = sink{stderr}
	clips := o.clips
	if clips == "" {
		clips = engineer.DefaultCacheRoot()
	}
	radio, err := engineer.NewRadio(o.locale, clips)
	if err != nil {
		return err
	}
	// El banco stream no toca los ajustes de producto salvo que se pidan.
	if o.settings == "" && !o.stream {
		root, err := ipc.RootFromEnv()
		if err != nil {
			return err
		}
		o.settings = root.Engineer()
	}
	seed := engineer.DefaultSettings()
	seed.Locale = o.locale.Code()
	seed.Enabled = o.stream // el banco se pide a mano; el producto espera a sus ajustes
	// El banco solo suena si se le dan clips: no toca la caché del producto.
	if o.stream && o.clips == "" {
		seed.Volume = 0
	}
	if _, err := radio.Configure(seed); err != nil {
		return err
	}
	c := &consumer{options: o, radio: radio, start: time.Now()}
	if o.settings != "" {
		c.local = engineer.NewLocal(o.settings, seed, clips)
		defer c.local.Background()()
		defer radio.KeepHistory(filepath.Join(filepath.Dir(o.settings), "engineer-history"))()
		defer radio.KeepPitEntries(filepath.Dir(o.settings))()
	}
	if o.pipe == "" {
		if c.options.pipe, err = ipc.DefaultPipeName(); err != nil {
			return err
		}
	}
	if o.coreImage == "" {
		self, err := os.Executable()
		if err != nil {
			return err
		}
		c.options.coreImage = filepath.Join(filepath.Dir(self), "vantare-core.exe")
	}
	if o.stream {
		err = c.stream(stdin, stdout, stderr)
	} else {
		guard.Go("espera de parada", func() {
			defer close(stop)
			// EOF en stdin o Ctrl+C terminan el consumidor.
			eof := make(chan struct{})
			guard.Go("lector de stdin", func() {
				defer close(eof) // sin lector se para igual
				// Antes de soltar la parada: el informe se escribe con el proceso vivo.
				defer guard.Catch("lector de stdin", nil)
				_, _ = io.Copy(io.Discard, stdin)
			})
			select {
			case <-eof:
			case <-interrupt:
			}
		})
		// En --pipe stdout solo es el parte; en --stream es el protocolo.
		err = c.pipe(sink{stdout}, stop)
	}
	stopped := radio.Clear()
	err = errors.Join(err, stopped)
	if c.local != nil {
		message := ""
		if err != nil {
			message = err.Error()
		}
		c.local.Publish(radio, false, message)
	}
	return err
}

func (c *consumer) now() time.Duration { return time.Since(c.start) }

func (c *consumer) pollLocal(output io.Writer) error {
	if c.local == nil {
		return nil
	}
	return c.local.Poll(c.radio, output)
}

func (c *consumer) publish(runtimeError string) {
	if c.local != nil {
		c.local.Publish(c.radio, true, runtimeError)
	}
}

// sink: abierto sin consola, la salida es un identificador nulo y escribir
// falla. Lo que no se puede escribir se pierde, como en Rust.
type sink struct{ to io.Writer }

func (s sink) Write(p []byte) (int, error) {
	_, _ = s.to.Write(p)
	return len(p), nil
}

var errDenied = errors.New("la radio requiere una licencia válida de Engineer")

// stream es el banco por stdin/stdout: exige la misma concesión que el modo pipe.
func (c *consumer) stream(stdin io.Reader, stdout, stderr io.Writer) (err error) {
	granted, err := connectRights(c.options.pipe, c.options.coreImage)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, granted.Close()) }()
	require := func() error {
		if granted.Engineer() {
			return nil
		}
		return errDenied
	}
	if !granted.WaitInitial(initialRights) {
		return errors.New("derechos sin respuesta inicial en 10 s; reintentar con el núcleo visible")
	}
	if err := require(); err != nil {
		return err
	}
	consumerState, err := engineer.Resume(c.options.cursor)
	if err != nil {
		return err
	}
	if err := flows.WriteHello(stdout, consumerState.Cursor()); err != nil {
		return err
	}
	type read struct {
		frame flows.Frame
		err   error
	}
	// Cola de uno: la lectura queda fuera de los plazos de voz.
	input := make(chan read, 1)
	done := make(chan struct{})
	defer close(done)
	guard.Go("lector del banco", func() {
		// Sin lector el banco termina; no se queda esperando.
		defer guard.Catch("lector del banco", func() {
			select {
			case input <- read{err: errors.New("la lectura terminó con pánico")}:
			case <-done:
			}
		})
		for {
			frame, err := flows.ReadFrame(stdin)
			select {
			case input <- read{frame, err}:
			case <-done:
				return
			}
			if err != nil {
				return
			}
		}
	})
	ticker := time.NewTicker(poll)
	defer ticker.Stop()
	for {
		if err := require(); err != nil {
			return err
		}
		if err := c.pollLocal(stderr); err != nil {
			return err
		}
		select {
		case next := <-input:
			if errors.Is(next.err, io.EOF) {
				return nil
			}
			if next.err != nil {
				return next.err
			}
			if err := require(); err != nil {
				return err
			}
			applied, err := consumerState.Apply(&next.frame, c.options.cursor)
			if err != nil {
				return err
			}
			if err := c.radio.Ingest(next.frame.Snapshot, &applied, c.now(), stderr); err != nil {
				return err
			}
			fmt.Fprintf(stderr, "Engineer: evento=%t hueco=%t\n", applied.Event != nil, applied.Gap != nil)
			if err := flows.WriteAck(stdout, *consumerState.Cursor()); err != nil {
				return err
			}
		case <-ticker.C:
			if err := c.radio.Tick(c.now(), stderr); err != nil {
				return err
			}
		}
		c.publish("")
	}
}

var (
	gapNames  = []string{"CoreRestart", "Retention", "InvalidCursor", "RecordingDisabled"}
	factNames = []string{"LapCompleted", "FlagChanged", "SessionChanged", "SessionStateChanged", "SourceChanged"}
)

// statusLine resume una entrega en el JSONL de estado.
func statusLine(cursor flows.Cursor, applied engineer.Applied, recording flows.RecordingStatus) string {
	fact, gap := "None", "None"
	if applied.Fact != nil {
		fact = "Some(" + factNames[applied.Fact.Kind.Tag] + ")"
	}
	if applied.Gap != nil {
		gap = "Some(" + gapNames[*applied.Gap] + ")"
	}
	state := []string{"Disabled", "Active", "Degraded"}[recording.State]
	if recording.State == flows.RecordingDegraded {
		state += "(" + string(recording.Cause) + ")"
	}
	return fmt.Sprintf(`{"cursor":[%d,%d],"event":%t,"fact":%q,"gap":%q,"recording":%q,"version":"vantare.radio.status.v1"}`+"\n",
		cursor.Epoch, cursor.Index, applied.Event != nil, fact, gap, state)
}

func (c *consumer) pipe(stdout io.Writer, stop <-chan struct{}) (err error) {
	// La tecla de callarlo llega al hilo que la registra.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if c.local != nil {
		defer c.local.ReleaseKey()
	}
	granted, err := connectRights(c.options.pipe, c.options.coreImage)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, granted.Close()) }()
	consumerState, err := engineer.Resume(c.options.cursor)
	if err != nil {
		return err
	}
	// El estado publicado lleva un texto fijo: el error cambia en cada intento y
	// lo reescribiría cada segundo. El detalle va al parte.
	consumerState.Unsaved = func(failure error) {
		c.warning = ""
		detail := ""
		if failure != nil {
			c.warning, detail = "cursor sin guardar; se reintenta", failure.Error()
		}
		fmt.Fprintf(stdout, `{"version":"vantare.radio.status.v1","warning":%q,"detail":%q}`+"\n", c.warning, detail)
	}
	client, err := connectEvents(c.options.pipe, c.options.coreImage, consumerState.Cursor())
	if err != nil {
		return err
	}
	defer client.Close()
	if _, err := io.WriteString(stdout, `{"version":"vantare.radio.status.v1","events":"connecting","spotter":"waiting_spatial"}`+"\n"); err != nil {
		return err
	}
	// El cursor no debe consumir los primeros hechos antes de conocer la
	// política; sin respuesta a tiempo se mantiene la denegación.
	granted.WaitInitial(time.Second)
	// Solo se pide el cálculo si hay voz de estrategia. La misma foto que
	// enseña el widget llega a la radio por el canal de hechos.
	var strategy *ipc.Subscriber
	defer func() {
		if strategy != nil {
			err = errors.Join(err, strategy.Close())
		}
	}()
	lastPhoto, sourceLost := time.Now(), true
	var revision [2]uint64
	seen := false
	for !isClosed(stop) {
		if err := c.pollLocal(stdout); err != nil {
			return err
		}
		wantStrategy := granted.Engineer() && c.radio.WantsStrategy()
		if wantStrategy && strategy == nil {
			var demand ipc.Demand
			demand.Request(ipc.LiveStrategy, 5000)
			strategy, err = ipc.ConnectRequested(c.options.pipe, demand, func(peer *ipc.Peer) bool {
				return peer.IsImage(c.options.coreImage)
			})
			if err != nil {
				return err
			}
		} else if !wantStrategy && strategy != nil {
			err = strategy.Close()
			strategy = nil
			if err != nil {
				return err
			}
		}
		frame, ok, err := client.Next(poll)
		if err != nil {
			return err
		}
		if ok {
			applied, err := consumerState.Apply(&frame, c.options.cursor)
			if err != nil {
				return err
			}
			if granted.Engineer() {
				err = c.radio.Ingest(frame.Snapshot, &applied, c.now(), stdout)
			} else {
				err = c.radio.Clear()
			}
			if err != nil {
				return err
			}
			if current := [2]uint64{frame.Snapshot.Epoch, frame.Snapshot.Sequence}; !seen || current != revision {
				revision, seen = current, true
				lastPhoto, sourceLost = time.Now(), false
			}
			if applied.Event != nil || applied.Fact != nil || applied.Gap != nil {
				if _, err := io.WriteString(stdout, statusLine(*consumerState.Cursor(), applied, frame.Recording)); err != nil {
					return err
				}
			}
			if err := client.Ack(*consumerState.Cursor()); err != nil {
				return err
			}
		}
		if !sourceLost && time.Since(lastPhoto) >= staleAfter {
			if err := c.radio.Clear(); err != nil {
				return err
			}
			sourceLost = true
			if _, err := io.WriteString(stdout, `{"version":"vantare.radio.status.v1","source":"stale","clear":true}`+"\n"); err != nil {
				return err
			}
		}
		if granted.Engineer() {
			err = c.radio.Tick(c.now(), stdout)
		} else {
			err = c.radio.Clear()
		}
		if err != nil {
			return err
		}
		if c.local != nil {
			if err := c.local.Keyboard(c.radio, granted.Engineer(), time.Now()); err != nil {
				return err
			}
			c.local.Serve(c.radio, granted.Engineer(), c.now())
		}
		if sourceLost {
			c.publish("fuente ausente/obsoleta; esperando fotos y eventos")
		} else {
			c.publish(c.warning)
		}
	}
	return nil
}

func isClosed(stop <-chan struct{}) bool {
	select {
	case <-stop:
		return true
	default:
		return false
	}
}
