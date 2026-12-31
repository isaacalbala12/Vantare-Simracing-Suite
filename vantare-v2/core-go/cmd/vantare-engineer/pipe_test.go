//go:build windows

package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"vantare/core/internal/domain"
	"vantare/core/internal/engineer"
	"vantare/core/internal/flows"
	"vantare/core/internal/guard"
	"vantare/core/internal/ipc"
	"vantare/core/internal/ipc/pipe"
	"vantare/core/internal/jsonx"
	"vantare/core/internal/services"
	"vantare/core/internal/services/diagnostics"
)

const patience = 10 * time.Second

// output es la salida del consumidor, legible mientras corre.
type output struct {
	mu   sync.Mutex
	text bytes.Buffer
}

func (o *output) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.text.Write(p)
}

func (o *output) String() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.text.String()
}

func eventually(t *testing.T, what string, done func() bool) {
	t.Helper()
	for deadline := time.Now().Add(patience); !done(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal(what)
		}
	}
}

// worker es el consumidor en --pipe contra un publicador de eventos real.
type worker struct {
	flag    domain.FlagKindTag // la bandera de las fotos que se publiquen
	t       *testing.T
	host    *flows.EventHost
	journal *flows.Journal
	photo   *domain.Snapshot
	out     output
	cursor  string
	stdin   *io.PipeWriter
	done    chan error
}

// switchOn guarda los ajustes de quien lo ha encendido.
func switchOn(t *testing.T) {
	t.Helper()
	root, err := ipc.RootFromEnv()
	if err != nil {
		t.Fatal(err)
	}
	settings := engineer.DefaultSettings()
	settings.Enabled = true
	data, err := jsonx.Marshal(settings)
	if err == nil {
		err = os.MkdirAll(root.Native(), 0o700)
	}
	if err == nil {
		err = os.WriteFile(ipc.EngineerSettings2Path(root.Engineer()), data, 0o600)
	}
	if err != nil {
		t.Fatal(err)
	}
}

func lapPhoto(sequence uint64, laps uint32) *domain.Snapshot {
	s := &domain.Snapshot{Epoch: 1, Sequence: sequence}
	s.State.SourceState = domain.SourceStateLive
	s.State.Player = &domain.Player{Car: 7}
	s.State.Cars = []domain.Car{{ID: 7, Laps: domain.Reliable(laps)}}
	return s
}

// startWorker publica con accept y arranca el consumidor, ya encendido,
// esperando coreImage.
func startWorker(t *testing.T, coreImage string, accept func(pipe.Peer) bool) *worker {
	t.Helper()
	t.Setenv("VANTARE_NATIVE_DATA_ROOT", t.TempDir())
	switchOn(t)
	return workerWithSettings(t, coreImage, accept)
}

// workerWithSettings lo arranca con los ajustes que haya en la raíz de datos.
func workerWithSettings(t *testing.T, coreImage string, accept func(pipe.Peer) bool) *worker {
	t.Helper()
	name := fmt.Sprintf("vantare-test-pipe-%d-%s", os.Getpid(), rand.Text())
	host, err := flows.StartEventHost(flows.EventPipeName(name), 1, "", accept)
	if err != nil {
		t.Fatal(err)
	}
	w := &worker{t: t, flag: domain.FlagKindYellow, host: host, journal: flows.NewJournal(host.Base()), done: make(chan error, 1),
		cursor: filepath.Join(t.TempDir(), "cursor.json")}
	w.publish(0)
	input, stdin := io.Pipe()
	w.stdin = stdin
	go func() {
		w.done <- run([]string{"--pipe", "--cursor", w.cursor, "--pipe-name", name, "--core-image", coreImage}, input, &w.out, io.Discard)
	}()
	t.Cleanup(func() {
		stdin.Close()
		select {
		case err := <-w.done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(patience):
			t.Error("no terminó con EOF")
		}
		host.Close()
		w.journal.Close()
	})
	return w
}

// publish avanza a una foto nueva con laps vueltas.
func (w *worker) publish(laps uint32) {
	sequence := uint64(1)
	if w.photo != nil {
		sequence = w.photo.Sequence + 1
	}
	next := lapPhoto(sequence, laps)
	next.State.Flags = domain.Reliable([]domain.Flag{{Kind: domain.FlagKind{Tag: w.flag}, Scope: domain.FlagScope{Tag: domain.FlagScopeSession}}})
	if w.photo != nil {
		w.journal.Observe(w.photo, next)
	}
	w.photo = next
	w.host.Publish(next, w.journal)
}

// confirmed espera a que el cursor guardado llegue al final del registro.
func (w *worker) confirmed() {
	w.t.Helper()
	eventually(w.t, "evento sin confirmar", func() bool {
		saved, err := engineer.LoadCursor(w.cursor)
		return err == nil && saved != nil && *saved == w.journal.Tail()
	})
}

