package strategy

// Porta strategy_tests.rs.

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"vantare/core/internal/hubhost/module"
	core "vantare/core/internal/strategy"
)

// lockFile toma el cerrojo de escritura como lo haría otro Hub.
func lockFile(t testing.TB, path string) func() {
	t.Helper()
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o666)
	if err != nil {
		t.Fatal(err)
	}
	var overlapped windows.Overlapped
	if err := windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK, 0, ^uint32(0), ^uint32(0), &overlapped); err != nil {
		t.Fatal(err)
	}
	return func() { _ = f.Close() }
}

func TestOpenIsReadOnly(t *testing.T) {
	r := newRoot(t)
	s := r.state()
	v := must[view](t)(s.open())
	if v.State != stateEmpty || v.Revision != hash(nil) || len(r.listing()) != 0 {
		t.Fatalf("%+v %v", v, r.listing())
	}
	bytesNow := []byte(`{"contractVersion":"strategy.v2","schemaVersion":"2.1.0","generatedAt":"2026-11-18T00:00:00Z","events":[]}`)
	r.write(primaryName, bytesNow)
	if v = must[view](t)(s.open()); v.State != stateEmpty || v.Revision != hash(bytesNow) || !bytes.Equal(r.read(primaryName), bytesNow) {
		t.Fatalf("%+v", v)
	}
}

func TestSelectChangesOnlyTheTwoSpans(t *testing.T) {
	for _, schema := range []string{"2.0.0", "2.1.0", "2.2.0"} {
		r := newRoot(t)
		before := document(t, schema, "event-1", "event-2")
		r.write(primaryName, before)
		s := r.state()
		v := must[view](t)(s.open())
		if v.State != stateReady {
			t.Fatal(v.State)
		}
		v = must[view](t)(s.selectStrategy("event-2", "variant-2", v.Revision))
		if activeEvent(v) != "event-2" || *v.ActiveStrategyID != "variant-2" || v.Dirty {
			t.Fatalf("%+v", v)
		}
		want := strings.Replace(string(before), `"activeEventId":"event-1"`, `"activeEventId":"event-2"`, 1)
		at := strings.LastIndex(want, `"activeStrategyId":"variant-1"`)
		want = want[:at] + strings.Replace(want[at:], "variant-1", "variant-2", 1)
		if got := string(r.read(primaryName)); got != want {
			t.Fatalf("%s:\n%s", schema, got)
		}
	}
}

func TestCorruptIsKeptAndForeignIsProtected(t *testing.T) {
	r := newRoot(t)
	s := r.state()
	corrupt := []byte("{ damaged")
	r.write(primaryName, corrupt)
	v := must[view](t)(s.open())
	if v.State != stateRecovered || v.Revision != hash(corrupt) || !bytes.Equal(r.read(primaryName+".invalid"), corrupt) ||
		!bytes.Equal(r.read(primaryName), corrupt) {
		t.Fatalf("%+v", v)
	}
	for name, foreign := range map[string][]byte{
		"esquema futuro":  document(t, "9.0.0", "event-1"),
		"contrato futuro": bytes.Replace(document(t, "2.0.0", "event-1"), []byte("strategy.v2"), []byte("strategy.v3"), 1),
		"demasiado":       bytes.Repeat([]byte(" "), core.MaxBytes+1),
	} {
		r.write(primaryName, foreign)
		v = must[view](t)(s.open())
		if v.State != stateProtected {
			t.Fatal(name, v.State)
		}
		_, err := s.selectStrategy("event-1", "variant-1", v.Revision)
		wantError(t, err, module.ErrProtected)
		_, err = s.create(&createParams{Revision: v.Revision, Fields: eventFields()}, now)
		wantError(t, err, module.ErrProtected)
		_, err = s.save(v.Revision)
		wantError(t, err, module.ErrProtected)
		if !bytes.Equal(r.read(primaryName), foreign) {
			t.Fatal(name, "sobrescrito")
		}
	}
}

