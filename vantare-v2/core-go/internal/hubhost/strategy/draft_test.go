package strategy

// El borrador sin guardar se conserva aparte (#3049): vuelve tras cerrar, solo a
// su persona, y nunca elige por ella si el documento cambió por fuera.

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/ipc/files"
)

// hub es una ejecución del módulo para una persona.
type hub struct {
	t *testing.T
	m *Module
	h *host
}

func startHub(t *testing.T, r root, person string) *hub {
	t.Helper()
	h := allowedHost()
	h.status.Person = person
	b := &hub{t, New(diskFiles{}, r.dir), h}
	t.Cleanup(func() { _ = b.m.Close() })
	return b
}

func (b *hub) send(method string, params any) (view, error) {
	b.t.Helper()
	body := map[string]any{}
	if params != nil {
		data, err := json.Marshal(params)
		if err != nil || json.Unmarshal(data, &body) != nil {
			b.t.Fatal(err)
		}
	}
	body["method"] = method
	data, err := json.Marshal(body)
	if err != nil {
		b.t.Fatal(err)
	}
	payload, err := b.m.Request(b.h, 1, method, data)
	got, _ := payload.(module.Value[view])
	return got.Value, err
}

func (b *hub) must(method string, params any) view {
	b.t.Helper()
	v, err := b.send(method, params)
	if err != nil {
		b.t.Fatal(method, err)
	}
	return v
}

// edit abre y deja un evento sin guardar.
func (b *hub) edit(name string) view {
	b.t.Helper()
	opened := b.must("strategy.open", nil)
	fields := eventFields()
	fields.Name, fields.FuelCapacityLiters = name, "82"
	return b.must("strategy.create", &createParams{Revision: opened.Revision, Fields: fields})
}

func (b *hub) close() {
	b.t.Helper()
	if err := b.m.Close(); err != nil {
		b.t.Fatal(err)
	}
}

func names(v view) string {
	var out []string
	for _, e := range v.Events {
		out = append(out, e.Name)
	}
	return strings.Join(out, ",")
}

func draftFiles(t *testing.T, r root) []string {
	t.Helper()
	paths, err := filepath.Glob(r.file("strategy-draft-*.json"))
	if err != nil {
		t.Fatal(err)
	}
	return paths
}

// waitFor espera a que la escritura en segundo plano llegue al disco.
func waitFor(t *testing.T, what string, ok func() bool) time.Duration {
	t.Helper()
	start := time.Now()
	for !ok() {
		if time.Since(start) > 10*time.Second {
			t.Fatal("no llega:", what)
		}
		time.Sleep(time.Millisecond)
	}
	return time.Since(start)
}

func TestTheDraftComesBackAfterTheHubGoes(t *testing.T) {
	r := newRoot(t)
	r.write(primaryName, document(t, "2.1.0", "event-1"))
	before := r.read(primaryName)
	first := startHub(t, r, "ana")
	left := first.edit("Sin guardar")
	first.close()
	if string(r.read(primaryName)) != string(before) {
		t.Fatal("el borrador se escribió en el documento de la persona")
	}
	got := startHub(t, r, "ana").must("strategy.open", nil)
	if !got.Dirty || got.Revision != left.Revision || names(got) != names(left) || !sameJSON(t, got, left) {
		t.Fatalf("no vuelve igual: %+v", got)
	}
}

// Sin cierre: se escribe solo, poco después de cada cambio.
func TestTheDraftIsWrittenShortlyAfterAChange(t *testing.T) {
	r := newRoot(t)
	b := startHub(t, r, "ana")
	b.edit("Al vuelo")
	took := waitFor(t, "borrador", func() bool { return len(draftFiles(t, r)) == 1 })
	t.Log("en disco a los", took)
	if took > time.Second {
		t.Error("tarda demasiado", took)
	}
	other := startHub(t, r, "ana").must("strategy.open", nil)
	if !other.Dirty || names(other) != "Al vuelo" {
		t.Fatal(names(other), other.Dirty)
	}
}

func TestSavingOrDiscardingRemovesTheDraft(t *testing.T) {
	for _, method := range []string{"strategy.save", "strategy.discard"} {
		r := newRoot(t)
		b := startHub(t, r, "ana")
		edited := b.edit("Temporal")
		waitFor(t, "borrador", func() bool { return len(draftFiles(t, r)) == 1 })
		b.must(method, &revisionParams{Revision: edited.Revision})
		b.close()
		if len(draftFiles(t, r)) != 0 {
			t.Error(method, "deja el borrador")
		}
		if got := startHub(t, r, "ana").must("strategy.open", nil); got.Dirty {
			t.Error(method, "vuelve sin guardar")
		}
	}
}

