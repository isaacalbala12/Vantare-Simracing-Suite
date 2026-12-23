package lmu

import (
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"vantare/core/internal/adapter"
	"vantare/core/internal/domain"
)

// El proceso de LMU se comprueba antes y después de copiar.
func TestTheGameMustBeAliveBeforeAndAfterCopying(t *testing.T) {
	view, destination, scratch := make([]byte, objectOutSize), make([]byte, objectOutSize), make([]byte, objectOutSize)
	view[0] = 1
	for dies := range 3 {
		calls := 0
		destination[0] = 0
		err := readAlive(func() error {
			if calls++; calls > dies {
				return adapter.ErrDisconnected
			}
			return nil
		}, destination, scratch, view)
		if ok := dies == 2; ok != (err == nil) || (dies == 0) != (destination[0] == 0) {
			t.Errorf("muere tras %d comprobaciones: %v, copiado %d", dies, err, destination[0])
		}
	}
}

func TestMain(m *testing.M) {
	if os.Getenv("VANTARE_FAKE_GAME") != "" {
		_, _ = io.Copy(io.Discard, os.Stdin)
		return
	}
	os.Exit(m.Run())
}

// Con dos procesos LMU no se elige ninguno.
func TestTwoGamesAreNotReadAsOne(t *testing.T) {
	if _, err := findLMU(); !errors.Is(err, adapter.ErrDisconnected) {
		t.Skipf("hay un LMU de verdad en marcha: %v", err)
	}
	self, err := os.ReadFile(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	game := filepath.Join(t.TempDir(), "Le Mans Ultimate.exe")
	if err := os.WriteFile(game, self, 0o700); err != nil {
		t.Fatal(err)
	}
	start := func() {
		child := exec.Command(game)
		child.Env = append(os.Environ(), "VANTARE_FAKE_GAME=1")
		input, err := child.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := child.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = input.Close(); _ = child.Wait() })
	}
	start()
	if pid, err := findLMU(); err != nil || pid == 0 {
		t.Fatalf("uno: %d, %v", pid, err)
	}
	start()
	if _, err := findLMU(); !errors.Is(err, errSeveralProcesses) {
		t.Fatalf("dos: %v", err)
	}
}

func TestCloseReleasesTheMappedView(t *testing.T) {
	name := fmt.Sprintf("Local\\Vantare-Soltar-%d", os.Getpid())
	wide, err := windows.UTF16PtrFromString(name)
	if err != nil {
		t.Fatal(err)
	}
	producer, err := windows.CreateFileMapping(windows.InvalidHandle, nil, windows.PAGE_READWRITE, 0, objectOutSize, wide)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(producer)
	var source runningSource
	if err := source.mapReadOnly(name); err != nil {
		t.Fatal(err)
	}
	address := source.address
	if err := source.Close(); err != nil {
		t.Fatal(err)
	}
	var info windows.MemoryBasicInformation
	if err := windows.VirtualQuery(address, &info, unsafe.Sizeof(info)); err != nil || info.State != 0x10000 /* MEM_FREE */ {
		t.Fatalf("la vista sigue mapeada: estado %#x, %v", info.State, err)
	}
}

// Edad del dato (2 s), plazo de la petición (750 ms), ritmo (250 ms) y espera
// doblada hasta 2 s.
func TestRestAgeDeadlineAndPacing(t *testing.T) {
	for _, c := range []struct {
		now  time.Duration
		want bool
	}{{time.Second - 1, false}, {time.Second, true}, {3 * time.Second, true}, {3*time.Second + 1, false}} {
		if current(time.Second, c.now) != c.want {
			t.Errorf("dato de 1 s visto en %v: %v", c.now, !c.want)
		}
	}
	if got := newRESTClient(1).client.Timeout; got != 750*time.Millisecond || restInterval != 250*time.Millisecond {
		t.Errorf("plazo %v, ritmo %v", got, restInterval)
	}
	wait := restInterval
	for _, want := range []time.Duration{500 * time.Millisecond, time.Second, 2 * time.Second, 2 * time.Second} {
		if wait = nextWait(wait, restInterval, false); wait != want {
			t.Errorf("espera %v, esperada %v", wait, want)
		}
	}
	if got := nextWait(wait, restInterval, true); got != restInterval {
		t.Errorf("con respuesta: %v", got)
	}
}

