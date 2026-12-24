package strategy

import (
	"os"
	"path/filepath"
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
	want := planreserve.Plan{Track: "Fuji", Class: "GT3", FuelLaps: 1.5, AcceptedAt: nowText}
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
	got := acceptedReserves(s.doc)
	if len(got) != 2 || got[0].Track != "Spa" || got[1].Track != "Fuji" {
		t.Fatalf("%+v", got)
	}
}
