// El relevo de una grabación por sesión, por el camino que sigue el bucle:
// la foto va a las series y después a Check.

package runtimeservice

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"vantare/core/internal/domain"
	"vantare/core/internal/flows"
	"vantare/core/internal/hubhost/analysis"
)

type game struct {
	t     *testing.T
	s     *Sessions
	seq   uint64
	at    time.Time
	worst time.Duration // la vuelta más lenta del bucle
	sim   string
}

func newGame(t *testing.T, dir string, helper func() (string, error)) *game {
	g := &game{t: t, at: time.Now()}
	g.s = StartSessions(dir, millis(time.Now()), helper, true)
	g.s.now = func() time.Time { return g.at }
	return g
}

func (g *game) turn(snapshot *domain.Snapshot) {
	start := time.Now()
	if snapshot == nil {
		g.s.CheckStorage()
	} else {
		if snapshot.State.SourceState != domain.SourceStatePaused {
			g.s.Observe(snapshot)
		}
		g.s.Check(snapshot)
	}
	g.worst = max(g.worst, time.Since(start))
}

// drive da n fotos en pista de la sesión id: una vuelta cada 100.
func (g *game) drive(id uint64, n int) { g.driveAs(id, n, domain.SourceStateLive) }

func (g *game) driveAs(id uint64, n int, source domain.SourceState) {
	for i := range n {
		g.seq++
		snapshot := photo(g.seq)
		snapshot.State.SourceState = source
		snapshot.Origin.Source.Simulator = g.sim
		snapshot.State.Session = domain.Session{ID: domain.SessionID(id), TrackName: domain.Reliable("Spa"),
			Kind: domain.Reliable(domain.SessionKind{Tag: domain.SessionKindRace}), ElapsedS: domain.Reliable(float64(i) / 10)}
		car := &snapshot.State.Cars[0]
		car.Laps = domain.Reliable(uint32(i / 100))
		car.LapDistanceM = domain.Reliable(float64(i%100) * 10)
		car.LapElapsedS = domain.Reliable(float64(i%100) / 10)
		if i >= 100 {
			car.LastLapS = domain.Reliable(90 + float64(i/100))
			car.BestLapS = domain.Reliable(91.0)
		}
		g.turn(snapshot)
	}
}

// menu es salir de la sesión durante d: sin coches.
func (g *game) menu(d time.Duration) {
	g.seq++
	g.turn(&domain.Snapshot{Epoch: 17, Sequence: g.seq})
	g.at = g.at.Add(d)
	g.turn(nil)
}

func (g *game) until(what func() bool) {
	g.t.Helper()
	waitFor(g.t, func() bool { g.turn(nil); return what() })
}

// leave sale de la sesión y espera a que la toma se releve y quede cerrada.
func (g *game) leave() {
	g.t.Helper()
	take := g.s.current
	g.until(func() bool { return take.worker == nil || take.worker.Watermark() > 0 || take.failed })
	g.menu(sessionGone + time.Second)
	if g.s.current == take {
		g.t.Fatal("no se relevó")
	}
	g.until(func() bool { return len(g.s.closing) == 0 })
}

func recordings(t *testing.T, dir string) []string {
	t.Helper()
	found, err := filepath.Glob(filepath.Join(dir, "series-*.duckdb"))
	if err != nil {
		t.Fatal(err)
	}
	return found // el nombre empieza por la fecha: ya salen en orden
}

func realHelper(t *testing.T) func() (string, error) {
	executable := os.Getenv("VANTARE_STORAGE_TEST_EXE")
	if executable == "" {
		t.Skip("configurar VANTARE_STORAGE_TEST_EXE")
	}
	return func() (string, error) { return executable, nil }
}

func fake(t *testing.T) func() (string, error) {
	t.Setenv(fakeEnv, "1")
	return self
}

