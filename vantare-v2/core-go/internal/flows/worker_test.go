// El escritor contra un proceso real: el propio ejecutable de las pruebas hace
// de vantare-storage (mismo protocolo y misma regla de duplicados).

package flows

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

const fakeEnv = "VANTARE_FAKE_STORAGE"

func TestMain(m *testing.M) {
	if mode := os.Getenv(fakeEnv); mode != "" {
		os.Exit(fakeStorageProcess(mode))
	}
	os.Exit(m.Run())
}

// fakeStorageProcess guarda en la «base» un índice de bloque por línea.
func fakeStorageProcess(mode string) int {
	database, flag := os.Args[1], os.Args[len(os.Args)-1]
	if mode == "hang" {
		time.Sleep(time.Minute)
		return 0
	}
	if flag == "--create" {
		if strings.HasPrefix(mode, "collide") && strings.HasSuffix(database, "taken.duckdb") {
			return 3
		}
		f, err := os.OpenFile(database, os.O_CREATE|os.O_EXCL, 0o666)
		if err != nil {
			return 3
		}
		f.Close()
	}
	stored, _ := os.ReadFile(database)
	var indexes []uint64
	for _, s := range strings.Fields(string(stored)) {
		n, _ := strconv.ParseUint(s, 10, 64)
		indexes = append(indexes, n)
	}
	watermark := func() uint64 {
		if len(indexes) == 0 {
			return 0
		}
		return indexes[len(indexes)-1]
	}
	out := bufio.NewWriter(os.Stdout)
	reply := func(format string, args ...any) { fmt.Fprintf(out, format+"\n", args...); out.Flush() }
	reply(`["ready",%d,false,0]`, watermark())
	in := bufio.NewScanner(os.Stdin)
	in.Buffer(nil, 1<<20)
	appended := 0
	for in.Scan() {
		var command []json.RawMessage
		if json.Unmarshal(in.Bytes(), &command) != nil {
			return 1
		}
		switch string(command[0]) {
		case `"append"`:
			// Se cuelga, vivo, en el tercer bloque: solo el primer proceso.
			if mode == "hang-on-3" && appended == 2 && flag == "--create" {
				time.Sleep(time.Minute)
			}
			var chunk []json.RawMessage
			json.Unmarshal(command[1], &chunk)
			index, _ := strconv.ParseUint(string(chunk[1]), 10, 64)
			if index > watermark() {
				indexes = append(indexes, index)
				f, _ := os.OpenFile(database, os.O_APPEND|os.O_WRONLY, 0)
				fmt.Fprintln(f, index)
				f.Close()
			}
			// Cae tras guardar y antes de confirmar, una sola vez.
			if appended++; mode == "die-after-3" && appended == 3 && flag == "--create" {
				return 1
			}
			reply(`["ack",%d]`, watermark())
		case `"finish"`:
			if mode == "slow-exit" {
				reply(`["finished",%d,true,%s]`, watermark(), command[1])
				time.Sleep(time.Minute)
				return 0
			}
			reply(`["finished",%d,true,%s]`, watermark(), command[1])
		case `"stop"`:
			return 0
		default:
			return 1
		}
	}
	return 0
}

func startFake(t *testing.T, mode, name string, capacity int) (*producer, *SeriesWorker) {
	t.Helper()
	t.Setenv(fakeEnv, mode)
	p := &producer{feed: newFeed(t, 1, capacity)}
	w, err := StartSeriesWorker(os.Args[0], filepath.Join(t.TempDir(), name), p.queue, p.series.Losses())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(w.Abort)
	return p, w
}

func stored(t *testing.T, w *SeriesWorker) []string {
	t.Helper()
	b, err := os.ReadFile(w.Database())
	if err != nil {
		t.Fatal(err)
	}
	return strings.Fields(string(b))
}