// Un adaptador que copie como dañado un original futuro no permite pisarlo: el
// módulo no lo da por observado.
func TestForeignIsNeverObserved(t *testing.T) {
	r := newRoot(t)
	r.write(primaryName, document(t, "9.0.0", "event-1"))
	s := newState(naiveFiles{}, r.dir)
	v := must[view](t)(s.open())
	if v.State != stateProtected || s.observed != nil {
		t.Fatal(v.State)
	}
}

// naiveFiles devuelve observado aunque la lectura diga que no es compatible.
type naiveFiles struct{ diskFiles }

func (n naiveFiles) Open(path string, limit int64, parse func([]byte) error) ([]byte, string) {
	data, err := n.ReadOptional(path, limit)
	if err != nil || data == nil {
		return nil, ""
	}
	if err := parse(data); err != nil {
		return data, err.Error()
	}
	return data, ""
}

func legacy(version, drafts string) string {
	payload := `{"repositoryVersion":"` + version + `","hashAlgorithm":"sha256:strategy-repository-json-v1","generation":7,"drafts":[` +
		drafts + `],"revisions":[]}`
	return payload[:len(payload)-1] + `,"contentHash":"` + hash([]byte(payload)) + `"}`
}

const legacyRepository = "strategy-repository.json"

const emptyDraft = `{"contractVersion":"strategy.v2","schemaVersion":"2.1.0","generatedAt":"2026-11-18T00:00:00Z","events":[]}`

func TestImportsOnlyTheLastLegacyDraft(t *testing.T) {
	older := strings.Replace(emptyDraft, "2.1.0", "2.0.0", 1)
	for _, version := range []string{"strategy.repository.v1", "strategy.repository.v2"} {
		r := newRoot(t)
		source := legacy(version, older+","+emptyDraft)
		r.write(legacyRepository, []byte(source))
		past := time.Unix(1_000_000_000, 0)
		if err := os.Chtimes(r.file(legacyRepository), past, past); err != nil {
			t.Fatal(err)
		}
		if v := must[view](t)(r.state().open()); v.State != stateImportedLegacy {
			t.Fatal(v.State)
		}
		info, err := os.Stat(r.file(legacyRepository))
		if err != nil || !info.ModTime().Equal(past) || string(r.read(legacyRepository)) != source ||
			string(r.read(primaryName)) != emptyDraft {
			t.Fatal("el repositorio antiguo se tocó o el primario no es el borrador")
		}
		r.write(legacyRepository, []byte("unreadable JSON"))
		if v := must[view](t)(r.state().open()); v.State != stateEmpty || string(r.read(primaryName)) != emptyDraft {
			t.Fatal(v.State)
		}
	}
}

// Un repositorio antiguo que no sirve se aparta con su motivo: Estrategia abre
// vacía, avisando, sin crear el primario y sin tocar el original.
func TestSetsABrokenLegacyAside(t *testing.T) {
	valid := legacy("strategy.repository.v2", emptyDraft)
	at := strings.LastIndex(valid, `"contentHash":"`)
	for _, source := range []string{
		valid[:at] + `"contentHash":"` + strings.Repeat("0", 64) + `"}`,
		strings.Replace(valid, `"generation":7`, `"generation":7,"generation":7`, 1),
		legacy("strategy.repository.v3", emptyDraft),
		legacy("strategy.repository.v2", `{"contractVersion":"strategy.v2"}`),
	} {
		r := newRoot(t)
		r.write(legacyRepository, []byte(source))
		s := r.state()
		if v := must[view](t)(s.open()); v.State != stateRecovered || len(v.Events) != 0 {
			t.Fatal(v.State)
		}
		copy := "strategy-invalid-" + hash([]byte(source))[:16] + ".json.invalid"
		got := r.listing()
		if got[legacyRepository] != source || got[copy] != source || got[copy+".motivo.txt"] == "" || got[primaryName] != "" {
			t.Fatal(keys(got))
		}
		if v := must[view](t)(r.state().open()); v.State != stateRecovered {
			t.Fatal("la segunda apertura", v.State)
		}
	}
}