const (
	message = `"intent":` // no «intent»: «se reintenta» también lo lleva
	spoken  = message + `"flags.`
	handled = `"fact":"Some(LapCompleted)"`
	stale   = `"source":"stale"`
)

func self(t *testing.T) string {
	image, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return image
}

func own(peer pipe.Peer) bool { return peer.PID == uint32(os.Getpid()) }

// Habla solo con concesión, calla al revocarla y con foto vieja, confirma los
// hechos en los dos casos y para con EOF.
func TestPipeModeFollowsRightsAndFreshness(t *testing.T) {
	f := &fakeRights{answered: true}
	grant(t, f)
	w := startWorker(t, self(t), own)
	w.confirmed()
	w.publish(1)
	// El cursor se guarda antes de mirar la concesión: solo el parte de ese hecho
	// dice que ya la miró.
	eventually(t, "hecho sin procesar", func() bool { return strings.Contains(w.out.String(), handled) })
	if strings.Contains(w.out.String(), message) {
		t.Fatal("habló sin concesión", w.out.String())
	}
	f.granted.Store(true)
	start := time.Now()
	w.publish(2)
	eventually(t, "no habla con concesión", func() bool { return strings.Count(w.out.String(), spoken) == 1 })
	w.confirmed()
	// Sin fotos nuevas, a los 500 ms retira lo presentado una sola vez.
	eventually(t, "no calla con foto vieja", func() bool { return strings.Contains(w.out.String(), stale) })
	if since := time.Since(start); since < 500*time.Millisecond {
		t.Fatal("foto vieja demasiado pronto", since)
	}
	time.Sleep(3 * poll)
	if strings.Count(w.out.String(), stale) != 1 {
		t.Fatal(w.out.String())
	}
	f.granted.Store(false)
	w.publish(3)
	w.confirmed()
	time.Sleep(3 * poll)
	if strings.Count(w.out.String(), spoken) != 1 {
		t.Fatal("habló revocada", w.out.String())
	}
	if len(f.waits()) != 1 || f.waits()[0] != time.Second {
		t.Error("plazo inicial", f.waits())
	}
}

func TestPipeModeRejectsAnotherCoreImage(t *testing.T) {
	f := &fakeRights{answered: true}
	f.granted.Store(true)
	grant(t, f)
	var connections atomic.Int32
	w := startWorker(t, self(t)+".otro", func(pipe.Peer) bool { connections.Add(1); return true })
	eventually(t, "no reintenta", func() bool { return connections.Load() >= 2 })
	w.publish(1)
	time.Sleep(3 * poll)
	if saved, err := engineer.LoadCursor(w.cursor); err != nil || saved != nil || strings.Contains(w.out.String(), message) {
		t.Fatal("aceptó otra imagen", saved, err, w.out.String())
	}
}

// El banco stream espera 10 s la primera respuesta y sin ella no decide nada.
func TestStreamInitialDeadline(t *testing.T) {
	a, _ := args(t)
	f := &fakeRights{}
	grant(t, f)
	err := run(a, strings.NewReader(""), io.Discard, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "10 s") || f.queries.Load() != 0 || len(f.waits()) != 1 || f.waits()[0] != 10*time.Second {
		t.Fatal(err, f.queries.Load(), f.waits())
	}
}

type panicReader struct{}

func (panicReader) Read([]byte) (int, error) { panic("lectura") }

// crash provoca un pánico en el hilo principal o en el lector de stdin.
func crash(where, cursor string) {
	services.PostHogKey = "test"
	// Con el disco lento, el proceso no puede irse antes de acabar el informe.
	record := guard.Record
	guard.Record = func(value any) { time.Sleep(300 * time.Millisecond); record(value) }
	if where == "rights" {
		// Como dentro de un lector del Feed: lo recoge y el proceso sigue.
		func() {
			defer guard.Catch("lector de derechos", nil)
			panic("derechos")
		}()
		return
	}
	connectRights = func(string, string) (rights, error) {
		if where == "main" {
			panic("derechos")
		}
		f := &fakeRights{answered: true}
		f.granted.Store(true)
		return f, nil
	}
	mode := "--" + strings.TrimPrefix(where, "main-")
	if where == "main" {
		mode = "--pipe"
	}
	args := []string{mode, "--cursor", cursor, "--pipe-name", "vantare-test-crash", "--core-image", "core.exe"}
	if where == "main" {
		os.Args = append([]string{"vantare-engineer"}, args...)
		main()
		return
	}
	if execute(args, panicReader{}, io.Discard, io.Discard, make(chan struct{}), make(chan os.Signal)) != nil {
		os.Exit(1)
	}
}