func TestAnotherPersonNeitherSeesNorRemovesTheDraft(t *testing.T) {
	r := newRoot(t)
	ana := startHub(t, r, "ana")
	ana.edit("De Ana")
	ana.close()
	eva := startHub(t, r, "eva")
	if got := eva.must("strategy.open", nil); got.Dirty || names(got) != "" {
		t.Fatal("Eva ve el borrador de Ana", names(got))
	}
	edited := eva.edit("De Eva")
	eva.must("strategy.discard", &revisionParams{Revision: edited.Revision})
	eva.close()
	if got := startHub(t, r, "ana").must("strategy.open", nil); !got.Dirty || names(got) != "De Ana" {
		t.Fatal("Ana lo ha perdido", names(got))
	}
}

// Cambiar de persona dentro de la misma ejecución, y volver.
func TestTheDraftFollowsThePersonInOneRun(t *testing.T) {
	r := newRoot(t)
	b := startHub(t, r, "ana")
	b.edit("De Ana")
	change := func(generation, person string) {
		b.h.status.AccountGeneration, b.h.status.Person = &generation, person
	}
	change("account-b", "eva")
	if got := b.must("strategy.open", nil); names(got) != "" {
		t.Fatal("Eva ve el borrador", names(got))
	}
	change("account-c", "ana")
	if got := b.must("strategy.open", nil); !got.Dirty || names(got) != "De Ana" {
		t.Fatal("Ana no lo recupera", names(got))
	}
}

func TestADocumentChangedOutsideIsAConflictAndNobodyChooses(t *testing.T) {
	for name, outside := range map[string]func(root){
		"cambiado": func(r root) { r.write(primaryName, document(t, "2.1.0", "event-1", "event-2")) },
		"borrado":  func(r root) { _ = os.Remove(r.primary()) },
	} {
		r := newRoot(t)
		r.write(primaryName, document(t, "2.1.0", "event-1"))
		first := startHub(t, r, "ana")
		left := first.edit("Mío")
		first.close()
		outside(r)
		theirs, _ := os.ReadFile(r.primary())
		b := startHub(t, r, "ana")
		got := b.must("strategy.open", nil)
		if !got.Dirty || names(got) != names(left) {
			t.Fatal(name, "no vuelve el borrador", names(got))
		}
		if _, err := b.send("strategy.save", &revisionParams{Revision: got.Revision}); !errors.Is(err, conflictError) {
			t.Fatal(name, "sin conflicto", err)
		}
		if now, _ := os.ReadFile(r.primary()); string(now) != string(theirs) {
			t.Fatal(name, "se pisa lo de fuera")
		}
		// El conflicto no borra el borrador.
		b.close()
		if len(draftFiles(t, r)) != 1 {
			t.Fatal(name, "se perdió el borrador")
		}
	}
}

func TestTheDraftKeepsItsChosenFile(t *testing.T) {
	r, away := newRoot(t), newRoot(t)
	r.write(primaryName, document(t, "2.1.0", "event-1"))
	away.write("equipo.json", document(t, "2.1.0", "event-2"))
	b := startHub(t, r, "ana")
	opened := b.must("strategy.open", nil)
	must[view](t)(chooseFile(b.m.state, modeOpen, away.file("equipo.json")))
	fields := eventFields()
	fields.Name = "En equipo"
	edited := b.must("strategy.create", &createParams{Revision: b.must("strategy.view", nil).Revision, Fields: withCapacity(fields)})
	if edited.Revision == opened.Revision {
		t.Fatal("no se editó")
	}
	b.close()
	after := startHub(t, r, "ana")
	got := after.must("strategy.open", nil)
	if !got.Dirty || got.File == nil || got.File.Name != "equipo.json" || got.Revision != edited.Revision {
		t.Fatalf("%+v", got.File)
	}
	after.must("strategy.save", &revisionParams{Revision: got.Revision})
	if !strings.Contains(string(away.read("equipo.json")), "En equipo") {
		t.Fatal("no se guardó en su archivo")
	}
	for name := range away.listing() {
		if name != "equipo.json" {
			t.Error("queda junto al archivo de la persona:", name)
		}
	}
}

func withCapacity(f Fields) Fields {
	f.FuelCapacityLiters = "82"
	return f
}

