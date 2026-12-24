package strategy

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"vantare/core/internal/planreserve"
)

// La reserva del plan aceptado sigue al documento abierto: aceptar, quitar,
// guardar y descartar la cambian; cerrar el Hub, no.
func TestTheReserveFileFollowsTheAcceptedPlan(t *testing.T) {
	r := newRoot(t)
	s := created(t, r)
	w := &drafts{root: r.dir}
	s.draft.writer, s.person = w, "persona"
	path := filepath.Join(r.dir, planreserve.Name)
	read := func() []planreserve.Plan {
		t.Helper()
		s.keep()
		w.flush()
		data, err := os.ReadFile(path)
		if os.IsNotExist(err) {
			return nil
		}
		plans, err := planreserve.Parse(data)
		if err != nil {
			t.Fatal(err)
		}
		return plans
	}
	if got := read(); got != nil {
		t.Fatalf("sin aceptar: %+v", got)
	}
	form := eventForm(func(f *ComputeForm) { f.Inputs.ReserveLaps = "1.5" })
	computeForm(t, s, form)
	if got := read(); got != nil {
		t.Fatalf("una propuesta no es un plan: %+v", got)
	}
	primary := string(r.read(primaryName))
	accept(t, s)
	want := planreserve.Plan{Track: "Fuji", Class: "GT3", FuelLaps: 1.5, RaceLaps: 24, RaceMinutes: 90, AcceptedAt: nowText}
	if got := read(); len(got) != 1 || got[0] != want {
		t.Fatalf("aceptado: %+v", got)
	}
	if string(r.read(primaryName)) != primary {
		t.Fatal("tocó el documento de la persona")
	}
	must[view](t)(s.save(s.revision))
	// Otro plan para el mismo evento lo sustituye.
	form.Inputs.ReserveLaps = "2"
	computeForm(t, s, form)
	later := s.view()
	must[view](t)(s.accept(later.Revision, *later.Plan.ComputeID, now.Add(time.Hour)))
	if got := read(); len(got) != 1 || got[0].FuelLaps != 2 {
		t.Fatalf("cambiado: %+v", got)
	}
	must[view](t)(s.discard(s.revision))
	if got := read(); len(got) != 1 || got[0].FuelLaps != 1.5 {
		t.Fatalf("descartado: vuelve el guardado: %+v", got)
	}
	s.retire()
	if got := read(); len(got) != 1 {
		t.Fatalf("cerrar el Hub no quita la reserva: %+v", got)
	}
	must[view](t)(s.open())
	must[view](t)(s.unaccept(s.revision))
	if got := read(); got != nil {
		t.Fatalf("quitado: %+v", got)
	}
	w.close()
	for name := range r.listing() {
		if name == planreserve.Name || name == planreserve.Name+".lock" {
			t.Fatalf("queda %s", name)
		}
	}
}

func TestTheReserveListsThePlanOnScreenFirst(t *testing.T) {
	r := newRoot(t)
	s, _ := planned(t, r)
	accept(t, s)
	fields, inputs := eventFields(), eventInputs()
	fields.Track, inputs.ReserveLaps = "Spa", "1"
	must[view](t)(s.save(s.revision))
	must[view](t)(s.create(&createParams{Revision: s.revision, Fields: fields, Inputs: &inputs}, now))
	computeForm(t, s, ComputeForm{fields, inputs})
	v := s.view()
	must[view](t)(s.accept(v.Revision, *v.Plan.ComputeID, now.Add(-time.Hour)))
	// Primero el de pantalla; detrás, del más reciente al más antiguo.
	order := func(want ...string) {
		t.Helper()
		var got []string
		for _, p := range acceptedReserves(s.doc) {
			got = append(got, p.Track)
		}
		if !slices.Equal(got, want) {
			t.Fatalf("%v, se esperaba %v", got, want)
		}
	}
	order("Spa", "Fuji")
	fields.Track = "Monza"
	must[view](t)(s.save(s.revision))
	must[view](t)(s.create(&createParams{Revision: s.revision, Fields: fields, Inputs: &inputs}, now))
	computeForm(t, s, ComputeForm{fields, inputs})
	v = s.view()
	must[view](t)(s.accept(v.Revision, *v.Plan.ComputeID, now.Add(-2*time.Hour)))
	order("Monza", "Fuji", "Spa")
}

// Un plan aceptado y sin guardar es del borrador de una persona. Con otra cuenta
// deja de contar, también si el Hub se cerró entre medias.
func TestR14ReservaDeOtraCuenta(t *testing.T) {
	r := newRoot(t)
	s := created(t, r)
	w := &drafts{root: r.dir}
	s.draft.writer = w
	one, two := "generación 1", "generación 2"
	s.generation, s.person = &one, "ana"
	computeForm(t, s, eventForm(func(f *ComputeForm) { f.Inputs.ReserveLaps = "1.5" }))
	accept(t, s)
	s.keep()
	w.flush()
	path := filepath.Join(r.dir, planreserve.Name)
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
	s.observe(&two, "berta", true)
	s.keep()
	w.flush()
	if data, err := os.ReadFile(path); err == nil {
		t.Fatalf("con la cuenta de berta sigue el plan sin guardar de ana: %s", data)
	}
	// Guardado ya es del documento, no de una cuenta.
	saved := created(t, newRoot(t))
	saved.draft.writer, saved.person = &drafts{root: saved.root}, "ana"
	computeForm(t, saved, eventForm())
	accept(t, saved)
	must[view](t)(saved.save(saved.revision))
	saved.keep()
	saved.draft.writer.flush()
	later := newState(diskFiles{}, saved.root) // otro arranque
	t.Cleanup(later.calc.close)
	later.draft.writer = &drafts{root: saved.root}
	later.observe(&two, "berta", true)
	later.draft.writer.flush()
	if _, err := os.Stat(filepath.Join(saved.root, planreserve.Name)); err != nil {
		t.Fatalf("pierde un plan guardado: %v", err)
	}
}

// Con el documento protegido no se sabe qué planes hay: el archivo se queda.
func TestR14DocumentoProtegidoNoQuitaLaReserva(t *testing.T) {
	r := newRoot(t)
	s, _ := planned(t, r)
	w := &drafts{root: r.dir}
	s.draft.writer, s.person = w, "ana"
	accept(t, s)
	must[view](t)(s.save(s.revision))
	s.keep()
	w.flush()
	r.write(primaryName, []byte(`{"contractVersion":"strategy.v9"}`))
	must[view](t)(s.open())
	if s.status != stateProtected {
		t.Fatal(s.status)
	}
	s.keep()
	w.flush()
	if _, err := os.Stat(filepath.Join(r.dir, planreserve.Name)); err != nil {
		t.Fatal(err)
	}
}