func TestImportBusyAndUnreadableImportKeepTheOpenDocument(t *testing.T) {
	r := newRoot(t)
	source := legacy("strategy.repository.v2", emptyDraft)
	r.write(legacyRepository, []byte(source))
	release := lockFile(t, r.primary()+".lock")
	s := r.state()
	_, err := s.open()
	wantError(t, err, module.ErrBusy)
	_, err = s.viewOpened()
	wantError(t, err, module.ErrDenied)
	release()
	if v := must[view](t)(s.open()); v.State != stateImportedLegacy || string(r.read(legacyRepository)) != source {
		t.Fatal(v.State)
	}

	r = newRoot(t)
	s, before := opened(t, r)
	if err := os.Remove(r.primary()); err != nil {
		t.Fatal(err)
	}
	// Una carpeta con ese nombre no se puede leer: no es un documento dañado.
	if err := os.Mkdir(r.file(legacyRepository), 0o755); err != nil {
		t.Fatal(err)
	}
	_, err = s.open()
	wantError(t, err, errImportFailed)
	if !sameJSON(t, must[view](t)(s.viewOpened()), before) {
		t.Fatal("cambió la vista")
	}
}

func TestTwoHubs(t *testing.T) {
	r := newRoot(t)
	r.write(primaryName, document(t, "2.1.0", "event-1", "event-2"))
	a, b := r.state(), r.state()
	r0 := must[view](t)(a.open())
	must[view](t)(b.open())
	winner := must[view](t)(a.selectStrategy("event-2", "variant-2", r0.Revision))
	durable := r.read(primaryName)
	_, err := b.selectStrategy("event-1", "variant-2", r0.Revision)
	wantError(t, err, conflictError)
	current := err.(*module.Error).Data.(conflictData)
	if !sameJSON(t, current.Current, winner) || !bytes.Equal(r.read(primaryName), durable) {
		t.Fatal("conflicto")
	}
	wire, err := marshal(current)
	if err != nil || bytes.Contains(wire, []byte("PRIVATE")) {
		t.Fatal(string(wire), err)
	}
	if v := must[view](t)(b.selectStrategy("event-1", "variant-2", winner.Revision)); activeEvent(v) != "event-1" {
		t.Fatal(v)
	}

	// El primer guardado en conflicto conserva el ganador y el borrador perdedor.
	r = newRoot(t)
	a, b = r.state(), r.state()
	must[view](t)(a.open())
	must[view](t)(b.open())
	aDraft, bDraft := makeDirty(t, a), must[view](t)(b.create(&createParams{Revision: hash(nil), Fields: eventFields()}, now))
	winner = must[view](t)(a.save(aDraft.Revision))
	durable = r.read(primaryName)
	_, err = b.save(bDraft.Revision)
	wantError(t, err, conflictError)
	if !sameJSON(t, b.view(), bDraft) || !bytes.Equal(r.read(primaryName), durable) {
		t.Fatal("se perdió algo")
	}
	if !sameJSON(t, must[view](t)(b.discard(bDraft.Revision)), winner) {
		t.Fatal("discard")
	}
}

func TestInvalidSelectionAndBusyWriterKeepEverything(t *testing.T) {
	r := newRoot(t)
	bytesNow := document(t, "2.1.0", "event-1", "event-2")
	r.write(primaryName, bytesNow)
	s := r.state()
	before := must[view](t)(s.open())
	for _, c := range [][2]string{{"missing", "variant-1"}, {"event-1", "missing"}, {"../event-2", "variant-1"}, {"", "variant-1"}} {
		_, err := s.selectStrategy(c[0], c[1], before.Revision)
		wantError(t, err, module.ErrRejected)
	}
	release := lockFile(t, r.primary()+".lock")
	_, err := s.selectStrategy("event-2", "variant-1", before.Revision)
	wantError(t, err, module.ErrBusy)
	if !sameJSON(t, s.view(), before) || !bytes.Equal(r.read(primaryName), bytesNow) {
		t.Fatal("cambió")
	}
	draft := makeDirty(t, s)
	_, err = s.save(draft.Revision)
	wantError(t, err, module.ErrBusy)
	if !sameJSON(t, s.view(), draft) || !bytes.Equal(r.read(primaryName), bytesNow) {
		t.Fatal("cambió")
	}
	release()
	if v := must[view](t)(s.save(draft.Revision)); v.Dirty {
		t.Fatal("sigue sucio")
	}
}