// content abre la base como lo hace el Hub.
func content(t *testing.T, helper func() (string, error), path string) (samples, laps int, lost uint64, finished bool) {
	t.Helper()
	executable, _ := helper()
	deadline := time.Now().Add(30 * time.Second)
	reader, err := analysis.Open(context.Background(), executable, path, deadline)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	summary, err := reader.Summaries(deadline)
	if err != nil {
		t.Fatal(err)
	}
	for _, lap := range summary.Laps {
		samples += int(lap.Samples)
	}
	return samples, len(summary.Laps), summary.Lost + summary.LostTail(), summary.Finished
}

// Dos sesiones seguidas son dos archivos con todo; la primera se lee mientras
// se escribe la segunda, que empieza sin esperar al ayudante.
func TestEverySessionIsItsOwnReadableRecordingWithoutLosingABlock(t *testing.T) {
	helper := realHelper(t)
	dir := t.TempDir()
	slow := func() (string, error) { time.Sleep(300 * time.Millisecond); return helper() }
	g := newGame(t, dir, slow)
	g.drive(1, 450)
	take := g.s.current
	g.until(func() bool { return take.worker.Watermark() > 0 })
	g.menu(sessionGone + time.Second)
	// Sin esperar nada: la anterior aún se cierra y la nueva no tiene archivo.
	g.drive(2, 350)
	next := g.s.current
	g.until(func() bool { return len(g.s.closing) == 0 && next.worker != nil && next.worker.Watermark() > 0 })
	files := recordings(t, dir)
	if len(files) != 2 {
		t.Fatal(files)
	}
	if samples, laps, lost, finished := content(t, helper, files[0]); samples != 450 || laps != 5 || lost != 0 || !finished {
		t.Fatal("primera:", samples, laps, lost, finished)
	}
	if m := onDisk(t, dir); m["state"] != "recording" || m["file"] != filepath.Base(files[1]) {
		t.Fatal(m)
	}
	g.s.Finish()
	if samples, laps, lost, finished := content(t, helper, files[1]); samples != 350 || laps != 4 || lost != 0 || !finished {
		t.Fatal("segunda:", samples, laps, lost, finished)
	}
	if m := onDisk(t, dir); m["state"] != "stopped" || m["file"] != filepath.Base(files[1]) || m["cause"] != nil {
		t.Fatal(m)
	}
}

// Garaje, pausa, pausa sin REST (caducada), un menú corto y el paso de práctica
// a carrera sin salir: un solo archivo.
func TestGaragePauseAndSessionChangesStayInOneRecording(t *testing.T) {
	dir := t.TempDir()
	g := newGame(t, dir, fake(t))
	take := g.s.current
	g.drive(1, 200)
	g.until(func() bool { return take.worker.Watermark() > 0 })
	for _, source := range []domain.SourceState{domain.SourceStateLive, domain.SourceStatePaused, domain.SourceStateStale} {
		g.driveAs(1, 3, source)
		g.at = g.at.Add(time.Minute)
		g.driveAs(1, 3, source)
	}
	g.menu(sessionGone - time.Second)
	g.drive(2, 100)
	// El menú de LMU entre clasificación y carrera, en un PC lento.
	g.menu(20 * time.Second)
	g.drive(3, 100)
	if g.s.current != take || len(recordings(t, dir)) != 1 {
		t.Fatal("se partió", recordings(t, dir))
	}
	g.s.Finish()
}

func TestInAndOutEveryFiveSecondsMakesNoNewFiles(t *testing.T) {
	dir := t.TempDir()
	g := newGame(t, dir, fake(t))
	for range 100 {
		g.drive(1, 70)
		g.menu(5 * time.Second)
		g.turn(nil)
	}
	take := g.s.current
	g.until(func() bool { return take.worker.Watermark() > 0 })
	if files := recordings(t, dir); len(files) != 1 {
		t.Fatal(len(files))
	}
	g.s.Finish()
}

