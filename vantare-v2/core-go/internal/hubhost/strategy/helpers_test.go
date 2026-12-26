package strategy

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/ipc/files"
	core "vantare/core/internal/strategy"
)

// diskFiles es module.Files sobre el escritor real (cerrojos, atómico y
// cuarentena): las pruebas ejercitan el mismo disco que Rust.
type diskFiles struct{}

func fileError(err error) error {
	if err == nil {
		return nil
	}
	switch files.KindOf(err) {
	case files.Busy:
		return module.ErrFileBusy
	case files.Conflict:
		return module.ErrFileConflict
	case files.InvalidInput:
		return module.ErrFileInvalid
	}
	return err
}

func (diskFiles) ReadOptional(path string, limit int64) ([]byte, error) {
	data, err := files.ReadOptional(path, uint64(limit))
	return data, fileError(err)
}

func (diskFiles) Save(path string, data, expected []byte, o module.SaveOptions) error {
	return fileError(files.Save(path, data, files.Observed(expected),
		files.Options{Limit: uint64(o.Limit), Backup: o.Backup, SiblingBase: o.LockBase}))
}

func (diskFiles) Open(path string, limit int64, parse func([]byte) error) ([]byte, string) {
	none := func() struct{} { return struct{}{} }
	doc := files.OpenOrQuarantine(path, files.Options{Limit: uint64(limit)}, func(data []byte) (struct{}, error) {
		err := parse(data)
		if errors.Is(err, module.ErrFileUnsupported) {
			err = files.UnsupportedError{Message: err.Error()}
		}
		return struct{}{}, err
	}, none)
	return doc.Observed, doc.Warning
}

var now = time.Date(2026, 11, 19, 18, 42, 0, 0, time.UTC)

const nowText = "2026-11-19T18:42:00Z"

// pickID es un id del proceso principal.
const pickID = 0x8000_0007

type root struct {
	t   testing.TB
	dir string
}