func TestCreateIsAtomicAndTheFirstSaveCreatesThePrimary(t *testing.T) {
	r := newRoot(t)
	s := r.state()
	_, err := s.viewOpened()
	wantError(t, err, module.ErrDenied)
	empty := must[view](t)(s.open())
	nameless := eventFields()
	nameless.Name = ""
	_, err = s.create(&createParams{Revision: empty.Revision, Fields: nameless}, now)
	wantError(t, err, module.ErrRejected)
	if !sameJSON(t, s.view(), empty) {
		t.Fatal("cambió")
	}
	form := eventFields()
	form.Team, form.VariantNote, form.VariantMode, form.FuelCapacityLiters = "Local team", "Reviewed", "wet", "82"
	pace, consumption := "90.472", "1.83"
	draft := must[view](t)(s.create(&createParams{Revision: empty.Revision, Fields: form,
		BasePaceSeconds: &pace, FuelPerLapLiters: &consumption}, now))
	if !draft.Dirty || draft.Revision == empty.Revision || activeEvent(draft) != "native-event-1" || len(r.listing()) != 0 {
		t.Fatalf("%+v", draft)
	}
	_, err = s.open()
	wantError(t, err, errDirty)
	_, err = s.create(&createParams{Revision: draft.Revision, Fields: form}, now)
	wantError(t, err, errDirty)
	_, err = s.selectStrategy("native-event-1", "variant-1", draft.Revision)
	wantError(t, err, errDirty)
	saved := must[view](t)(s.save(draft.Revision))
	if saved.Dirty || !sameJSON(t, must[view](t)(r.state().open()), saved) {
		t.Fatalf("%+v", saved)
	}
	doc, err := core.ParseDocument(r.read(primaryName))
	if err != nil {
		t.Fatal(err)
	}
	for pointer, want := range map[string]any{
		"/events/0/drivers/0/ini/value": "PI", "/events/0/team/value": "Local team",
		"/events/0/strategies/0/mode/value": "wet", "/events/0/strategies/0/note/value": "Reviewed",
		"/events/0/planningInputs/overrides/fuel_per_lap_liters/value": core.F64(1.83),
		"/generatedAt": "2026-11-19T18:42:00+00:00",
	} {
		if got, _ := doc.Pointer(pointer); got != want {
			t.Error(pointer, got)
		}
	}
}

func TestConfirmKeepsUnknownBytesAndDiscardReloads(t *testing.T) {
	r := newRoot(t)
	r.write(primaryName, document(t, "2.1.0", "event-1", "event-2"))
	s := r.state()
	before := must[view](t)(s.open())
	form := eventFields()
	form.Name, form.VariantMode = "Edited", "invalid"
	params := &confirmParams{"event-1", "variant-1", before.Revision, form, nil}
	_, err := s.confirm(params)
	wantError(t, err, errInvalidInput(nil))
	if !sameJSON(t, s.view(), before) {
		t.Fatal("cambió")
	}
	params.Fields.VariantMode = "dry"
	draft := must[view](t)(s.confirm(params))
	if !draft.Dirty {
		t.Fatal("limpio")
	}
	// Con cambios pendientes no se confirma otro evento.
	_, err = s.confirm(&confirmParams{"event-2", "variant-1", draft.Revision, form, nil})
	wantError(t, err, errDirty)
	_, err = s.discard(before.Revision)
	wantError(t, err, conflictError)
	if !sameJSON(t, s.view(), draft) || !sameJSON(t, must[view](t)(s.discard(draft.Revision)), before) {
		t.Fatal("discard")
	}
	must[view](t)(s.save(must[view](t)(s.confirm(params)).Revision))
	if !bytes.Contains(r.read(primaryName), []byte(`"future": { "gain": 1.2300, "path": "PRIVATE/test" }`)) {
		t.Fatal("se perdió lo desconocido")
	}
}