// El juego cerrado deja los coches en la foto: cuenta el aviso del adaptador.
func TestClosingTheGameEndsTheRecording(t *testing.T) {
	dir := t.TempDir()
	g := newGame(t, dir, fake(t))
	g.drive(1, 200)
	take := g.s.current
	g.until(func() bool { return take.worker.Watermark() > 0 })
	g.s.SetDisconnected(true)
	g.driveAs(1, 1, domain.SourceStateStale)
	g.at = g.at.Add(sessionGone)
	g.turn(nil)
	if g.s.current == take {
		t.Fatal("no se relevó")
	}
	g.until(func() bool { return len(g.s.closing) == 0 })
	if m := onDisk(t, dir); m["state"] != "stopped" || m["cause"] != nil {
		t.Fatal(m)
	}
	// Una foto del mundo anterior, aún sin juego, no abre nada.
	g.driveAs(1, 1, domain.SourceStateStale)
	if g.s.current.requested || len(recordings(t, dir)) != 1 {
		t.Fatal(recordings(t, dir))
	}
	g.s.SetDisconnected(false)
	g.drive(2, 200)
	next := g.s.current
	g.until(func() bool { return next.worker != nil && next.worker.Watermark() > 0 })
	if len(recordings(t, dir)) != 2 {
		t.Fatal(recordings(t, dir))
	}
	g.s.Finish()
}

// Cambiar de juego no espera a sessionGone: una toma por juego, y cada una
// queda cerrada. La segunda vez la toma aún se está abriendo.
func TestChangingGameStartsAnotherRecordingAtOnce(t *testing.T) {
	dir := t.TempDir()
	helper := fake(t)
	release := make(chan struct{})
	var opened atomic.Int32
	g := newGame(t, dir, func() (string, error) {
		if opened.Add(1) == 2 {
			<-release // la de ACC tarda en abrirse
		}
		return helper()
	})
	g.sim = "lmu"
	g.drive(1, 200)
	first := g.s.current
	g.until(func() bool { return first.worker != nil && first.worker.Watermark() > 0 })
	g.sim = "acc"
	g.drive(2, 100)
	second := g.s.current
	if second == first {
		t.Fatal("ACC se grabó en la toma de LMU")
	}
	g.until(func() bool { return opened.Load() == 2 }) // ya esperando dentro
	g.sim = "lmu"
	g.drive(3, 100)
	third := g.s.current
	if third == second {
		t.Fatal("LMU se grabó en la toma de ACC")
	}
	close(release)
	// El ayudante crea el archivo después de arrancar: que haya worker no basta.
	g.until(func() bool { return len(g.s.closing) == 0 && third.worker != nil && len(recordings(t, dir)) >= 3 })
	if files := recordings(t, dir); len(files) != 3 {
		t.Fatal(files)
	}
	// Cada grabación dice su juego, también la de ACC, que se abrió tarde.
	for i, want := range []string{"lmu", "acc", "lmu"} {
		file := recordings(t, dir)[i]
		g.until(func() bool { return flows.ReadRecordingGame(file) == want })
	}
	if second.opening || second.failed {
		t.Fatal("la toma que se estaba abriendo quedó colgada")
	}
	g.s.Finish()
	if m := onDisk(t, dir); m["state"] != "stopped" || m["cause"] != nil {
		t.Fatal(m)
	}
}

func TestAnEmptyRecordingIsNeverRelayed(t *testing.T) {
	dir := t.TempDir()
	g := newGame(t, dir, fake(t))
	take := g.s.current
	for range 10 {
		g.menu(time.Hour)
	}
	if g.s.current != take || len(recordings(t, dir)) > 1 {
		t.Fatal("relevó una vacía", recordings(t, dir))
	}
	g.s.Finish()
}