// newRoot es una carpeta escrita como la daría el diálogo: sin nombres cortos ni
// enlaces.
func newRoot(t testing.TB) root {
	t.Helper()
	dir, err := canonical(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return root{t, dir[len(`\\?\`):]}
}

func (r root) file(name string) string { return filepath.Join(r.dir, name) }
func (r root) primary() string         { return r.file(primaryName) }
func (r root) state() *state {
	s := newState(diskFiles{}, r.dir)
	r.t.Cleanup(s.calc.close)
	return s
}

func (r root) write(name string, data []byte) {
	r.t.Helper()
	if err := os.WriteFile(r.file(name), data, 0o666); err != nil {
		r.t.Fatal(err)
	}
}

func (r root) read(name string) []byte {
	r.t.Helper()
	data, err := os.ReadFile(r.file(name))
	if err != nil {
		r.t.Fatal(err)
	}
	return data
}

// listing son las entradas de la carpeta con sus bytes ("<dir>" en las carpetas).
func (r root) listing() map[string]string {
	r.t.Helper()
	entries, err := os.ReadDir(r.dir)
	if err != nil {
		r.t.Fatal(err)
	}
	out := map[string]string{}
	for _, e := range entries {
		if e.IsDir() {
			out[e.Name()] = "<dir>"
		} else {
			out[e.Name()] = string(r.read(e.Name()))
		}
	}
	return out
}

// must falla la prueba si la orden falla.
func must[T any](t testing.TB) func(T, error) T {
	return func(v T, err error) T {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
}

// wantError exige el rechazo de esa clase.
func wantError(t testing.TB, err error, want *module.Error) {
	t.Helper()
	var got *module.Error
	if !errors.As(err, &got) || got.Kind != want.Kind {
		t.Fatalf("error = %v, quiero %s", err, want.Kind)
	}
}

// eventFields y eventInputs: 24 vueltas con un depósito de doce, varias paradas
// y demostrado en milisegundos.
func eventFields() Fields {
	return Fields{
		Name: "Fuji", DurationMinutes: "90", FuelCapacityLiters: "12", PitTransitSeconds: "25", Track: "Fuji",
		Class: "GT3", VariantName: "Base", VariantMode: "dry", DriverName: "Pilot", DriverInitials: "PI",
	}
}

func eventInputs() SolverFields {
	return SolverFields{
		BasePaceSeconds: "90.5", FuelPerLapLiters: "1.83", RaceLaps: "24", VECapacityPercent: "0",
		VEPerLapPercent: "0", TyreLifeLaps: "60", DegradationSeconds: "0", RefuelRate: "4", VERate: "2.5",
		TyreServiceSeconds: "30", FormationSeconds: "0", FuelStep: "1", VEStep: "1", ReserveLaps: "0",
		ServiceMode: "parallel",
	}
}

func eventForm(change ...func(*ComputeForm)) ComputeForm {
	form := ComputeForm{eventFields(), eventInputs()}
	for _, c := range change {
		c(&form)
	}
	return form
}

// join espera al cálculo en curso y lo aplica.
func join(s *state) {
	if s.calc.worker == nil {
		return
	}
	out, ok := <-s.calc.worker.done
	if doc := s.calc.finish(out, ok); doc != nil {
		s.apply(doc)
	}
}

func activeParams(s *state) (string, string, string) {
	v := s.view()
	return *v.ActiveEventID, *v.ActiveStrategyID, v.Revision
}

func computeForm(t testing.TB, s *state, form ComputeForm) view {
	t.Helper()
	event, variant, revision := activeParams(s)
	must[view](t)(s.compute(&computeParams{event, variant, revision, form}))
	join(s)
	return s.view()
}

// created es un evento con sus entradas, guardado.
func created(t testing.TB, r root) *state {
	t.Helper()
	s := r.state()
	empty := must[view](t)(s.open())
	fields, inputs := eventFields(), eventInputs()
	made := must[view](t)(s.create(&createParams{Revision: empty.Revision, Fields: fields, Inputs: &inputs}, now))
	must[view](t)(s.save(made.Revision))
	return s
}

// planned es un evento guardado con la propuesta en pantalla.
func planned(t testing.TB, r root) (*state, view) {
	t.Helper()
	s := created(t, r)
	v := computeForm(t, s, eventForm())
	if v.Plan.State != planCalculated {
		t.Fatalf("plan = %s", v.Plan.State)
	}
	return s, v
}

func accept(t testing.TB, s *state) view {
	t.Helper()
	v := s.view()
	return must[view](t)(s.accept(v.Revision, *v.Plan.ComputeID, now))
}

func confirmInputsOf(t testing.TB, s *state, fields Fields, inputs *SolverFields) view {
	t.Helper()
	event, variant, revision := activeParams(s)
	return must[view](t)(s.confirm(&confirmParams{event, variant, revision, fields, inputs}))
}

// document es un documento 2.1.0 con un evento de dos variantes y un campo que
// este programa no conoce.
func document(t testing.TB, schema string, events ...string) []byte {
	t.Helper()
	var parts []byte
	for i, id := range events {
		event := core.NewEvent(id, "Practice", 90, 90, 18)
		variants := event["strategies"].([]any)
		second := map[string]any{}
		for k, v := range variants[0].(map[string]any) {
			second[k] = v
		}
		second["id"] = "variant-2"
		event["strategies"] = append(variants, second)
		event["activeStrategyId"] = "variant-1"
		data, err := marshal(event)
		if err != nil {
			t.Fatal(err)
		}
		if i > 0 {
			parts = append(parts, ',')
		}
		parts = append(parts, data...)
	}
	return []byte("{\n \"contractVersion\":\"strategy.v2\", \"schemaVersion\":\"" + schema +
		"\",\n \"generatedAt\":\"2026-11-18T00:00:00Z\", \"events\":[" + string(parts) +
		"],\n \"activeEventId\":\"" + events[0] + "\", \"future\": { \"gain\": 1.2300, \"path\": \"PRIVATE/test\" }\n}\n")
}
