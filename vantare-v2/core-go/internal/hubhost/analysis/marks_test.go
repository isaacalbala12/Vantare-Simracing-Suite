package analysis

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"vantare/core/internal/hubhost/module"
)

type marksHost struct {
	*host
	sent []MarksView
}

func (h *marksHost) Subscribed(string) bool { return true }
func (h *marksHost) Emit(topic string, payload any) error {
	if topic != marksTopic {
		return fmt.Errorf("tema %s", topic)
	}
	h.sent = append(h.sent, payload.(module.Value[MarksView]).Value)
	return nil
}

type marksRig struct {
	t     *testing.T
	a     *Module
	m     *Marks
	h     *marksHost
	root  string
	data  string
	reads int
}

func marksSetup(t *testing.T) *marksRig {
	t.Helper()
	a, h, root := setup(t)
	h.status.Person = "ana"
	r := &marksRig{t: t, a: a, h: &marksHost{host: h}, root: root, data: t.TempDir()}
	r.restart()
	return r
}

// restart es volver a abrir el Hub: solo queda lo guardado en disco.
func (r *marksRig) restart() {
	if r.m != nil {
		r.m.Close()
	}
	r.m = NewMarks(r.a, r.data)
	r.m.pause, r.m.rescan = 0, 0
	m := r.m
	r.t.Cleanup(func() { m.Close() })
}

func (r *marksRig) tick() {
	r.t.Helper()
	before := r.m.read
	if err := r.m.Tick(r.h); err != nil {
		r.t.Fatal(err)
	}
	if r.m.read != nil && r.m.read != before {
		r.reads++
	}
}

// settle gira hasta que no queda nada por leer.
func (r *marksRig) settle() {
	r.t.Helper()
	for deadline := time.Now().Add(2 * time.Minute); ; time.Sleep(time.Millisecond) {
		r.tick()
		if r.m.read == nil && len(r.m.queue) == 0 {
			return
		}
		if time.Now().After(deadline) {
			r.t.Fatal("no acaba de leer")
		}
	}
}

func (r *marksRig) marks() []string {
	r.t.Helper()
	if len(r.h.sent) == 0 {
		return nil
	}
	var out []string
	for _, m := range r.h.sent[len(r.h.sent)-1].Marks {
		best := "-"
		if m.BestMs != nil {
			best = fmt.Sprint(*m.BestMs)
		}
		out = append(out, fmt.Sprintf("%s|%s|%s|%d", m.Track, m.Class, best, m.LastAtMs))
	}
	return out
}

