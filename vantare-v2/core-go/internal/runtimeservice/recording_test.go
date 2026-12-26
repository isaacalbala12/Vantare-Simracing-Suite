// El grabador contra un proceso de storage real: el propio ejecutable de las
// pruebas, con el protocolo de vantare-storage.

package runtimeservice

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"vantare/core/internal/domain"
	"vantare/core/internal/flows"
	"vantare/core/internal/ipc"
)

const (
	fakeEnv      = "VANTARE_FAKE_STORAGE"
	fakeDelayEnv = "VANTARE_FAKE_FINISH_MS"
	fakeDieEnv   = "VANTARE_FAKE_DIE_ON_FINISH"
)

func TestMain(m *testing.M) {
	if os.Getenv(fakeEnv) != "" {
		os.Exit(fakeStorageProcess())
	}
	os.Exit(m.Run())
}

// fakeStorageProcess anota en la «base» cada orden recibida.
func fakeStorageProcess() int {
	db, err := os.OpenFile(os.Args[1], os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o666)
	if err != nil {
		return 3
	}
	defer db.Close()
	say := func(format string, args ...any) { fmt.Printf(format+"\n", args...) }
	say(`["ready",0,false,0]`)
	in := bufio.NewScanner(os.Stdin)
	in.Buffer(nil, 1<<20)
	watermark := "0"
	for in.Scan() {
		var command []json.RawMessage
		if json.Unmarshal(in.Bytes(), &command) != nil {
			return 1
		}
		fmt.Fprintln(db, in.Text())
		var body struct{ Epoch, Session, Car, Lap uint64 }
		if len(command) > 1 {
			json.Unmarshal(command[1], &body)
		}
		switch string(command[0]) {
		case `"append"`:
			var chunk []json.RawMessage
			json.Unmarshal(command[1], &chunk)
			watermark = string(chunk[1])
			say(`["ack",%s]`, watermark)
		case `"session-open"`:
			say(`["ack-session","open",%d,%d]`, body.Epoch, body.Session)
		case `"session-close"`:
			say(`["ack-session","close",%d,%d]`, body.Epoch, body.Session)
		case `"lap"`:
			say(`["ack-lap",%d,%d,%d,%d]`, body.Epoch, body.Session, body.Car, body.Lap)
		case `"finish"`:
			// Para el relevo: un cierre lento y un ayudante que muere en él.
			if ms, _ := strconv.Atoi(os.Getenv(fakeDelayEnv)); ms > 0 {
				time.Sleep(time.Duration(ms) * time.Millisecond)
			}
			if os.Getenv(fakeDieEnv) != "" {
				return 1
			}
			say(`["finished",%s,true,%s]`, watermark, command[1])
		case `"stop"`:
			return 0
		}
	}
	return 0
}

func self() (string, error) { return os.Args[0], nil }

func photo(sequence uint64) *domain.Snapshot {
	return &domain.Snapshot{Epoch: 17, Sequence: sequence, State: domain.State{
		SourceState: domain.SourceStateLive,
		Cars: []domain.Car{{ID: 7, Laps: domain.Reliable[uint32](0),
			LapDistanceM: domain.Reliable(float64(sequence)), LapElapsedS: domain.Reliable(float64(sequence))}},
		Player: &domain.Player{Car: 7},
	}}
}

func (r *SeriesRecording) acquire(from, to uint64) {
	for sequence := from; sequence <= to; sequence++ {
		snapshot := photo(sequence)
		r.Series.Observe(snapshot)
		r.Check(snapshot)
	}
}

func said(t *testing.T, dir string) (string, string) {
	t.Helper()
	m := onDisk(t, dir)
	cause, _ := m["cause"].(string)
	return m["state"].(string), cause
}

// eventually espera a lo publicado por el hilo de estado; leer justo mientras
// sustituye el archivo puede fallar y se repite.
func eventually(t *testing.T, dir, state, cause string) {
	t.Helper()
	waitFor(t, func() bool {
		var m map[string]any
		b, err := os.ReadFile(filepath.Join(dir, statusFile))
		if err != nil || json.Unmarshal(b, &m) != nil {
			return false
		}
		got, _ := m["cause"].(string)
		return m["state"] == state && got == cause
	})
}

func waitFor(t *testing.T, condition func() bool) {
	t.Helper()
	for deadline := time.Now().Add(30 * time.Second); !condition(); time.Sleep(2 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("transición no observada")
		}
	}
}

func TestRecordingStartsAndFinishesThroughTheProductPath(t *testing.T) {
	t.Setenv(fakeEnv, "1")
	dir := t.TempDir()
	r := StartSeriesRecording(dir, 17, self)
	m := onDisk(t, dir)
	name, _ := m["file"].(string)
	if m["state"] != "recording" || !strings.HasPrefix(name, "series-17-") || r.RecordingEvent() != nil {
		t.Fatal(m)
	}
	r.acquire(1, 130)
	waitFor(t, func() bool { return r.worker.Watermark() == 2 })
	r.Finish()
	m = onDisk(t, dir)
	if m["state"] != "stopped" || m["cause"] != nil || m["durableWatermark"] != "3" || m["attempted"] != "3" || m["file"] != name {
		t.Fatal(m)
	}
	orders, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	var kinds []string
	for _, line := range strings.Split(strings.TrimSpace(string(orders)), "\n") {
		kinds = append(kinds, line[2:strings.Index(line[2:], `"`)+2])
	}
	got := strings.Join(kinds, " ")
	// Todo bloque y el cierre de la sesión llegan antes de finish.
	if strings.Count(got, "append") != 3 || !strings.HasPrefix(got, "session-open") ||
		!strings.Contains(got, "session-close") || !strings.HasSuffix(got, "finish stop") {
		t.Fatal(got)
	}
}

