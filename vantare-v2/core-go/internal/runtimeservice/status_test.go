package runtimeservice

import (
	"encoding/json"
	"errors"
	"math"
	"os"
	"slices"
	"strconv"
	"sync/atomic"
	"testing"
	"time"
)

func onDisk(t *testing.T, dir string) map[string]any {
	t.Helper()
	b, err := os.ReadFile(dir + "/" + statusFile)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func entries(t *testing.T, dir string) int {
	t.Helper()
	list, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	return len(list)
}

func degradedStatus(dir string, cause *string) status {
	s := newStatus(dir, 1, pruneReport{})
	s.State, s.Cause = "degraded", cause
	return s
}

func TestStatusDocumentIsByteExact(t *testing.T) {
	dir := t.TempDir()
	if err := validateVolume(dir); err != nil {
		t.Fatal(err)
	}
	s := newStatus(dir, 42, pruneReport{AtMs: 7})
	s.File = text("series-42.duckdb")
	s.write()
	got, _ := os.ReadFile(dir + "/" + statusFile)
	want := `{"schema":"vantare.recording-status.v1","state":"recording","file":"series-42.duckdb","startedAtMs":42,"cause":null,"durableWatermark":null,"attempted":null,"limits":{"maxRecordings":200,"maxBytes":5368709120},"counts":{"recordings":0,"bytes":0},"lastPrune":{"atMs":7,"items":[]}}`
	if string(got) != want {
		t.Fatalf("%s", got)
	}
	s.State, s.DurableWatermark = "stopped", decimal(math.MaxUint64)
	s.write()
	if m := onDisk(t, dir); m["durableWatermark"] != strconv.FormatUint(math.MaxUint64, 10) || entries(t, dir) != 1 {
		t.Fatal(m)
	}
}

func TestACancelledDegradationCannotOverwriteStopped(t *testing.T) {
	dir := t.TempDir()
	g := &gate{cancelled: true}
	s := newStatus(dir, 1, pruneReport{})
	s.State = "stopped"
	s.write()
	late := degradedStatus(dir, nil)
	if err := late.persist(g); err != nil {
		t.Fatal(err)
	}
	if onDisk(t, dir)["state"] != "stopped" || entries(t, dir) != 1 {
		t.Fatal("pisado")
	}
}

// held es un hilo de estado retenido en su escritura hasta llamar a release.
func held() (p *pendingStatus, release func()) {
	gate0 := make(chan struct{})
	p = spawnStatusWith(func(s *status, g *gate) error {
		<-gate0
		return s.persist(g)
	})
	return p, func() { close(gate0); <-p.done }
}

func TestFinishLeavesALateWriterBehindAndStoppedWins(t *testing.T) {
	dir := t.TempDir()
	s := degradedStatus(dir, nil)
	p, release := held()
	p.replace(s)
	g := p.finish()
	s.State = "stopped"
	if !s.writeWithGate(g) {
		t.Fatal("stopped no escrito")
	}
	release()
	if onDisk(t, dir)["state"] != "stopped" || entries(t, dir) != 1 {
		t.Fatal("pisado")
	}
}

func TestADegradationThatMissesTheCloseDeadlineIsStillPublished(t *testing.T) {
	dir := t.TempDir()
	first := newStatus(dir, 1, pruneReport{})
	first.write()
	p, release := held()
	p.replace(degradedStatus(dir, text(writerDown)))
	p.finish() // vencido; nadie escribe stopped
	if onDisk(t, dir)["state"] != "recording" {
		t.Fatal("escribió sin soltar")
	}
	release()
	if m := onDisk(t, dir); m["state"] != "degraded" || m["cause"] != writerDown {
		t.Fatal(m)
	}
}

func causeOf(s *status) string {
	if s.Cause == nil {
		return ""
	}
	return *s.Cause
}

func TestAStatusThatCannotBeWrittenIsKeptUntilItLandsOrIsReplaced(t *testing.T) {
	var latest atomic.Pointer[status]
	var phase atomic.Int32
	first := degradedStatus(".", nil)
	latest.Store(&first)
	var tried []string
	var waits []bool
	publishLatest(&latest, &phase,
		func(s *status) error {
			tried = append(tried, causeOf(s))
			if len(tried) < 5 {
				return errors.New("disco ocupado")
			}
			return nil
		},
		func(retry bool) {
			waits = append(waits, retry)
			switch {
			case len(waits) == 2:
				newer := degradedStatus(".", text(writerDown))
				latest.Store(&newer)
			case len(waits) == 3:
				phase.Store(phaseFinishing)
			case len(waits) >= 10:
				t.Fatal("el hilo no termina")
			}
		})
	if !slices.Equal(tried, []string{"", "", writerDown, writerDown, writerDown}) || !slices.Equal(waits, []bool{true, true, true, true}) {
		t.Fatal(tried, waits)
	}
}

func TestAChangeWhileWritingIsHandledWithoutWaiting(t *testing.T) {
	var latest atomic.Pointer[status]
	var phase atomic.Int32
	first := degradedStatus(".", nil)
	latest.Store(&first)
	var tried []string
	publishLatest(&latest, &phase,
		func(s *status) error {
			tried = append(tried, causeOf(s))
			if len(tried) == 1 {
				newer := degradedStatus(".", text(writerDown))
				latest.Store(&newer)
			} else {
				phase.Store(phaseFinishing)
			}
			return nil
		},
		func(bool) { t.Fatal("se dormiría con un cambio ya entregado") })
	if !slices.Equal(tried, []string{"", writerDown}) {
		t.Fatal(tried)
	}
}

func TestADroppedWriterTriesOnceAndLeaves(t *testing.T) {
	var latest atomic.Pointer[status]
	var phase atomic.Int32
	phase.Store(phaseDropped)
	first := degradedStatus(".", nil)
	latest.Store(&first)
	tried := 0
	publishLatest(&latest, &phase,
		func(*status) error { tried++; return errors.New("disco ocupado") },
		func(bool) { t.Fatal("no hay nada que esperar") })
	if tried != 1 {
		t.Fatal(tried)
	}
}

func TestTheStatusThreadRetriesByItself(t *testing.T) {
	attempts := make(chan bool, 8)
	failures := 2
	p := spawnStatusWith(func(*status, *gate) error {
		failed := failures > 0
		failures--
		attempts <- failed
		if failed {
			return errors.New("disco ocupado")
		}
		return nil
	})
	p.replace(degradedStatus(".", nil))
	for _, want := range []bool{true, true, false} {
		select {
		case got := <-attempts:
			if got != want {
				t.Fatal("orden de intentos")
			}
		case <-time.After(30 * time.Second):
			t.Fatal("sin reintento")
		}
	}
	p.finish()
	<-p.done
}

func TestAStoppedStatusThatCannotBeWrittenDoesNotCancelThePendingOne(t *testing.T) {
	dir := t.TempDir()
	path := dir + "/" + statusFile
	g := &gate{}
	stopped := newStatus(dir, 1, pruneReport{})
	stopped.State = "stopped"
	os.Mkdir(path, 0o777) // una carpeta en el sitio del estado
	if stopped.writeWithGate(g) || g.cancelled {
		t.Fatal("no se escribió")
	}
	os.Remove(path)
	d := degradedStatus(dir, nil)
	d.persist(g)
	if onDisk(t, dir)["state"] != "degraded" {
		t.Fatal("pendiente cancelado")
	}
	stopped.writeWithGate(g)
	d.persist(g)
	if onDisk(t, dir)["state"] != "stopped" || entries(t, dir) != 1 {
		t.Fatal("atrasado pisa stopped")
	}
}

func TestReplaceRespectsOtherReaders(t *testing.T) {
	dir := t.TempDir()
	s := newStatus(dir, 1, pruneReport{})
	s.write()
	path := dir + "/" + statusFile
	old, _ := os.ReadFile(path)
	release := hold(t, path, 0)
	s.State = "stopped"
	if s.persist(nil) == nil {
		t.Fatal("sustituyó un archivo sin compartir")
	}
	release()
	if now, _ := os.ReadFile(path); string(now) != string(old) || entries(t, dir) != 1 {
		t.Fatal("documento anterior perdido o temporal sin limpiar")
	}
	defer hold(t, path, 1|2|4)() // con FILE_SHARE_DELETE
	if err := s.persist(nil); err != nil || onDisk(t, dir)["state"] != "stopped" {
		t.Fatal(err)
	}
}

func TestStaleTemporaryCleanupIsAnchored(t *testing.T) {
	s := newScratch(t)
	for _, name := range []string{
		"recording-status.12-34.tmp", "recording-volume.12-35.tmp", "recording-volume.12-35.link",
		"recording-status.usuario.tmp", "recording-status.12-x.tmp", "notas.tmp",
	} {
		s.file(name, 4, 0)
	}
	os.WriteFile(s.path("recording-status.98-76.tmp"), []byte("actual"), 0o666)
	cleanTemporary(s.dir)
	if entries(t, s.dir) != 4 || !exists(s.path("recording-status.98-76.tmp")) || !exists(s.path("recording-status.usuario.tmp")) {
		t.Fatal("limpieza")
	}
}

func TestPreviousStatusOnlyCountsAWriterFailure(t *testing.T) {
	dir := t.TempDir()
	for _, c := range []struct {
		body string
		want bool
	}{
		{`{"schema":"vantare.recording-status.v1","state":"stopped","cause":"writer caído","startedAtMs":1,"previous":{"startedAtMs":0,"cause":"writerDown"}}`, true},
		{`{"schema":"vantare.recording-status.v1","state":"stopped","cause":"finish vencido","startedAtMs":1}`, false},
		{`{"schema":"vantare.recording-status.v1","state":"degraded","cause":"writer caído","startedAtMs":1}`, false},
		{`{"schema":"vantare.recording-status.v2","state":"stopped","cause":"writer caído","startedAtMs":1}`, false},
		{`{"schema":"vantare.recording-status.v1","state":"stopped","cause":"writer caído","startedAtMs":9007199254740992}`, false},
		{`{"schema":"vantare.recording-status.v1","state":"stopped","cause":"writer caído"}`, false},
		{`{JSON truncado`, false},
		{"\xff", false},
	} {
		os.WriteFile(dir+"/"+statusFile, []byte(c.body), 0o666)
		got := readPreviousStatus(dir)
		if (got != nil) != c.want || (got != nil && *got != previousRecording{1, "writerDown"}) {
			t.Errorf("%s: %+v", c.body, got)
		}
	}
}