func TestOutOfRangeTextIsNeitherLostNorQuarantined(t *testing.T) {
	long := strings.Repeat("é", 257)
	valid := string(document(t, "2.1.0", "event-1"))
	r := newRoot(t)
	s := r.state()
	for _, invalid := range []string{
		strings.ReplaceAll(valid, "Practice", long),
		strings.ReplaceAll(valid, "event-1", strings.Repeat("e", 257)),
		strings.ReplaceAll(valid, "variant-1", strings.Repeat("v", 257)),
	} {
		r.write(primaryName, []byte(invalid))
		_, err := s.open()
		wantError(t, err, errInvalidText)
		v := must[view](t)(s.viewOpened())
		if v.State != stateProtected || v.Revision != hash([]byte(invalid)) || len(v.Events) != 0 || v.Dirty {
			t.Fatalf("%+v", v)
		}
		if got := r.listing(); got[primaryName] != invalid || got[primaryName+".invalid"] != "" {
			t.Fatal(keys(got))
		}
	}
	if err := os.Remove(r.primary()); err != nil {
		t.Fatal(err)
	}
	empty := must[view](t)(s.open())
	fields := eventFields()
	fields.Name = long
	_, err := s.create(&createParams{Revision: empty.Revision, Fields: fields}, now)
	wantError(t, err, errInvalidText)
}

func TestControlCharactersAndInvalidCreationChangeNothing(t *testing.T) {
	r := newRoot(t)
	s, before := opened(t, r)
	bytesNow := r.read(primaryName)
	note := eventFields()
	note.VariantNote = "one\ntwo"
	_, err := s.confirm(&confirmParams{"event-1", "variant-1", before.Revision, note, nil})
	wantError(t, err, errInvalidText)
	tab, carriage := "90.472\t", "1.83\r"
	for _, p := range []createParams{{BasePaceSeconds: &tab}, {FuelPerLapLiters: &carriage}} {
		p.Revision, p.Fields = before.Revision, eventFields()
		_, err = s.create(&p, now)
		wantError(t, err, errInvalidText)
	}
	zero, negative := "0", "-2"
	with := func(change func(*Fields)) createParams {
		f := eventFields()
		change(&f)
		return createParams{Revision: before.Revision, Fields: f}
	}
	for i, p := range []createParams{
		with(func(f *Fields) { f.Name = "" }),
		with(func(f *Fields) { f.DurationMinutes = "0" }),
		with(func(f *Fields) { f.DurationMinutes = "2.5" }),
		with(func(f *Fields) { f.FuelCapacityLiters = "-1" }),
		with(func(f *Fields) { f.PitTransitSeconds = "NaN" }),
		{Revision: before.Revision, Fields: eventFields(), BasePaceSeconds: &zero},
		{Revision: before.Revision, Fields: eventFields(), FuelPerLapLiters: &negative},
		with(func(f *Fields) { f.StartAt = "2026-09-30 17:00" }),
	} {
		_, err = s.create(&p, now)
		if e, ok := err.(*module.Error); !ok || e.Kind != module.ErrRejected.Kind {
			t.Error(i, err)
		}
		if !sameJSON(t, s.view(), before) || !bytes.Equal(r.read(primaryName), bytesNow) {
			t.Fatal(i, "cambió")
		}
	}
}

func crowded(t testing.TB, events int) core.Document {
	t.Helper()
	doc, err := core.EmptyDocument(nowText)
	if err != nil {
		t.Fatal(err)
	}
	for i := range events {
		if err := doc.AppendEvent(core.NewEvent("event-"+strings.Repeat("x", i), "Practice", 90, 90, 18)); err != nil {
			t.Fatal(err)
		}
	}
	return doc
}