// Cerrar tarda, abrir tarda y el disco del estado también: el bucle no espera a
// ninguno y la sesión nueva graba.
func TestTheLoopNeverWaitsForTheDisk(t *testing.T) {
	t.Setenv(fakeDelayEnv, "3000")
	helper := fake(t)
	slow := func() (string, error) { time.Sleep(time.Second); return helper() }
	dir := t.TempDir()
	g := newGame(t, dir, slow)
	real := syncFile
	syncFile = func(f *os.File) error { time.Sleep(700 * time.Millisecond); return real(f) }
	defer func() { syncFile = real }()
	g.drive(1, 200)
	take := g.s.current
	g.until(func() bool { return take.worker.Watermark() > 0 })
	g.worst = 0
	g.menu(sessionGone + time.Second)
	for range 20 {
		g.drive(2, 100)
		time.Sleep(10 * time.Millisecond)
	}
	next := g.s.current
	g.until(func() bool { return next.worker != nil && next.worker.Watermark() > 0 })
	pending := len(g.s.closing)
	g.until(func() bool { return len(g.s.closing) == 0 })
	t.Logf("peor vuelta del bucle: %v", g.worst)
	if g.worst > 100*time.Millisecond {
		t.Fatal("el bucle esperó", g.worst)
	}
	if pending != 1 {
		t.Fatal("la anterior ya había terminado: no se ha probado nada")
	}
	g.s.Finish()
}

// La anterior acaba de cerrarse con la nueva ya escribiendo: el estado sigue
// hablando de la nueva.
func TestTheStatusStaysWithTheNewRecordingWhenTheOldOneEnds(t *testing.T) {
	t.Setenv(fakeDelayEnv, "1500")
	dir := t.TempDir()
	g := newGame(t, dir, fake(t))
	g.drive(1, 200)
	take := g.s.current
	g.until(func() bool { return take.worker.Watermark() > 0 })
	os.Unsetenv(fakeDelayEnv)
	g.menu(sessionGone + time.Second)
	g.drive(2, 200)
	next := g.s.current
	g.until(func() bool { return next.worker != nil && next.worker.Watermark() > 0 })
	if len(g.s.closing) != 1 {
		t.Fatal("la anterior ya había terminado: no se ha probado nada")
	}
	g.until(func() bool { return len(g.s.closing) == 0 })
	if m := onDisk(t, dir); m["state"] != "recording" || m["file"] != filepath.Base(next.worker.Database()) {
		t.Fatal(m)
	}
	g.s.Finish()
}

// Vantare arranca con el reloj adelantado y Windows lo atrasa: las grabaciones
// siguientes no pueden quedar fechadas antes del arranque, o el Hub daría por
// muerto a quien las escribe.
func TestEveryRecordingIsDatedAfterTheStartOfTheCore(t *testing.T) {
	ahead := millis(time.Now().Add(time.Hour))
	dir := t.TempDir()
	g := &game{t: t, at: time.Now()}
	g.s = StartSessions(dir, ahead, fake(t), true)
	g.s.now = func() time.Time { return g.at }
	g.drive(1, 200)
	g.leave()
	g.drive(2, 200)
	next := g.s.current
	g.until(func() bool { return next.worker != nil && next.worker.Watermark() > 0 })
	if next.epoch < ahead {
		t.Fatal("la segunda queda antes del arranque:", next.epoch, ahead)
	}
	g.s.Finish()
}

// Lo que llegó al ayudante falso: la base termina cerrada del todo.
func closedCleanly(t *testing.T, path string) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil || !strings.HasSuffix(strings.TrimSpace(string(b)), `["stop"]`) || !strings.Contains(string(b), `"append"`) {
		t.Fatal(path, "sin cerrar", err)
	}
}

func TestShuttingDownAtAnyPointOfTheRelayClosesBoth(t *testing.T) {
	for name, tc := range map[string]struct {
		after func(*game)
		files int
	}{
		"antes del plazo": {func(g *game) { g.menu(5 * time.Second) }, 1},
		"recién relevada": {func(g *game) { g.menu(sessionGone + time.Second) }, 1},
		"abriendo":        {func(g *game) { g.menu(sessionGone + time.Second); g.drive(2, 200) }, 2},
		"las dos en marcha": {func(g *game) {
			g.menu(sessionGone + time.Second)
			g.drive(2, 200)
			g.until(func() bool { return g.s.opening == nil })
		}, 2},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv(fakeDelayEnv, "1500")
			dir := t.TempDir()
			before := children()
			g := newGame(t, dir, fake(t))
			g.drive(1, 200)
			take := g.s.current
			g.until(func() bool { return take.worker.Watermark() > 0 })
			tc.after(g)
			start := time.Now()
			g.s.Finish()
			if took := time.Since(start); took > 8*time.Second {
				t.Fatal(took)
			}
			files := recordings(t, dir)
			if len(files) != tc.files {
				t.Fatal(files)
			}
			for _, path := range files {
				closedCleanly(t, path)
			}
			if m := onDisk(t, dir); m["state"] != "stopped" || m["file"] != filepath.Base(files[len(files)-1]) || m["cause"] != nil {
				t.Fatal(m)
			}
			if left := born(before); len(left) != 0 {
				t.Fatal("ayudantes vivos:", left)
			}
		})
	}
}

