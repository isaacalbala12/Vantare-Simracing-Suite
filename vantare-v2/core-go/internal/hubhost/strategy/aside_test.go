package strategy

// Un archivo elegido que tarda (red, solo en la nube) no para la sesión (#3049).

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"vantare/core/internal/hubhost/module"
)

// Las demás pruebas piden respuesta en la misma llamada.
func init() { fileGrace = 30 * time.Second }

// slowFiles se cuelga en los archivos de la carpeta away hasta que se suelta.
type slowFiles struct {
	diskFiles
	away    string
	release chan struct{}
}

func (f slowFiles) wait(path string) {
	if strings.EqualFold(filepath.Dir(path), f.away) {
		<-f.release
	}
}

func (f slowFiles) ReadOptional(path string, limit int64) ([]byte, error) {
	f.wait(path)
	return f.diskFiles.ReadOptional(path, limit)
}

func (f slowFiles) Save(path string, data, expected []byte, options module.SaveOptions) error {
	f.wait(path)
	return f.diskFiles.Save(path, data, expected, options)
}

// slowHub es un hub cuyo disco de fuera se puede colgar.
func slowHub(t *testing.T, r, away root) (*hub, slowFiles, func()) {
	t.Helper()
	slow := slowFiles{away: away.dir, release: make(chan struct{})}
	b := startHub(t, r, "ana")
	b.m.state.files = slow.diskFiles
	b.m.deadline, b.m.grace = 500*time.Millisecond, 100*time.Millisecond
	var freed bool
	free := func() {
		if !freed {
			freed = true
			close(slow.release)
		}
	}
	t.Cleanup(free)
	return b, slow, free
}

// pickPath pide el diálogo y contesta con path, como el proceso principal.
func (b *hub) pickPath(mode, path string) time.Duration {
	b.t.Helper()
	revision := b.must("strategy.view", nil).Revision
	if _, err := request(b.m, b.h, pickID, `{"method":"strategy.pickFile","mode":"`+mode+`","revision":"`+revision+`"}`); err != nil {
		b.t.Fatal(err)
	}
	start := time.Now()
	message := []byte(`{"kind":"pickedStrategyFile","id":` + "2147483655" + `,"path":` + jsonString(path) + `}`)
	if err := b.m.Message(b.h, pickedKind, message); err != nil {
		b.t.Fatal(err)
	}
	return time.Since(start)
}

// answered hace vueltas hasta que llega la respuesta, sin que ninguna se pare.
func (b *hub) answered() reply {
	b.t.Helper()
	before := len(b.h.replies)
	for deadline := time.Now().Add(10 * time.Second); len(b.h.replies) == before; time.Sleep(5 * time.Millisecond) {
		start := time.Now()
		if err := b.m.Tick(b.h); err != nil || time.Since(start) > time.Second || time.Now().After(deadline) {
			b.t.Fatal("la vuelta se para o no contesta", err, time.Since(start))
		}
	}
	return b.h.replies[len(b.h.replies)-1]
}

func TestASlowChosenFileNeverStopsTheSession(t *testing.T) {
	for _, mode := range []string{"open", "saveAs"} {
		r, away := newRoot(t), newRoot(t)
		r.write(primaryName, document(t, "2.1.0", "event-1"))
		away.write("equipo.json", document(t, "2.1.0", "event-2"))
		b, slow, free := slowHub(t, r, away)
		b.must("strategy.open", nil)
		b.m.state.files = slow
		target := away.file("equipo.json")
		if mode == "saveAs" {
			target = away.file("nuevo.json")
		}
		before := b.must("strategy.view", nil)
		if took := b.pickPath(mode, target); took > time.Second {
			t.Fatal(mode, "la sesión esperó", took)
		}
		if len(b.h.replies) != 0 {
			t.Fatal(mode, b.h.replies)
		}
		// Mientras tanto se puede mirar; cambiar, no.
		if !sameJSON(t, b.must("strategy.view", nil), before) {
			t.Fatal(mode, "documento a medias")
		}
		if _, err := b.send("strategy.save", &revisionParams{Revision: before.Revision}); !errors.Is(err, module.ErrBusy) {
			t.Fatal(mode, err)
		}
		if got := b.answered(); !errors.Is(got.err, errFileUnavailable) || got.id != pickID {
			t.Fatal(mode, got)
		}
		// Lo que llega tarde se descarta.
		free()
		time.Sleep(200 * time.Millisecond)
		_ = b.m.Tick(b.h)
		if len(b.h.replies) != 1 || !sameJSON(t, b.must("strategy.view", nil), before) {
			t.Fatal(mode, "entró la respuesta tarde")
		}
	}
}

func TestASlowChosenFileThatArrivesInTimeIsUsed(t *testing.T) {
	r, away := newRoot(t), newRoot(t)
	away.write("equipo.json", document(t, "2.1.0", "event-2"))
	b, slow, free := slowHub(t, r, away)
	b.must("strategy.open", nil)
	b.m.state.files = slow
	b.m.deadline = 30 * time.Second
	b.pickPath("open", away.file("equipo.json"))
	time.AfterFunc(200*time.Millisecond, free)
	if got := b.answered(); got.err != nil || got.method != "strategy.pickFile" {
		t.Fatal(got)
	}
	if v := b.must("strategy.view", nil); v.File == nil || v.File.Name != "equipo.json" || len(v.Events) != 1 {
		t.Fatal("no se abrió", v.File)
	}
}

// Un borrador de un archivo que no contesta se abre igual, y guardar no pisa.
func TestADraftOfASilentFileStillOpens(t *testing.T) {
	r, away := newRoot(t), newRoot(t)
	away.write("equipo.json", document(t, "2.1.0", "event-2"))
	first := startHub(t, r, "ana")
	first.must("strategy.open", nil)
	must[view](t)(chooseFile(first.m.state, modeOpen, away.file("equipo.json")))
	fields := eventFields()
	fields.Name, fields.FuelCapacityLiters = "Mío", "82"
	first.must("strategy.create", &createParams{Revision: first.must("strategy.view", nil).Revision, Fields: fields})
	first.close()

	b, slow, _ := slowHub(t, r, away)
	b.m.state.files = slow
	start := time.Now()
	if _, err := b.send("strategy.open", nil); !errors.Is(err, module.ErrLater) || time.Since(start) > time.Second {
		t.Fatal("la sesión esperó", err, time.Since(start))
	}
	got := b.answered()
	opened, _ := got.payload.(module.Value[view])
	if got.err != nil || !opened.Value.Dirty || !strings.Contains(names(opened.Value), "Mío") {
		t.Fatal(got.err, names(opened.Value))
	}
}

func jsonString(s string) string {
	data, _ := json.Marshal(s)
	return string(data)
}