func waitFor(t *testing.T, condition func() bool) {
	t.Helper()
	for deadline := time.Now().Add(30 * time.Second); !condition(); {
		if time.Now().After(deadline) {
			t.Fatal("transición no observada")
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func oneToN(n int) (out []string) {
	for i := 1; i <= n; i++ {
		out = append(out, strconv.Itoa(i))
	}
	return out
}

func TestARealProcessKilledMidStreamLosesAndDuplicatesNothing(t *testing.T) {
	for _, mode := range []string{"healthy", "die-after-3"} {
		t.Run(mode, func(t *testing.T) {
			p, w := startFake(t, mode, "series-1-1.duckdb", 64)
			p.emit(10)
			waitFor(t, func() bool { return w.Watermark() == 10 })
			status, _ := p.series.Status()
			var confirmed SeriesStorageState
			closed := w.Close(status.Attempted, ProductCloseLimits, func(s SeriesStorageState) { confirmed = s })
			if closed.Closed.Kind != CloseClean || confirmed != (SeriesStorageState{10, true, 10}) || closed.Watermark != 10 {
				t.Fatal(closed.Closed, confirmed)
			}
			if !slices.Equal(stored(t, w), oneToN(10)) {
				t.Fatal(stored(t, w))
			}
			relaunched := uint64(0)
			if mode == "die-after-3" {
				relaunched = 1
			}
			if w.Relaunches() != relaunched || w.Down() || w.Failed() || w.Interrupted() != (relaunched == 1) {
				t.Fatal(w.Relaunches(), w.Down(), w.Failed())
			}
		})
	}
}

func TestIdleStorageIsRelaunched(t *testing.T) {
	p, w := startFake(t, "healthy", "series-1-1.duckdb", 8)
	p.emit(2)
	waitFor(t, func() bool { return w.Watermark() == 2 })
	w.current().cmd.Process.Kill()
	waitFor(t, func() bool { return w.Relaunches() == 1 })
	p.emit(1)
	closed := w.Close(3, ProductCloseLimits, func(SeriesStorageState) {})
	if closed.Closed.Kind != CloseClean || !slices.Equal(stored(t, w), oneToN(3)) {
		t.Fatal(closed.Closed, stored(t, w))
	}
}

func TestANameAlreadyTakenIsRetriedWithANewOne(t *testing.T) {
	p, w := startFake(t, "collide", "taken.duckdb", 8)
	p.emit(2)
	closed := w.Close(2, ProductCloseLimits, func(SeriesStorageState) {})
	if closed.Closed.Kind != CloseClean || filepath.Base(w.Database()) == "taken.duckdb" ||
		!strings.HasPrefix(filepath.Base(w.Database()), "series-") || !slices.Equal(stored(t, w), oneToN(2)) {
		t.Fatal(closed.Closed, w.Database())
	}
}

func TestAStorageThatNeverExitsIsKilledWithTheDataConfirmed(t *testing.T) {
	p, w := startFake(t, "slow-exit", "series-1-1.duckdb", 8)
	p.emit(2)
	waitFor(t, func() bool { return w.Watermark() == 2 })
	closed := w.Close(2, FixedCloseLimits(2*time.Second), func(SeriesStorageState) {})
	if closed.Closed.Kind != CloseConfirmedUnclosed || !closed.Closed.State.Finished || w.current().running() {
		t.Fatal(closed.Closed)
	}
}

func TestAbortReapsAChildThatNeverAnswers(t *testing.T) {
	p, w := startFake(t, "hang", "series-1-1.duckdb", 4)
	var lap uint32
	for i := range 2000 {
		w.TrySessionEvent(SessionEvent{Tag: SessionLap, Epoch: 1, Session: 1, Car: 7, Lap: lap})
		p.photo(i, 0)
		lap++
	}
	// La cola de sesión llena no bloquea y cuenta cada descarte.
	if w.SessionEventsDropped() != 2000-sessionQueue {
		t.Fatal(w.SessionEventsDropped())
	}
	done := make(chan struct{})
	go func() { w.Abort(); w.Abort(); close(done) }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("Abort se quedó esperando con el hijo vivo")
	}
	if w.current().running() || !w.Failed() {
		t.Fatal("hijo vivo")
	}
	// Sin goroutine, el productor ve el receptor desconectado.
	p.emit(40)
	if status, _ := p.series.Status(); !status.Disconnected {
		t.Fatal(status)
	}
}

func TestOnlyANewDatabaseWithNothingConfirmedAndAFreeNameIsCreatedAgain(t *testing.T) {
	existing := filepath.Join(t.TempDir(), "existe")
	os.WriteFile(existing, nil, 0o666)
	absent := existing + ".no"
	for _, c := range []struct {
		confirmed uint64
		database  string
		want      string
	}{
		{0, absent, "--create"},
		{0, existing, "--resume"},
		{1, absent, "--resume"},
		{1, existing, "--resume"},
		{0, "grabacion\x00.duckdb", "--resume"}, // no poder consultarlo no demuestra que esté libre (#3021)
	} {
		if got := relaunchMode(c.confirmed, c.database); got != c.want {
			t.Error(c.confirmed, c.database, got)
		}
	}
}

// Un storage colgado a media grabación se releva sin perder nada: el bloque en
// vuelo se reenvía y los siguientes esperan en la cola.
func TestAStorageHungMidStreamIsReplacedWithoutLoss(t *testing.T) {
	silence := storageSilence
	storageSilence = 2 * time.Second
	t.Cleanup(func() { storageSilence = silence })
	p, w := startFake(t, "hang-on-3", "series-1-1.duckdb", 32)
	p.emit(10)
	waitFor(t, func() bool { return w.Watermark() == 10 })
	status, _ := p.series.Status()
	closed := w.Close(status.Attempted, ProductCloseLimits, func(SeriesStorageState) {})
	if closed.Closed.Kind != CloseClean || w.Relaunches() != 1 || status.Dropped != 0 || !slices.Equal(stored(t, w), oneToN(10)) {
		t.Fatal(closed.Closed, w.Relaunches(), status, stored(t, w))
	}
}

// Lo que no cabe mientras storage calla queda contado.
func TestLossesDuringAHangAreCounted(t *testing.T) {
	silence := storageSilence
	storageSilence = 2 * time.Second
	t.Cleanup(func() { storageSilence = silence })
	p, w := startFake(t, "hang-on-3", "series-1-1.duckdb", 4)
	p.emit(3)
	waitFor(t, func() bool { return w.Watermark() == 2 })
	p.emit(20)
	status, _ := p.series.Status()
	if status.Dropped == 0 || p.series.Losses().count() != status.Dropped {
		t.Fatal(status)
	}
}

// Volver de suspensión no vence el plazo de golpe: el salto cuenta como un tramo.
func TestAClockJumpCountsAsOneSliceOfSilence(t *testing.T) {
	start := time.Unix(1_000, 0)
	quiet := silence{limit: 15 * time.Second, last: start}
	now := start.Add(time.Hour)
	if quiet.advance(now) == 0 || quiet.waited != silenceSlice {
		t.Fatal(quiet.waited)
	}
	ticks := 1
	for ; quiet.advance(now.Add(silenceSlice)) != 0; ticks++ {
		now = now.Add(silenceSlice)
	}
	if ticks != 14 {
		t.Fatal(ticks)
	}
}