func TestAnExistingRecordingIsPreserved(t *testing.T) {
	t.Setenv(fakeEnv, "1")
	dir := t.TempDir()
	taken := filepath.Join(dir, fmt.Sprintf("series-5-%d.duckdb", os.Getpid()))
	os.WriteFile(taken+".wal", []byte("ajeno"), 0o666)
	r := StartSeriesRecording(dir, 5, self)
	if filepath.Base(r.worker.Database()) == filepath.Base(taken) {
		t.Fatal("reutiliza el nombre")
	}
	r.Finish()
	if b, _ := os.ReadFile(taken + ".wal"); string(b) != "ajeno" {
		t.Fatal("pisado")
	}
}

func TestStorageLostForGoodIsPublished(t *testing.T) {
	for _, saveABlock := range []bool{false, true} {
		t.Setenv(fakeEnv, "1")
		dir := t.TempDir()
		r := StartSeriesRecording(dir, 9, self)
		if saveABlock {
			r.acquire(1, 64)
			waitFor(t, func() bool { r.CheckStorage(); return r.stored })
		}
		r.worker.Abort() // sin posibilidad de recuperar
		r.CheckStorage()
		want := ipc.RecordingEventStateNotStarted
		if saveABlock {
			want = ipc.RecordingEventStateStopped
		}
		if event := r.RecordingEvent(); event == nil || *event != (ipc.RecordingEvent{StartedAtMs: 9, State: want}) {
			t.Fatal(event)
		}
		// Sin juego no hay fotos y el fallo se publica igual.
		eventually(t, dir, "degraded", writerDown)
		r.Finish()
		if state, cause := said(t, dir); state != "stopped" || cause != writerDown {
			t.Fatal(state, cause)
		}
		// La grabación siguiente recuerda esta parada, y solo ella.
		next := StartSeriesRecording(dir, 10, func() (string, error) { return "", os.ErrNotExist })
		previous, _ := onDisk(t, dir)["previous"].(map[string]any)
		if previous["cause"] != "writerDown" || previous["startedAtMs"] != 9.0 {
			t.Fatal(previous)
		}
		next.Finish()
	}
}

func TestRecordingNoticeDependsOnFailureStoredBlocksAndLosses(t *testing.T) {
	degraded, stopped, never := ipc.RecordingEventStateDegraded, ipc.RecordingEventStateStopped, ipc.RecordingEventStateNotStarted
	for _, c := range []struct {
		failed, stored, lost bool
		want                 ipc.RecordingEventState
	}{
		{false, false, false, ""}, {false, false, true, degraded}, {false, true, false, ""}, {false, true, true, degraded},
		{true, false, false, never}, {true, false, true, never}, {true, true, false, stopped}, {true, true, true, stopped},
	} {
		got := recordingNotice(9, c.failed, c.stored, c.lost)
		if (got == nil) != (c.want == "") || (got != nil && got.State != c.want) {
			t.Error(c, got)
		}
	}
}

func TestDisabledRecordingNeverResolvesTheHelper(t *testing.T) {
	r := StartSeriesRecording("", 1, func() (string, error) { t.Fatal("no se resuelve"); return "", nil })
	r.acquire(1, 3)
	if _, subscribed := r.Series.Status(); subscribed || r.RecordingEvent() != nil || r.status != nil || r.worker != nil {
		t.Fatal("grabación apagada")
	}
	r.Finish()
}

func TestStartFailuresOnlyDisableRecording(t *testing.T) {
	dir := t.TempDir()
	blocker := filepath.Join(dir, "archivo")
	os.WriteFile(blocker, []byte("not a folder"), 0o666)
	for _, folder := range []string{blocker, filepath.Join(blocker, "recordings")} {
		r := StartSeriesRecording(folder, 8, func() (string, error) { t.Fatal("sin carpeta no se busca"); return "", nil })
		if event := r.RecordingEvent(); r.worker != nil || event == nil || event.State != ipc.RecordingEventStateNotStarted {
			t.Fatal(event)
		}
		r.Finish()
	}
	if b, _ := os.ReadFile(blocker); string(b) != "not a folder" {
		t.Fatal("pisado")
	}
	for name, helper := range map[string]func() (string, error){
		"sin helper":         func() (string, error) { return "", errors.New("ejecutable no disponible") },
		"helper inexistente": func() (string, error) { return filepath.Join(dir, "no.exe"), nil },
	} {
		folder := filepath.Join(dir, name)
		r := StartSeriesRecording(folder, 1, helper)
		m := onDisk(t, folder)
		if r.worker != nil || m["state"] != "degraded" || m["cause"] != "helper ausente" || m["file"] != nil {
			t.Fatal(name, m)
		}
		r.acquire(1, 100)
		r.Finish()
		if state, cause := said(t, folder); state != "stopped" || cause != "helper ausente" {
			t.Fatal(name, state, cause)
		}
	}
}