func (r *marksRig) expect(want ...string) {
	r.t.Helper()
	if got := r.marks(); strings.Join(got, "\n") != strings.Join(want, "\n") {
		r.t.Fatalf("marcas:\n%s\nesperaba:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// session es una fila del ayudante; best "null" es sin vuelta válida.
func session(n int, track, class string, at int, laps int, best string) string {
	return fmt.Sprintf(`{"epoch":1,"session":%d,"kind":"race","kindText":"","trackName":%q,"vehicle":"","className":%q,
	"startedAtMs":%d,"endedAtMs":null,"simElapsedS":null,"finalPosition":null,"finalClassPosition":null,
	"lapsCompleted":%d,"bestLapMs":%s,"endReason":null,"sealed":true}`, n, track, class, at, laps, best)
}

func (r *marksRig) write(name string, rows ...string) string {
	r.t.Helper()
	return recording(r.t, r.root, name, map[string]string{"session-summaries": sessions(rows...)})
}

func TestMarksGroupBySessionTrackAndClass(t *testing.T) {
	r := marksSetup(t)
	r.write("a.duckdb",
		session(4, "Monza", "GT3", 4000, 0, "null"), // ni una vuelta: no cuenta
		session(3, "Spa", "Hyper", 3000, 5, "null"),
		session(2, "Spa", "GT3", 2000, 3, "138000"),
		session(1, "Spa", "GT3", 1000, 3, "137500"))
	r.settle()
	// La clase sale como la llama el calendario; 0 ms no es una vuelta.
	r.expect("Spa|Hypercar|-|3000", "Spa|LMGT3|137500|2000")
	r.write("b.duckdb", session(1, "Spa", "GT3", 5000, 2, "0"))
	r.settle()
	r.expect("Spa|LMGT3|137500|5000", "Spa|Hypercar|-|3000")
}

func TestMarksReadOnlyWhatIsNew(t *testing.T) {
	r := marksSetup(t)
	for i := range maxRecordings {
		r.write(fmt.Sprintf("r%03d.duckdb", i), session(1, "Spa", "GT3", 1000+i, 2, fmt.Sprint(150000-i)))
	}
	r.settle()
	if r.reads != maxRecordings {
		t.Fatalf("primera lectura: %d", r.reads)
	}
	r.expect(fmt.Sprintf("Spa|LMGT3|%d|%d", 150000-255, 1000+255))
	r.restart()
	r.reads = 0
	r.settle()
	if r.reads != 0 {
		t.Fatalf("al reabrir: %d", r.reads)
	}
	os.Remove(filepath.Join(r.root, "r000.duckdb"))
	r.write("nueva.duckdb", session(1, "Monza", "GT3", 9000, 2, "100000"))
	r.settle()
	if r.reads != 1 {
		t.Fatalf("solo lo nuevo: %d", r.reads)
	}
	// La pantalla se entera sola, sin volver a suscribirse.
	r.expect("Monza|LMGT3|100000|9000", fmt.Sprintf("Spa|LMGT3|%d|%d", 150000-255, 1000+255))
}

func TestMarksDamagedFileIsRebuilt(t *testing.T) {
	r := marksSetup(t)
	r.write("a.duckdb", session(1, "Spa", "GT3", 1000, 2, "137500"))
	for _, bad := range []string{"{", `{"version":9,"recordings":{}}`, strings.Repeat(" ", marksLimit+1)} {
		os.WriteFile(filepath.Join(r.data, marksFile), []byte(bad), 0o600)
		r.restart()
		r.settle()
		r.expect("Spa|LMGT3|137500|1000")
		if data, err := os.ReadFile(filepath.Join(r.data, marksFile)); err != nil || !json.Valid(data) {
			t.Fatalf("no se ha rehecho: %v", err)
		}
	}
}

func TestMarksSkipTheRecordingInProgress(t *testing.T) {
	r := marksSetup(t)
	r.write("series-1-1.duckdb", session(1, "Spa", "GT3", 1000, 2, "137500"))
	writing := true
	r.a.alive = func(string) bool { return writing }
	os.WriteFile(filepath.Join(r.root, "recording-status.json"), []byte(`{"state":"recording","file":"series-1-1.duckdb","cause":null}`), 0o600)
	r.settle()
	if r.reads != 0 {
		t.Fatal("ha leído la grabación en curso")
	}
	writing = false
	r.settle()
	r.expect("Spa|LMGT3|137500|1000")
}

func TestMarksUnreadableIsNotRetriedUntilItChanges(t *testing.T) {
	r := marksSetup(t)
	path := recording(t, r.root, "a.duckdb", map[string]string{"ready": `["error","unreadable","rota"]`})
	r.settle()
	r.settle()
	r.restart()
	r.settle()
	if r.reads != 1 {
		t.Fatalf("lecturas: %d", r.reads)
	}
	r.write("a.duckdb", session(1, "Spa", "GT3", 1000, 2, "137500"))
	later := time.Now().Add(time.Hour)
	os.Chtimes(path, later, later)
	r.settle()
	r.expect("Spa|LMGT3|137500|1000")
}

func TestMarksLockedIsRetriedLater(t *testing.T) {
	r := marksSetup(t)
	r.m.rescan = time.Minute
	recording(t, r.root, "a.duckdb", map[string]string{"ready": `["error","locked","ocupada"]`})
	r.settle()
	r.settle()
	if r.reads != 1 {
		t.Fatalf("lecturas: %d", r.reads)
	}
	// Ocupada suele ser un cierre a medias: se vuelve pronto, no en minutos.
	r.h.skew = r.m.rescan + time.Second
	r.settle()
	if r.reads != 2 {
		t.Fatalf("no reintenta: %d", r.reads)
	}
}

func TestMarksStopOnTrackAndWhileAnalysisReads(t *testing.T) {
	for name, change := range map[string]func(*marksRig, bool){
		"en pista": func(r *marksRig, on bool) { r.h.status.Live = on },
		"Análisis leyendo": func(r *marksRig, on bool) {
			r.a.pending = nil
			if on {
				r.a.pending = &job{}
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := marksSetup(t)
			recording(t, r.root, "a.duckdb", map[string]string{"ready": `"hang"`})
			r.write("b.duckdb", session(1, "Spa", "GT3", 1000, 2, "137500"))
			r.tick()
			if r.m.read == nil {
				t.Fatal("no ha empezado")
			}
			change(r, true)
			for deadline := time.Now().Add(10 * time.Second); r.m.read != nil; time.Sleep(time.Millisecond) {
				if time.Now().After(deadline) {
					t.Fatal("no se corta")
				}
				r.tick()
			}
			for range 20 {
				r.tick()
			}
			if r.reads != 1 || r.m.queue[0] != "a.duckdb" {
				t.Fatalf("ha seguido leyendo: %d %v", r.reads, r.m.queue)
			}
			r.write("a.duckdb", session(1, "Monza", "GT3", 500, 2, "100000"))
			change(r, false)
			r.settle()
			r.expect("Spa|LMGT3|137500|1000", "Monza|LMGT3|100000|500")
		})
	}
}

func TestMarksNeedTheRight(t *testing.T) {
	r := marksSetup(t)
	r.write("a.duckdb", session(1, "Spa", "GT3", 1000, 2, "137500"))
	r.h.status.Access.Analysis = false
	r.settle()
	if err := r.m.Subscribe(r.h, marksTopic); err != nil {
		t.Fatal(err)
	}
	r.expect()
	if r.reads != 0 {
		t.Fatal("ha leído sin derecho")
	}
	r.h.status.Access.Analysis = true
	r.settle()
	r.expect("Spa|LMGT3|137500|1000")
	// Si lo pierde, se le quitan los renglones.
	r.h.status.Access.Analysis = false
	r.tick()
	r.expect()
}

func TestMarksOfOneAccountStayWithIt(t *testing.T) {
	r := marksSetup(t)
	r.write("a.duckdb", session(1, "Spa", "GT3", 1000, 2, "137500"))
	r.settle()
	r.h.status.Person = "bea"
	r.tick()
	r.expect()
	r.write("b.duckdb", session(1, "Spa", "GT3", 2000, 2, "140000"))
	r.settle()
	r.expect("Spa|LMGT3|140000|2000")
	r.h.status.Person = "ana"
	r.restart()
	r.settle()
	r.expect("Spa|LMGT3|137500|1000")
	r.h.status.Person, r.h.status.AccountGeneration = "", nil
	r.tick()
	r.expect()
}

func TestMarksKeepDeletedOnlyIfStillAMark(t *testing.T) {
	r := marksSetup(t)
	best := r.write("mejor.duckdb", session(1, "Spa", "GT3", 1000, 2, "137000"))
	slow := r.write("lenta.duckdb", session(1, "Spa", "GT3", 2000, 2, "140000"))
	last := r.write("ultima.duckdb", session(1, "Spa", "GT3", 3000, 2, "141000"))
	r.settle()
	for _, path := range []string{best, slow, last} {
		os.Remove(path)
	}
	r.settle()
	r.expect("Spa|LMGT3|137000|3000")
	if _, kept := r.m.entries["lenta.duckdb"]; kept || len(r.m.entries) != 2 {
		t.Fatalf("guardadas: %v", r.m.entries)
	}
}

func TestMarksHaveACeiling(t *testing.T) {
	r := marksSetup(t)
	r.m.load()
	for i := range marksEntries + 10 {
		ms := uint32(1000)
		r.m.entries[fmt.Sprintf("%04d", i)] = entry{Owner: "ana", Marks: []Mark{{fmt.Sprint(i), "GT3", &ms, uint64(i)}}}
	}
	r.m.prune(map[string]bool{})
	if _, oldest := r.m.entries["0000"]; len(r.m.entries) != marksEntries || oldest {
		t.Fatalf("quedan %d", len(r.m.entries))
	}
}

func TestMarksSubscribeAlwaysAnswers(t *testing.T) {
	r := marksSetup(t)
	r.h.status = module.CoreStatus{}
	if err := r.m.Subscribe(r.h, marksTopic); err != nil || len(r.h.sent) != 1 {
		t.Fatal(err, r.h.sent)
	}
}

// Con cientos de grabaciones sin leer, una pausa fija dejaba Inicio sin tu mejor
// vuelta veinte minutos. Sigue siendo como mucho una quinta parte del tiempo.
func TestMarksRestInProportionToTheReading(t *testing.T) {
	for _, c := range []struct{ took, want time.Duration }{
		{0, 0},
		{65 * time.Millisecond, 260 * time.Millisecond},
		{500 * time.Millisecond, 2 * time.Second},
		{time.Minute, 2 * time.Second},
	} {
		if got := rest(c.took, 2*time.Second); got != c.want {
			t.Errorf("%s: %s, esperaba %s", c.took, got, c.want)
		}
	}
	r := marksSetup(t)
	r.m.pause = time.Hour
	for i := range 5 {
		r.write(fmt.Sprintf("%d.duckdb", i), session(1, "Spa", "GT3", 1000+i, 2, "137500"))
	}
	r.settle()
	if r.reads != 5 {
		t.Fatalf("lecturas: %d", r.reads)
	}
	r.expect("Spa|LMGT3|137500|1004")
}