// Un ayudante que muere al cerrar no se lleva la grabación nueva, y el estado
// dice cómo acabó la anterior.
func TestTheHelperDyingDuringTheRelayOnlyHurtsTheOldRecording(t *testing.T) {
	t.Setenv(fakeDieEnv, "1")
	dir := t.TempDir()
	g := newGame(t, dir, fake(t))
	g.drive(1, 200)
	take := g.s.current
	g.until(func() bool { return take.worker.Watermark() > 0 })
	os.Unsetenv(fakeDieEnv)
	g.menu(sessionGone + time.Second)
	g.drive(2, 200)
	g.until(func() bool { return len(g.s.closing) == 0 && g.s.opening == nil })
	next := g.s.current
	g.until(func() bool { return next.worker.Watermark() > 0 })
	eventuallyPrevious(t, dir, "writerDown")
	m := onDisk(t, dir)
	if m["state"] != "recording" || next.failed || g.s.RecordingEvent() != nil {
		t.Fatal(m, g.s.RecordingEvent())
	}
	g.s.Finish()
	files := recordings(t, dir)
	closedCleanly(t, files[len(files)-1])
	if b, _ := os.ReadFile(files[0]); !strings.Contains(string(b), `"append"`) {
		t.Fatal("se dañó la anterior")
	}
}

func eventuallyPrevious(t *testing.T, dir, cause string) {
	t.Helper()
	waitFor(t, func() bool {
		b, err := os.ReadFile(filepath.Join(dir, statusFile))
		return err == nil && strings.Contains(string(b), `"cause":"`+cause+`"}`)
	})
}

// Sin ayudante o sin sitio al relevar: degrada solo esa sesión, la anterior
// sigue entera y la siguiente vuelve a intentarlo.
func TestAFailedRelayIsRetriedAtTheNextSession(t *testing.T) {
	full := errors.New("no queda espacio en el disco")
	broken := false
	helper := fake(t)
	dir := t.TempDir()
	g := newGame(t, dir, func() (string, error) {
		if broken {
			return "", full
		}
		return helper()
	})
	g.drive(1, 200)
	broken = true
	g.leave()
	first := recordings(t, dir)[0]
	g.drive(2, 200)
	g.until(func() bool { return g.s.opening == nil })
	if event := g.s.RecordingEvent(); event == nil || !g.s.current.failed {
		t.Fatal("no avisa", event)
	}
	if state, cause := said(t, dir); state != "degraded" || cause != "helper ausente" {
		t.Fatal(state, cause)
	}
	broken = false
	g.leave()
	g.drive(3, 200)
	g.until(func() bool { return g.s.opening == nil })
	if g.s.RecordingEvent() != nil || g.s.current.failed {
		t.Fatal("el aviso no empieza de cero")
	}
	g.s.Finish()
	files := recordings(t, dir)
	if len(files) != 2 || files[0] != first {
		t.Fatal(files)
	}
	closedCleanly(t, files[0])
	closedCleanly(t, files[1])
}

func TestARemovedFolderIsRecreatedByTheNextRecording(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "grabaciones")
	g := newGame(t, dir, fake(t))
	g.drive(1, 200)
	g.leave()
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	before := runtime.NumGoroutine()
	g.drive(2, 200)
	g.until(func() bool { return g.s.opening == nil })
	g.s.Finish()
	files := recordings(t, dir)
	if len(files) != 1 {
		t.Fatal(files)
	}
	closedCleanly(t, files[0])
	waitFor(t, func() bool { return runtime.NumGoroutine() <= before })
}