// Una ronda REST nueva se publica aunque el juego no haya cambiado la memoria.
func TestANewRestRoundRepublishesAnUnchangedFrame(t *testing.T) {
	l := newLive(func() (frameSource, string, error) { return &scriptedSource{frame: real44(t)}, build13, nil })
	defer l.Close()
	rounds := make(chan report, 1)
	l.poller = &poller{latest: rounds, stop: func() {}, done: make(chan struct{})}
	close(l.poller.done)
	poll := func(at int) bool {
		t.Helper()
		_, ok, err := l.Poll(ms(at))
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}
	same(t, "primera", poll(0), true)
	same(t, "quieta", poll(20), false)
	rounds <- report{standings: map[int32]carNumber{}, standingsStarted: time.Now()}
	same(t, "ronda nueva", poll(40), true)
	rounds <- report{standingsStarted: time.Now(), sessionStarted: time.Now()}
	same(t, "ronda sin datos", poll(60), false)
}

// El desfase del scoring se corrige hasta 0,5 s y solo desde 1 m/s.
func TestScoringLagLimits(t *testing.T) {
	for _, c := range []struct {
		lag, speed float64
		applies    bool
	}{{0.499, 20, true}, {0.501, 20, false}, {-0.499, 20, true}, {-0.501, 20, false}, {0.2, 1.01, true}, {0.2, 0.99, false}} {
		b := real44(t)
		telemetry := b[playerTelemetry:]
		rival := readPose(b[scoringBase:], 264, 336).value
		own := readPose(b[scoringBase+43*scoringStride:], 264, 336).value
		v := worldVelocity(telemetry, 184, 232).value
		scale := c.speed / math.Hypot(v[0], v[1])
		local := readVector(telemetry, 184).value
		for i := range local {
			put64(telemetry, 184+8*i, local[i]*scale)
		}
		v = worldVelocity(telemetry, 184, 232).value
		put64(telemetry, 160, own.XM+v[0]*c.lag)
		put64(telemetry, 176, own.YM+v[1]*c.lag)
		got := admitted(t, b, build13).vehicles[0].pose.value
		if moved := got != rival; moved != c.applies {
			t.Errorf("desfase %v a %v m/s: corregido %v", c.lag, c.speed, moved)
		}
	}
}

// En carrera, el reloj del día da la vuelta sin abrir sesión; cualquier otro
// retroceso sí.
func TestOnlyTheDayWrapKeepsTheSession(t *testing.T) {
	for _, c := range []struct {
		before, after float64
		session       domain.SessionID
	}{{86400, 59, 1}, {86399, 10, 2}, {90000, 60, 2}, {90000, 59.9, 1}} {
		var tr translator
		see(t, &tr, lapped(withTime(t, c.before)), build13, 0)
		got := see(t, &tr, lapped(withTime(t, c.after)), build13, ms(20)).State.Session.ID
		if got != c.session {
			t.Errorf("de %v a %v: sesión %d", c.before, c.after, got)
		}
	}
}

func TestLapLimitHasACeiling(t *testing.T) {
	for laps, want := range map[int32]optional[uint32]{1: when(uint32(1), true), 10000: when(uint32(10000), true), 10001: {}} {
		b := real44(t)
		put32(b, 1716, laps)
		same(t, fmt.Sprint(laps), admitted(t, b, build13).maxLaps, want)
	}
}

// La pausa vale mientras el REST la confirma: al vencer la confirmación se
// publica rancia aunque la memoria no cambie.
func TestAPauseThatStopsBeingConfirmedGoesStale(t *testing.T) {
	l := newLive(func() (frameSource, string, error) { return &scriptedSource{frame: real44(t)}, build13, nil })
	defer l.Close()
	poll := func(at int) (domain.SourceState, bool) {
		t.Helper()
		o, ok, err := l.Poll(ms(at))
		if err != nil {
			t.Fatal(err)
		}
		return o.State.SourceState, ok
	}
	poll(0)
	session(t, &l.t, `{"session":"PRACTICE1"}`, ms(500))
	state, _ := poll(500)
	same(t, "pausa", state, domain.SourceStatePaused)
	if _, ok := poll(900); ok {
		t.Error("pausa confirmada: nada que publicar")
	}
	state, ok := poll(1000)
	same(t, "sin confirmar", ok, true)
	same(t, "rancia", state, domain.SourceStateStale)
}

// Sin reloj no cuenta el avance anterior: la recuperación vuelve a exigir dos.
func TestRecoveryStartsOverAfterAFrameWithoutClock(t *testing.T) {
	var g gate
	at := func(now int, source float64) bool {
		clock := optional[time.Duration]{}
		if source != 0 {
			clock = when(time.Duration(source*float64(time.Second)), true)
		}
		return g.observe(ms(now), clock)
	}
	at(0, 1)
	same(t, "quieta", at(600, 1), true)
	same(t, "primer avance", at(620, 2), true)
	same(t, "sin reloj", at(640, 0), true)
	same(t, "primer avance otra vez", at(660, 3), true)
	same(t, "segundo", at(680, 4), false)
}