func TestALinkedRecordingsFolderIsNeverUsed(t *testing.T) {
	outside, base := t.TempDir(), t.TempDir()
	os.WriteFile(filepath.Join(outside, "notas.txt"), []byte("mine"), 0o666)
	link := filepath.Join(base, "recordings")
	symlink(t, outside, link)
	r := StartSeriesRecording(link, 7, func() (string, error) { t.Fatal("no se usa"); return "", nil })
	if r.worker != nil || r.status != nil || r.RecordingEvent() == nil {
		t.Fatal("usó el enlace")
	}
	r.Finish()
	if entries(t, outside) != 1 {
		t.Fatal("escribió detrás del enlace")
	}
}

// Grabación sin proceso que publica en dir.
func published(t *testing.T, dir string) *SeriesRecording {
	r := StartSeriesRecording("", 1, nil)
	s := newStatus(dir, 1, pruneReport{})
	s.write()
	r.status, r.pending, r.requested = &s, spawnStatus(), true
	return r
}

func TestPublishedStatusOnlyDegradesAfterALossAndKeepsTheFinalCause(t *testing.T) {
	dir := t.TempDir()
	for _, before := range []string{"", "poda incompleta", "cuota no alcanzada"} {
		r := published(t, dir)
		if before != "" {
			r.status.State, r.status.Cause = "degraded", text(before)
		}
		// Arrancar degradada por poda o cuota no es una caída: no avisa en pista.
		if r.RecordingEvent() != nil {
			t.Fatal(before)
		}
		r.updateStorageStatus(false, true, filepath.Join(dir, "series-1.duckdb"))
		r.updateStorageStatus(false, false, "series-1.duckdb")
		eventually(t, dir, "degraded", "")
		r.Finish()
		if state, cause := said(t, dir); state != "stopped" || cause != before {
			t.Fatal(state, cause)
		}
	}
}

func closed(kind flows.CloseKind, err error, watermark uint64) flows.SeriesClose {
	return flows.SeriesClose{Closed: flows.Closed{Kind: kind, Err: err}, Watermark: watermark}
}

var finished = flows.SeriesStorageState{Watermark: 3, Finished: true, Attempted: 3}

func TestAConfirmedFinishIsNeverAnErrorAndAnUnconfirmedOneSaysWhy(t *testing.T) {
	if seriesCloseLimits != (flows.CloseLimits{Stall: 10 * time.Second, Cap: 15 * time.Second}) {
		t.Fatal(seriesCloseLimits)
	}
	for _, c := range []struct {
		result       flows.SeriesClose
		confirm      bool
		cause, water string
	}{
		{closed(flows.CloseClean, nil, 3), true, "", "3"},
		{closed(flows.CloseConfirmedUnclosed, os.ErrDeadlineExceeded, 3), true, "", "3"},
		{closed(flows.CloseConfirmedUnclosed, errors.New("salió con error"), 3), true, "", "3"},
		{closed(flows.CloseUnconfirmed, fmt.Errorf("sin progreso: %w", os.ErrDeadlineExceeded), 2), false, "finish vencido", "2"},
		{closed(flows.CloseUnconfirmed, errors.New("storage murió"), 0), false, writerDown, "0"},
	} {
		dir := t.TempDir()
		s := newStatus(dir, 1, pruneReport{})
		s.Attempted, s.DurableWatermark = text("3"), text("1")
		written := closeAndPublish(&s, nil, func() string { return "series-1.duckdb" }, func(confirm func(flows.SeriesStorageState)) flows.SeriesClose {
			if c.confirm {
				confirm(finished)
				// Publicado antes de esperar el cierre de la base.
				if m := onDisk(t, dir); m["state"] != "stopped" || m["durableWatermark"] != "3" {
					t.Fatal(m)
				}
			}
			return c.result
		})
		cause := ""
		if s.Cause != nil {
			cause = *s.Cause
		}
		if written != c.confirm || cause != c.cause || *s.DurableWatermark != c.water || *s.Attempted != "3" {
			t.Fatal(c.cause, written, cause, *s.DurableWatermark)
		}
	}
}

func TestAFinalStatusThatCannotBeWrittenIsNotTakenAsPublished(t *testing.T) {
	dir := t.TempDir()
	os.Mkdir(filepath.Join(dir, statusFile), 0o777) // sustituirlo falla
	s := newStatus(dir, 1, pruneReport{})
	written := closeAndPublish(&s, nil, func() string { return "x" }, func(confirm func(flows.SeriesStorageState)) flows.SeriesClose {
		confirm(finished)
		return closed(flows.CloseClean, nil, 3)
	})
	if written {
		t.Fatal("finishWith tiene que volver a escribirlo")
	}
}