// Todo pánico, también de una goroutine, deja su informe local. El principal
// cierra con error; sin lector el modo pipe para limpio y el banco falla.
func TestEveryPanicLeavesACrashReport(t *testing.T) {
	if where := os.Getenv("VANTARE_CRASH"); where != "" {
		crash(where, filepath.Join(t.TempDir(), "cursor.json"))
		return
	}
	for _, where := range []string{"main", "pipe", "stream", "rights"} {
		t.Setenv("VANTARE_NATIVE_DATA_ROOT", t.TempDir())
		root, err := ipc.RootFromEnv()
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(root.Native(), 0o700); err != nil {
			t.Fatal(err)
		}
		consent := diagnostics.Privacy{Crashes: true, CrashesDecided: true}
		if _, err := diagnostics.Save(root.Native(), consent, func(p diagnostics.Privacy) error {
			data, err := jsonx.Marshal(p)
			if err != nil {
				return err
			}
			return os.WriteFile(filepath.Join(root.Native(), diagnostics.PrivacyFile), data, 0o600)
		}); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), patience)
		defer cancel()
		child := exec.CommandContext(ctx, self(t), "-test.run=^TestEveryPanicLeavesACrashReport$")
		child.Env = append(os.Environ(), "VANTARE_CRASH="+where)
		out, err := child.CombinedOutput()
		reports, _ := os.ReadDir(filepath.Join(root.Native(), "crashes"))
		clean := where == "pipe" || where == "rights"
		if (err == nil) != clean || ctx.Err() != nil || len(reports) != 1 {
			t.Errorf("%s: informes=%d %v\n%s", where, len(reports), err, out)
		}
	}
}

// Revocada la concesión sin fotos nuevas, la radio deja de avanzar: ni caduca ni
// presenta nada por su cuenta.
func TestPipeModeStopsTheRadioWhenRevoked(t *testing.T) {
	f := &fakeRights{answered: true}
	f.granted.Store(true)
	grant(t, f)
	w := startWorker(t, self(t), own)
	w.confirmed()
	w.publish(1)
	eventually(t, "no habla", func() bool { return strings.Contains(w.out.String(), spoken) })
	f.granted.Store(false)
	eventually(t, "no calla con foto vieja", func() bool { return strings.Contains(w.out.String(), stale) })
	time.Sleep(3 * poll)
	_, after, _ := strings.Cut(w.out.String(), spoken) // antes hay el clear inicial
	if strings.Contains(after, `{"version":"vantare.radio.status.v1","clear":true}`) {
		t.Fatal("la radio siguió tras revocar", w.out.String())
	}
}

// Sin ajustes, o con el v1 que nacía encendido, no dice nada aunque haya derecho.
func TestPipeModeIsSilentUntilSomeoneSwitchesItOn(t *testing.T) {
	f := &fakeRights{answered: true}
	f.granted.Store(true)
	grant(t, f)
	t.Setenv("VANTARE_NATIVE_DATA_ROOT", t.TempDir())
	root, err := ipc.RootFromEnv()
	if err == nil {
		err = os.MkdirAll(root.Native(), 0o700)
	}
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(root.Engineer(), []byte(`{"version":1,"enabled":true,"locale":"es","voice":true,"families":{"fuel":true,"flags":true,"pitstops":true,"laps":true}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	w := workerWithSettings(t, self(t), own)
	w.confirmed()
	w.publish(1)
	eventually(t, "hecho sin procesar", func() bool { return strings.Contains(w.out.String(), handled) })
	time.Sleep(3 * poll)
	if strings.Contains(w.out.String(), message) {
		t.Fatal("habló sin que nadie lo encendiera", w.out.String())
	}
	switchOn(t)
	time.Sleep(3 * poll)
	w.publish(2)
	eventually(t, "encendido no habla", func() bool { return strings.Contains(w.out.String(), spoken) })
}

// El buzón llega al bucle de verdad y se contesta en el estado. Sin concesión no
// hay nada que pueda sonar.
func TestPipeModeAnswersTheMailbox(t *testing.T) {
	grant(t, &fakeRights{answered: true})
	w := startWorker(t, self(t), own)
	w.confirmed()
	native := filepath.Join(os.Getenv("VANTARE_NATIVE_DATA_ROOT"), "Vantare", "native")
	eventually(t, "sin estado", func() bool {
		_, err := os.Stat(filepath.Join(native, "engineer-status.json"))
		return err == nil
	})
	request := filepath.Join(native, "engineer-request.json")
	if err := os.WriteFile(request, []byte(`{"id":"prueba-1","intent":"fuel.low_1l"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	eventually(t, "sin contestar", func() bool {
		data, _ := os.ReadFile(filepath.Join(native, "engineer-status.json"))
		return strings.Contains(string(data), `"id": "prueba-1"`) && strings.Contains(string(data), `"result": "no_access"`)
	})
	if _, err := os.Stat(request); !os.IsNotExist(err) {
		t.Fatal("la petición sigue en el buzón", err)
	}
}