func TestCollectionLimits(t *testing.T) {
	r := newRoot(t)
	full := crowded(t, eventLimit)
	r.write(primaryName, full.Bytes())
	s := r.state()
	v := must[view](t)(s.open())
	_, err := s.create(&createParams{Revision: v.Revision, Fields: eventFields()}, now)
	wantError(t, err, errInvalidText)
	if !sameJSON(t, s.view(), v) || !bytes.Equal(r.read(primaryName), full.Bytes()) {
		t.Fatal("cambió")
	}
	// Una colección por encima del límite queda protegida, no en cuarentena.
	over := crowded(t, eventLimit+1)
	r.write(primaryName, over.Bytes())
	_, err = s.open()
	wantError(t, err, module.ErrProtected)
	if v = s.view(); v.State != stateProtected || r.listing()[primaryName+".invalid"] != "" {
		t.Fatal(v.State)
	}
	// Desde un archivo elegido es un error y el documento se queda.
	r = newRoot(t)
	s, before := opened(t, r)
	r.write("big.json", over.Bytes())
	_, err = chooseFile(s, modeOpen, r.file("big.json"))
	wantError(t, err, module.ErrProtected)
	if !sameJSON(t, s.view(), before) {
		t.Fatal("cambió")
	}
	// Un borrador antiguo por encima del límite se aparta con su motivo: no crea
	// el primario y Estrategia abre.
	r = newRoot(t)
	var compact bytes.Buffer
	if err := json.Compact(&compact, over.Bytes()); err != nil {
		t.Fatal(err)
	}
	r.write(legacyRepository, []byte(legacy("strategy.repository.v2", compact.String())))
	s = r.state()
	if v = must[view](t)(s.open()); v.State != stateRecovered || len(v.Events) != 0 {
		t.Fatal(v.State)
	}
	if got := r.listing(); len(got) < 3 || got[primaryName] != "" {
		t.Fatal(keys(got))
	}
	reasons, err := filepath.Glob(r.file("strategy-invalid-*.motivo.txt"))
	if err != nil || len(reasons) != 1 {
		t.Fatal("sin motivo", err)
	}
}

// Cambiar de cuenta cancela el cálculo y no publica su documento; renovar la
// misma no toca ni el borrador ni el cálculo.
func TestAccountChangesAndRunningCalculation(t *testing.T) {
	for _, switches := range []bool{true, false} {
		r := newRoot(t)
		r.write(primaryName, document(t, "2.1.0", "event-1"))
		s := r.state()
		a, b := "account-a", "account-b"
		s.observe(&a, "", true)
		saved := must[view](t)(s.open())
		draft := saved
		if !switches {
			draft = makeDirty(t, s)
		}
		release, cancelled := make(chan struct{}), make(chan bool, 1)
		if err := s.calc.start(func(ctx context.Context) outcome {
			<-release
			cancelled <- ctx.Err() != nil
			doc := crowded(t, 1)
			return outcome{doc: &doc, view: planView{State: planUncalculated}}
		}); err != nil {
			t.Fatal(err)
		}
		if s.view().Plan.State != planCalculating {
			t.Fatal("sin cálculo")
		}
		running := s.view()
		if switches {
			s.observe(&b, "", true)
			_, err := s.viewOpened()
			wantError(t, err, module.ErrDenied)
		} else {
			// La identidad y el acceso se releen en una renovación.
			if s.observe(&a, "", false) || s.observe(nil, "", true) || s.observe(nil, "", false) || !s.observe(&a, "", true) {
				t.Fatal("observe")
			}
			if !sameJSON(t, must[view](t)(s.viewOpened()), running) || running.Revision != draft.Revision || !running.Dirty {
				t.Fatal("se perdió el borrador")
			}
		}
		close(release)
		applied := false
		out, ok := <-s.calc.worker.done
		if doc := s.calc.finish(out, ok); doc != nil {
			applied = true
		}
		if <-cancelled != switches || applied == switches {
			t.Fatal("cancelación", switches)
		}
		if switches && (!sameJSON(t, must[view](t)(s.open()), saved) || !bytes.Equal(r.read(primaryName), document(t, "2.1.0", "event-1"))) {
			t.Fatal("el documento privado salió")
		}
	}
}

// Otro Hub crea el primario mientras se importa el borrador antiguo: vale el suyo.
func TestALostImportRaceReadsTheWinner(t *testing.T) {
	r := newRoot(t)
	r.write(legacyRepository, []byte(legacy("strategy.repository.v2", emptyDraft)))
	theirs := document(t, "2.1.0", "event-5")
	r.write(primaryName, theirs)
	s := r.state()
	if err := s.importLegacy(); err != nil {
		t.Fatal(err)
	}
	if s.status != stateReady || !bytes.Equal(s.observed, theirs) {
		t.Fatal(s.status)
	}
}