func TestAnUnusableDraftIsSetAsideAndStrategyOpens(t *testing.T) {
	for name, spoil := range map[string]func(data []byte) []byte{
		"dañado":       func(data []byte) []byte { return data[:len(data)-7] },
		"sin cabecera": func([]byte) []byte { return []byte("{ damaged") },
		"otra versión": func(data []byte) []byte {
			return []byte(strings.Replace(string(data), `"version":1`, `"version":2`, 1))
		},
		"demasiado": func(data []byte) []byte { return append(data, make([]byte, draftLimit)...) },
	} {
		r := newRoot(t)
		first := startHub(t, r, "ana")
		first.edit("Roto")
		first.close()
		path := draftFiles(t, r)[0]
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		spoiled := spoil(data)
		if err := os.WriteFile(path, spoiled, 0o600); err != nil {
			t.Fatal(err)
		}
		got := startHub(t, r, "ana").must("strategy.open", nil)
		if got.Dirty || names(got) != "" || len(draftFiles(t, r)) != 0 {
			t.Error(name, got.Dirty, names(got), draftFiles(t, r))
		}
		kept, _ := filepath.Glob(path + ".*.invalid")
		reasons, _ := filepath.Glob(path + ".*.invalid.motivo.txt")
		if len(kept) != 1 || len(reasons) != 1 {
			t.Error(name, "no se aparta", kept, reasons)
		}
	}
}

func TestAFailedDraftWriteBothersNobody(t *testing.T) {
	r := newRoot(t)
	b := startHub(t, r, "ana")
	// Donde iría el borrador hay una carpeta.
	if err := os.Mkdir(b.m.state.draft.writer.path("ana"), 0o755); err != nil {
		t.Fatal(err)
	}
	edited := b.edit("Sigue")
	b.must("strategy.view", nil)
	b.must("strategy.save", &revisionParams{Revision: edited.Revision})
	b.close()
}

// Con el archivo ocupado más de lo que aguanta un guardado, la última edición
// entra en cuanto lo sueltan, sin otro cambio que la empuje.
func TestADraftHeldByAnotherProgramIsWrittenLater(t *testing.T) {
	r := newRoot(t)
	b := startHub(t, r, "ana")
	edited := b.edit("Primera")
	path := b.m.state.draft.writer.path("ana")
	holds := func(text string) bool {
		data, err := files.ReadOptional(path, draftLimit)
		return err == nil && strings.Contains(string(data), text)
	}
	waitFor(t, "primera edición", func() bool { return holds("Primera") })
	holder, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	fields := eventFields()
	fields.Name, fields.FuelCapacityLiters = "Segunda", "82"
	event := edited.Events[0]
	b.must("strategy.confirm", &confirmParams{event.ID, event.Strategies[0].ID, edited.Revision, fields, nil})
	time.Sleep(draftDelay + 900*time.Millisecond)
	if err := holder.Close(); err != nil {
		t.Fatal(err)
	}
	t.Log("en disco a los", waitFor(t, "segunda edición", func() bool { return holds("Segunda") }))
}

func TestDraftsAreKeptForAFewPeople(t *testing.T) {
	r := newRoot(t)
	for i := range draftPeople + 2 {
		b := startHub(t, r, fmt.Sprint("person-", i))
		b.edit("Mío")
		b.close()
		path := b.m.state.draft.writer.path(fmt.Sprint("person-", i))
		at := time.Unix(int64(1_700_000_000+i), 0)
		if err := os.Chtimes(path, at, at); err != nil {
			t.Fatal(err)
		}
	}
	if got := len(draftFiles(t, r)); got != draftPeople {
		t.Fatal(got)
	}
	if got := startHub(t, r, fmt.Sprint("person-", draftPeople+1)).must("strategy.open", nil); !got.Dirty {
		t.Fatal("se quitó el último")
	}
}

// Sin saber quién es, ni se guarda aparte ni se enseña nada de nadie.
func TestNoPersonNoDraft(t *testing.T) {
	r := newRoot(t)
	b := startHub(t, r, "")
	b.edit("Anónimo")
	b.close()
	if len(draftFiles(t, r)) != 0 {
		t.Fatal(draftFiles(t, r))
	}
}

// Una estrategia grande no frena la sesión: quien escribe es otra goroutine.
func TestALargeDraftDoesNotSlowTheSession(t *testing.T) {
	r := newRoot(t)
	big := document(t, "2.1.0", "event-1")
	padding := `{"notes":"` + strings.Repeat("x", 8<<20) + `",`
	r.write(primaryName, []byte(padding+string(big[1:])))
	b := startHub(t, r, "ana")
	b.edit("Grande")
	var slowest time.Duration
	for range 50 {
		start := time.Now()
		b.m.state.keep()
		slowest = max(slowest, time.Since(start))
	}
	// Un cambio nuevo: lo que cuesta encolarlo.
	b.m.state.draft.last = draftKey{}
	start := time.Now()
	b.m.state.keep()
	enqueued := time.Since(start)
	written := waitFor(t, "borrador grande", func() bool {
		info, err := os.Stat(b.m.state.draft.writer.path("ana"))
		return err == nil && info.Size() > 8<<20
	})
	t.Logf("8 MiB: repaso sin cambios %v, encolar %v, en disco a los %v", slowest, enqueued, written)
	if slowest > 5*time.Millisecond || enqueued > 5*time.Millisecond {
		t.Error("frena la sesión", slowest, enqueued)
	}
}