// La poda del relevo no toca la que se está cerrando aunque sea la que sobra.
func TestPruningKeepsTheRecordingBeingClosed(t *testing.T) {
	s := newScratch(t)
	closing := s.file("series-1-1.duckdb", 10, 1)
	other := s.file("series-2-1.duckdb", 10, 2)
	if _, err := prune(s.dir, time.Now(), 2, maxBytes, closing); err != nil {
		t.Fatal(err)
	}
	if !exists(closing) || exists(other) {
		t.Fatal("podó la que no era")
	}
}

// children son los procesos hijos vivos de esta prueba.
func children() map[uint32]string {
	out := map[uint32]string{}
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return out
	}
	defer windows.CloseHandle(snapshot)
	entry := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	for err = windows.Process32First(snapshot, &entry); err == nil; err = windows.Process32Next(snapshot, &entry) {
		name := windows.UTF16ToString(entry.ExeFile[:])
		if entry.ParentProcessID == uint32(os.Getpid()) && !strings.EqualFold(name, "conhost.exe") {
			out[entry.ProcessID] = name
		}
	}
	return out
}

// born son los hijos que no estaban en before.
func born(before map[uint32]string) []string {
	var out []string
	for pid, name := range children() {
		if _, known := before[pid]; !known {
			out = append(out, name)
		}
	}
	return out
}

func handles() uint32 {
	var count uint32
	windows.NewLazySystemDLL("kernel32.dll").NewProc("GetProcessHandleCount").
		Call(uintptr(windows.CurrentProcess()), uintptr(unsafe.Pointer(&count)))
	return count
}

func TestThirtySessionsLeaveNothingBehind(t *testing.T) {
	dir := t.TempDir()
	alive := children()
	g := newGame(t, dir, fake(t))
	session := func(id uint64) {
		g.drive(id, 200)
		g.until(func() bool { return g.s.opening == nil })
		g.leave()
	}
	session(1)
	session(2)
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	routines, open := runtime.NumGoroutine(), handles()
	for id := range uint64(28) {
		session(id + 3)
	}
	waitFor(t, func() bool { return len(born(alive)) == 0 && runtime.NumGoroutine() <= routines })
	runtime.GC()
	runtime.ReadMemStats(&after)
	t.Logf("goroutines %d->%d, handles %d->%d, montón %d->%d KiB", routines, runtime.NumGoroutine(), open, handles(),
		before.HeapAlloc>>10, after.HeapAlloc>>10)
	if len(recordings(t, dir)) != 30 || handles() > open+30 || after.HeapAlloc > before.HeapAlloc+4<<20 {
		t.Fatal("quedan cosas")
	}
	g.s.Finish()
}

// Conduciendo mientras el archivo tarda en abrirse no se pierde nada.
func TestASlowOpeningWhileDrivingLosesNothing(t *testing.T) {
	release := make(chan struct{})
	slow := false
	helper := fake(t)
	dir := t.TempDir()
	g := newGame(t, dir, func() (string, error) {
		if slow {
			<-release
		}
		return helper()
	})
	g.drive(1, 200)
	g.leave()
	slow = true
	// Unos 100 s de vuelta a 120 fotos por segundo.
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	g.drive(2, 12_000)
	runtime.GC()
	runtime.ReadMemStats(&after)
	status, _ := g.s.current.Series.Status()
	t.Logf("%d bloques esperando, %d KiB", status.Attempted, (after.HeapAlloc-before.HeapAlloc)>>10)
	close(release)
	if status.Dropped != 0 || status.Attempted < 150 {
		t.Fatal("huecos:", status.Dropped, status.Attempted)
	}
	next := g.s.current
	g.until(func() bool { return next.worker != nil && next.worker.Watermark() == status.Attempted })
	g.s.Finish()
}
