package strategy

// Porta strategy_accepted_tests.rs.

import (
	"bytes"
	"context"
	"encoding/json"
	"math"
	"slices"
	"strings"
	"testing"

	"vantare/core/internal/hubhost/module"
	core "vantare/core/internal/strategy"
)

func acceptedOf(t testing.TB, v view) *acceptedView {
	t.Helper()
	if v.Plan.Accepted == nil {
		t.Fatal("sin plan aceptado")
	}
	return v.Plan.Accepted
}

// stored es el documento en memoria como árbol.
func stored(t testing.TB, s *state) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(s.doc.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// planMember es el texto exacto del miembro acceptedPlan.
func planMember(t testing.TB, text []byte) []byte {
	t.Helper()
	start := bytes.Index(text, []byte(`"acceptedPlan":`))
	if start < 0 {
		t.Fatal("sin acceptedPlan")
	}
	depth := 0
	for i := start; i < len(text); i++ {
		switch text[i] {
		case '{':
			depth++
		case '}':
			if depth--; depth == 0 {
				return text[start : i+1]
			}
		}
	}
	t.Fatal("sin cierre")
	return nil
}

func TestAcceptingKeepsThePlanInTheDraft(t *testing.T) {
	r := newRoot(t)
	s, proposal := planned(t, r)
	if proposal.Dirty || proposal.Plan.Accepted != nil || proposal.Events[0].AcceptedPlan != markNone {
		t.Fatalf("%+v", proposal)
	}
	v := accept(t, s)
	if !v.Dirty || v.Revision == proposal.Revision || bytes.Contains(r.read(primaryName), []byte("acceptedPlan")) {
		t.Fatal("debe quedar sin guardar")
	}
	if v.Plan.State != proposal.Plan.State || *v.Plan.ComputeID != *proposal.Plan.ComputeID ||
		!sameJSON(t, v.Plan.Result, proposal.Plan.Result) || !sameJSON(t, v.Plan.Edit, proposal.Plan.Edit) {
		t.Fatal("la propuesta cambió")
	}
	plan := acceptedOf(t, v)
	if plan.State != acceptedFresh || plan.AcceptedAt != nowText || plan.Saved || len(plan.Changes) != 0 ||
		plan.Unreachable != nil || !plan.Compare.Same || plan.Compare.DeltaSeconds != "0.0" ||
		!sameJSON(t, plan.Result, *proposal.Plan.Result) || v.Events[0].AcceptedPlan != markAccepted {
		t.Fatalf("%+v", plan)
	}
	doc := stored(t, s)
	if doc["schemaVersion"] != "2.2.0" {
		t.Fatal(doc["schemaVersion"])
	}
	variant := item(get(item(doc["events"], 0), "strategies"), 0)
	kept := get(variant, "acceptedPlan").(map[string]any)
	names := func(v any) []string {
		var out []string
		for k := range v.(map[string]any) {
			out = append(out, k)
		}
		slices.Sort(out)
		return out
	}
	// Nada de la prueba del cálculo: solo estas claves.
	if !slices.Equal(names(kept), []string{"acceptedAt", "entries", "result"}) || !slices.Equal(names(kept["result"]),
		[]string{"certificate", "degraded", "metrics", "reason", "steps", "timeline"}) {
		t.Fatal(names(kept), names(kept["result"]))
	}
	read, err := readPlan(variant, true)
	if err != nil {
		t.Fatal(err)
	}
	timeline := read.Result.Timeline
	if read.Entries.Inputs.RaceLaps != "24" || read.Entries.Inputs.FuelPerLapLiters != "1.83" ||
		read.Entries.Fields.DriverName != "Pilot" || len(timeline.Stints) != len(timeline.Pits)+1 || len(timeline.Pits) < 2 {
		t.Fatalf("%+v", read)
	}
	// En el archivo, como lo escribe Rust: claves ordenadas, decimales con su
	// «.0» y los null presentes.
	member := string(planMember(t, s.doc.Bytes()))
	for _, want := range []string{`"acceptedPlan":{"acceptedAt":"2026-11-19T18:42:00Z","entries":{"fields":{"class":"GT3",`,
		`"reason":null,`, `"vePercent":null}`, `"fuelStartLiters":11.96,`, `"totalSeconds":2337.0`, `"veStartPercent":0.0`,
		`"fuelReserveRequiredLaps":0.0,`, `"basePaceSeconds":90.5,`, `"pinned":{"changeTyres":false,"fuelLiters":false,`} {
		if !strings.Contains(member, want) {
			t.Errorf("falta %s en %s", want, member)
		}
	}
	// Tránsito de 25 s más lo más largo entre 30 s de ruedas y el repostaje a 4 L/s.
	p := timeline.Pits[0]
	if want := 25 + math.Max(p.FuelLiters.float()/4, 30); math.Abs(p.PitSeconds.float()-want) > 1e-6 || p.Pinned != (pinned{}) {
		t.Fatal(p)
	}
}

func TestSavingAndReopeningKeepsThePlanByteForByte(t *testing.T) {
	r := newRoot(t)
	s, _ := planned(t, r)
	saved := must[view](t)(s.save(accept(t, s).Revision))
	if saved.Dirty || !acceptedOf(t, saved).Saved {
		t.Fatal("sin guardar")
	}
	before := r.read(primaryName)
	reopened := r.state()
	v := must[view](t)(reopened.open())
	plan := acceptedOf(t, v)
	if v.Plan.State != planUncalculated || v.Plan.Result != nil || plan.State != acceptedFresh || !plan.Saved ||
		plan.Compare != nil || plan.AcceptedAt != nowText || v.Events[0].AcceptedPlan != markAccepted ||
		v.Revision != saved.Revision || v.Dirty {
		t.Fatalf("%+v", v)
	}
	fields := eventFields()
	fields.VariantNote = "una nota"
	edited := confirmInputsOf(t, reopened, fields, nil)
	if !bytes.Equal(planMember(t, before), planMember(t, reopened.doc.Bytes())) || acceptedOf(t, edited).State != acceptedFresh {
		t.Fatal("el plan se reescribió")
	}
}

func TestAcceptRefusals(t *testing.T) {
	r := newRoot(t)
	s, proposal := planned(t, r)
	before := s.view()
	id := *proposal.Plan.ComputeID
	zeros := strings.Repeat("0", 64)
	for _, c := range []struct {
		revision string
		id       uint32
	}{{proposal.Revision, id + 1}, {proposal.Revision, 0}, {zeros, id}} {
		_, err := s.accept(c.revision, c.id, now)
		wantError(t, err, conflictError)
		if !sameJSON(t, err.(*module.Error).Data.(conflictData).Current, before) {
			t.Fatal("el conflicto lleva la vista actual")
		}
	}
	_, err := s.accept("not-a-revision", id, now)
	wantError(t, err, module.ErrRejected)
	if !sameJSON(t, s.view(), before) {
		t.Fatal("cambió")
	}
	_, err = s.showAccepted(proposal.Revision)
	wantError(t, err, errNoAcceptedPlan)

	fresh := r.state()
	_, err = fresh.accept(must[view](t)(fresh.open()).Revision, 1, now)
	wantError(t, err, conflictError)

	// Sin solución no hay nada que guardar.
	v := computeForm(t, s, eventForm(func(f *ComputeForm) { f.Fields.FuelCapacityLiters = "1" }))
	if v.Plan.State != planCalculated || v.Plan.Result.Timeline != nil {
		t.Fatalf("%+v", v.Plan)
	}
	_, err = s.accept(v.Revision, *v.Plan.ComputeID, now)
	wantError(t, err, errNotAcceptable)
	// Un plan fallido tampoco.
	v = computeForm(t, s, eventForm(func(f *ComputeForm) { f.Inputs.RaceLaps = "0" }))
	_, err = s.accept(v.Revision, *v.Plan.ComputeID, now)
	wantError(t, err, errNotAcceptable)
	// Calculando es busy; el plan anterior ya no está.
	event, variant, revision := activeParams(s)
	old := *v.Plan.ComputeID
	running := must[view](t)(s.compute(&computeParams{event, variant, revision, eventForm()}))
	_, err = s.accept(running.Revision, *running.Plan.ComputeID, now)
	wantError(t, err, module.ErrBusy)
	_, err = s.accept(running.Revision, old, now)
	wantError(t, err, conflictError)
	join(s)
	if s.view().Plan.Accepted != nil {
		t.Fatal("se aceptó solo")
	}
	accept(t, s)
}

func TestEditedScheduleMustBeRecalculated(t *testing.T) {
	s, v := planned(t, newRoot(t))
	edited := must[view](t)(s.edit(v.Revision, *v.Plan.ComputeID, moveAnyStop))
	if edited.Plan.State != planEdited {
		t.Fatal(edited.Plan.State)
	}
	_, err := s.accept(edited.Revision, *edited.Plan.ComputeID, now)
	wantError(t, err, errEditPending)
	must[view](t)(s.resetEdit(edited.Revision, *v.Plan.ComputeID))
	accept(t, s)
}

func TestPartialPlanKeepsCertificateAndReason(t *testing.T) {
	r := newRoot(t)
	s, v := planned(t, r)
	partial := v.Plan
	result := *partial.Result
	cert, reason := certNotProven, reasonBudget
	result.Certificate, result.Reason, partial.Result, partial.State, partial.Edit = &cert, &reason, &result, planPartial, nil
	doc := *s.doc
	if err := s.calc.start(func(context.Context) outcome { return outcome{doc: &doc, view: partial} }); err != nil {
		t.Fatal(err)
	}
	join(s)
	got := accept(t, s)
	plan := acceptedOf(t, got)
	if plan.State != acceptedFresh || *plan.Result.Certificate != certNotProven || *plan.Result.Reason != reasonBudget {
		t.Fatalf("%+v", plan.Result)
	}
	must[view](t)(s.save(got.Revision))
	if reopened := must[view](t)(r.state().open()); !sameJSON(t, acceptedOf(t, reopened).Result, plan.Result) {
		t.Fatal("cambió al releer")
	}
}

func TestUnacceptAndReplace(t *testing.T) {
	r := newRoot(t)
	s, _ := planned(t, r)
	saved := must[view](t)(s.save(accept(t, s).Revision))
	removed := must[view](t)(s.unaccept(saved.Revision))
	if removed.Plan.Accepted != nil || removed.Events[0].AcceptedPlan != markNone || !removed.Dirty ||
		removed.Plan.State != planCalculated || removed.Plan.Result == nil ||
		bytes.Contains(s.doc.Bytes(), []byte("acceptedPlan")) || stored(t, s)["schemaVersion"] != "2.2.0" {
		t.Fatalf("%+v", removed)
	}
	_, err := s.unaccept(removed.Revision)
	wantError(t, err, errNoAcceptedPlan)
	_, err = s.unaccept(strings.Repeat("0", 64))
	wantError(t, err, conflictError)
	_, err = s.showAccepted(removed.Revision)
	wantError(t, err, errNoAcceptedPlan)
	back := must[view](t)(s.discard(removed.Revision))
	if p := acceptedOf(t, back); p.State != acceptedFresh || !p.Saved || back.Dirty {
		t.Fatalf("%+v", p)
	}
	// Aceptar otro encima es un nivel: discard devuelve el anterior.
	first := acceptedOf(t, back).Result
	slower := computeForm(t, s, eventForm(func(f *ComputeForm) { f.Inputs.BasePaceSeconds = "95" }))
	replaced := must[view](t)(s.accept(slower.Revision, *slower.Plan.ComputeID, now.Add(18*60e9)))
	p := acceptedOf(t, replaced)
	if p.AcceptedAt != "2026-11-19T19:00:00Z" || p.State != acceptedFresh || sameJSON(t, p.Result, first) || p.Saved {
		t.Fatalf("%+v", p)
	}
	old := acceptedOf(t, must[view](t)(s.discard(replaced.Revision)))
	if !sameJSON(t, old.Result, first) || old.AcceptedAt != nowText || !old.Saved {
		t.Fatalf("%+v", old)
	}
}

func TestStaleSaysWhatChanged(t *testing.T) {
	s, _ := planned(t, newRoot(t))
	saved := must[view](t)(s.save(accept(t, s).Revision))
	original := acceptedOf(t, saved).Result
	slower := computeForm(t, s, eventForm(func(f *ComputeForm) { f.Inputs.BasePaceSeconds = "91" }))
	p := acceptedOf(t, slower)
	want := list[change]{{"basePaceSeconds", ptr("90.5"), ptr("91")}}
	if p.State != acceptedStale || !sameJSON(t, p.Changes, want) || p.Unreachable != nil ||
		!sameJSON(t, p.Result, original) || slower.Events[0].AcceptedPlan != markStale {
		t.Fatalf("%+v", p)
	}
	delta := slower.Plan.Result.Metrics.TotalSeconds.float() - original.Metrics.TotalSeconds.float()
	if delta <= 0 || p.Compare.DeltaSeconds.float() != delta {
		t.Fatal(p.Compare)
	}
	faster := computeForm(t, s, eventForm(func(f *ComputeForm) { f.Inputs.BasePaceSeconds = "89" }))
	if acceptedOf(t, faster).Compare.DeltaSeconds.float() >= 0 {
		t.Fatal("más rápido: negativo")
	}
}

func ptr[T any](v T) *T { return &v }

func TestUnreachableSaysWhyAndKeepsThePlan(t *testing.T) {
	s, _ := planned(t, newRoot(t))
	saved := must[view](t)(s.save(accept(t, s).Revision))
	original := acceptedOf(t, saved).Result
	// La primera vuelta que no se completa a 2,5 L, contada vuelta a vuelta.
	line := original.Timeline
	fuel, dry := line.FuelStartLiters.float(), (*uint32)(nil)
race:
	for i, stretch := range line.Stints {
		for lap := stretch.FromLap; lap <= stretch.ToLap; lap++ {
			if fuel < 2.5 {
				dry = &lap
				break race
			}
			fuel -= 2.5
		}
		if i < len(line.Pits) {
			fuel += line.Pits[i].FuelLiters.float()
		}
	}
	if dry == nil {
		t.Fatal("con más consumo debe quedarse seco")
	}
	for _, c := range []struct {
		cause, field string
		lap          *uint32
		change       func(*ComputeForm)
	}{
		{causeResource, "fuelPerLapLiters", dry, func(f *ComputeForm) { f.Inputs.FuelPerLapLiters = "2.5" }},
		{causeReserve, "reserveLaps", nil, func(f *ComputeForm) { f.Inputs.ReserveLaps = "3" }},
		{causeSchedule, "raceLaps", nil, func(f *ComputeForm) { f.Inputs.RaceLaps = "30" }},
	} {
		form := eventForm(c.change)
		v := confirmInputsOf(t, s, form.Fields, &form.Inputs)
		p := acceptedOf(t, v)
		if p.State != acceptedUnreachable || p.Unreachable.Cause != c.cause || !sameJSON(t, p.Unreachable.FailLap, c.lap) ||
			!slices.ContainsFunc(p.Changes, func(x change) bool { return x.Field == c.field }) ||
			!sameJSON(t, p.Result, original) || v.Events[0].AcceptedPlan != markStale {
			t.Fatalf("%s: %+v %+v", c.cause, p.Unreachable, p.Changes)
		}
		inputs := eventInputs()
		if back := confirmInputsOf(t, s, eventFields(), &inputs); acceptedOf(t, back).State != acceptedFresh {
			t.Fatal("con los datos de antes vuelve a valer")
		}
	}
}

func TestLabelsAndSpellingDoNotMakeItStale(t *testing.T) {
	s, _ := planned(t, newRoot(t))
	accept(t, s)
	fields, inputs := eventFields(), eventInputs()
	fields.Name, fields.VariantName, fields.VariantNote = "Otro nombre", "Otra", "nota nueva"
	inputs.FuelPerLapLiters, inputs.BasePaceSeconds = "1.830", "90.50"
	p := acceptedOf(t, confirmInputsOf(t, s, fields, &inputs))
	if p.State != acceptedFresh || len(p.Changes) != 0 {
		t.Fatalf("%+v", p)
	}
	fields.DriverInitials = "P1"
	p = acceptedOf(t, confirmInputsOf(t, s, fields, &inputs))
	if p.State != acceptedStale || p.Changes[0].Field != "driverInitials" {
		t.Fatalf("%+v", p)
	}
	// Un texto largo viaja sin valor, nunca cortado.
	long, exact := strings.Repeat("x", changeTextLimit+1), strings.Repeat("y", changeTextLimit)
	for text, shown := range map[string]*string{long: nil, exact: &exact} {
		fields, inputs := eventFields(), eventInputs()
		fields.Team = text
		got := acceptedOf(t, confirmInputsOf(t, s, fields, &inputs)).Changes[0]
		if got.Field != "team" || *got.Before != "" || !sameJSON(t, got.After, shown) {
			t.Fatalf("%+v", got)
		}
	}
	// Lo no finito es la misma entrada si se escribe igual.
	form := eventForm(func(f *ComputeForm) { f.Inputs.FuelStep, f.Inputs.VEStep = "inf", "NaN" })
	manual, err := manualWith(&form.Fields, &form.Inputs, writableText)
	if err != nil || len(changesBetween(&form, &manual)) != 0 {
		t.Fatal(err)
	}
	manual.FuelStep = "1"
	if got := changesBetween(&form, &manual); len(got) != 1 || got[0].Field != "fuelStep" {
		t.Fatalf("%+v", got)
	}
}

func TestShowAcceptedAndCompare(t *testing.T) {
	r := newRoot(t)
	s, _ := planned(t, r)
	saved := must[view](t)(s.save(accept(t, s).Revision))
	before := s.doc.Bytes()
	shown := must[view](t)(s.showAccepted(saved.Revision))
	if shown.Plan.State != planUncalculated || shown.Plan.Result != nil || shown.Plan.ComputeID != nil ||
		acceptedOf(t, shown).State != acceptedFresh || acceptedOf(t, shown).Compare != nil ||
		shown.Revision != saved.Revision || shown.Dirty || !bytes.Equal(before, s.doc.Bytes()) {
		t.Fatalf("%+v", shown)
	}
	again := acceptedOf(t, computeForm(t, s, eventForm()))
	if again.State != acceptedFresh || !again.Compare.Same || again.Compare.DeltaSeconds != "0.0" {
		t.Fatalf("%+v", again.Compare)
	}
	// Con un cálculo en marcha, quitar es busy y el plan sigue; enseñar el
	// aceptado descarta su resultado.
	event, variant, revision := activeParams(s)
	running := must[view](t)(s.compute(&computeParams{event, variant, revision, eventForm()}))
	_, err := s.unaccept(running.Revision)
	wantError(t, err, module.ErrBusy)
	join(s)
	if acceptedOf(t, s.view()).State != acceptedFresh {
		t.Fatal("se perdió el plan")
	}
	running = must[view](t)(s.compute(&computeParams{event, variant, s.revision,
		eventForm(func(f *ComputeForm) { f.Inputs.BasePaceSeconds = "95" })}))
	must[view](t)(s.showAccepted(running.Revision))
	join(s)
	if got := s.view(); got.Plan.State != planUncalculated || got.Revision != running.Revision {
		t.Fatalf("%+v", got.Plan)
	}
}

// writeDocument deja guardado un plan aceptado y luego cambia el archivo a mano.
func writeDocument(t testing.TB, r root, change func(doc, plan map[string]any)) []byte {
	t.Helper()
	s, _ := planned(t, r)
	must[view](t)(s.save(accept(t, s).Revision))
	var doc map[string]any
	d := json.NewDecoder(bytes.NewReader(r.read(primaryName)))
	d.UseNumber()
	if err := d.Decode(&doc); err != nil {
		t.Fatal(err)
	}
	change(doc, get(item(get(item(doc["events"], 0), "strategies"), 0), "acceptedPlan").(map[string]any))
	data, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	r.write(primaryName, data)
	return data
}

func TestMalformedPlanOpensProtected(t *testing.T) {
	result := func(p map[string]any) map[string]any { return p["result"].(map[string]any) }
	line := func(p map[string]any) map[string]any { return result(p)["timeline"].(map[string]any) }
	firstPit := func(p map[string]any) map[string]any { return item(line(p)["pits"], 0).(map[string]any) }
	steps := func(p map[string]any) map[string]any { return result(p)["steps"].(map[string]any) }
	unproven := func(reason any) func(_, p map[string]any) {
		return func(_, p map[string]any) { result(p)["certificate"], result(p)["reason"] = "not_proven", reason }
	}
	date := func(text string) func(_, p map[string]any) {
		return func(_, p map[string]any) { p["acceptedAt"] = text }
	}
	for name, change := range map[string]func(doc, p map[string]any){
		"clave desconocida":    func(_, p map[string]any) { p["extra"] = 1 },
		"sin resultado":        func(_, p map[string]any) { delete(p, "result") },
		"sin calendario":       func(_, p map[string]any) { result(p)["timeline"] = nil },
		"fecha mala":           date("ayer"),
		"t minúscula":          date("2026-11-19t18:42:00Z"),
		"z minúscula":          date("2026-11-19T18:42:00z"),
		"con espacio":          date("2026-11-19 18:42:00Z"),
		"día imposible":        date("2026-02-30T18:42:00Z"),
		"fracción vacía":       date("2026-11-19T18:42:00.Z"),
		"no probado sin causa": unproven(nil),
		"no probado sin plan":  unproven("noFeasiblePlan"),
		"no probado y reglas":  unproven("constraintsUnsatisfiable"),
		"probado con causa":    func(_, p map[string]any) { result(p)["reason"] = "searchBudgetExhausted" },
		"certificado ajeno":    func(_, p map[string]any) { result(p)["certificate"] = "Proven" },
		"parada fuera":         func(_, p map[string]any) { firstPit(p)["lap"] = 3 },
		"cantidad negativa":    func(_, p map[string]any) { firstPit(p)["fuelLiters"] = -1 },
		"paso negativo":        func(_, p map[string]any) { steps(p)["fuelLiters"] = -1 },
		"paso VE negativo":     func(_, p map[string]any) { steps(p)["vePercent"] = -0.5 },
		"sin pinned":           func(_, p map[string]any) { delete(firstPit(p), "pinned") },
		"vuelta decimal":       func(_, p map[string]any) { firstPit(p)["lap"] = json.Number("3.0") },
		"carrera demasiado larga": func(_, p map[string]any) {
			line(p)["stints"] = []any{map[string]any{"fromLap": 1, "toLap": 100_001}}
			line(p)["pits"] = []any{}
		},
		"esquema sin planes": func(doc, _ map[string]any) { doc["schemaVersion"] = "2.1.0" },
	} {
		r := newRoot(t)
		data := writeDocument(t, r, change)
		s := r.state()
		_, err := s.open()
		if e, ok := err.(*module.Error); !ok || e.Kind != "protected" {
			t.Errorf("%s: %v", name, err)
			continue
		}
		v := s.view()
		_, err = s.accept(v.Revision, 1, now)
		if v.State != stateProtected || len(v.Events) != 0 || v.Plan.Accepted != nil || err != module.ErrProtected ||
			!bytes.Equal(r.read(primaryName), data) || len(copies(r)) != 0 {
			t.Errorf("%s: %+v %v %v", name, v, err, copies(r))
		}
	}
}

func TestDatesTheScreenAcceptsStillOpen(t *testing.T) {
	for _, date := range []string{"2026-11-19T18:42:00Z", "2026-11-19T18:42:00.123456789Z",
		"2026-11-19T18:42:00+01:00", "2026-11-19T18:42:00.5-05:30", "2016-12-31T23:59:60Z"} {
		r := newRoot(t)
		writeDocument(t, r, func(_, p map[string]any) { p["acceptedAt"] = date })
		s := r.state()
		if got := acceptedOf(t, must[view](t)(s.open())).AcceptedAt; got != date {
			t.Fatal(got)
		}
		if _, err := s.exportAsText(s.revision, &acceptedTarget); err == nil && date == "" {
			t.Fatal(date)
		}
	}
}

func TestSchemasBeforeAndAfter(t *testing.T) {
	r := newRoot(t)
	s, _ := planned(t, r)
	base := s.doc.Bytes()
	for schema, want := range map[string]docState{"2.0.0": stateReady, "2.1.0": stateReady, "2.2.0": stateReady, "2.3.0": stateProtected} {
		data := bytes.Replace(base, []byte(`"schemaVersion":"2.1.0"`), []byte(`"schemaVersion":"`+schema+`"`), 1)
		r.write(primaryName, data)
		v := must[view](t)(r.state().open())
		if v.State != want || want == stateReady && v.Events[0].AcceptedPlan != markNone || !bytes.Equal(r.read(primaryName), data) {
			t.Fatal(schema, v.State)
		}
	}
}

func TestSavingOverAnotherChangeIsAConflict(t *testing.T) {
	r := newRoot(t)
	s, _ := planned(t, r)
	v := accept(t, s)
	theirs := append(bytes.Clone(r.read(primaryName)), '\n')
	r.write(primaryName, theirs)
	_, err := s.save(v.Revision)
	wantError(t, err, conflictError)
	if !bytes.Equal(r.read(primaryName), theirs) {
		t.Fatal("pisado")
	}
	wire, err := marshal(v)
	if err != nil || bytes.Contains(wire, []byte("proof")) || bytes.Contains(wire, []byte("lowerBound")) ||
		bytes.Contains(wire, []byte(strings.ReplaceAll(r.dir, `\`, `\\`))) {
		t.Fatal(string(wire), err)
	}
	// Otra sesión no hereda un plan solo en memoria.
	s.retire()
	if got := must[view](t)(s.open()); got.Plan.Accepted != nil || got.Events[0].AcceptedPlan != markNone {
		t.Fatalf("%+v", got)
	}
}

func TestEventIsStaleWhenAnyVariantIs(t *testing.T) {
	s, _ := planned(t, newRoot(t))
	if v := accept(t, s); v.Events[0].AcceptedPlan != markAccepted {
		t.Fatal(v.Events[0].AcceptedPlan)
	}
	first := item(get(item(get(s.doc.Value(), "events"), 0), "strategies"), 0)
	data, err := marshal(first)
	if err != nil {
		t.Fatal(err)
	}
	var second map[string]any
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	if err := d.Decode(&second); err != nil {
		t.Fatal(err)
	}
	second["id"] = "variant-2"
	get(second["acceptedPlan"], "entries", "inputs").(map[string]any)["raceLaps"] = "23"
	next := *s.doc
	if err := next.Set("/events/0/strategies", []any{first, second}); err != nil {
		t.Fatal(err)
	}
	s.apply(&next)
	v := s.view()
	if len(v.Events[0].Strategies) != 2 || v.Events[0].AcceptedPlan != markStale || acceptedOf(t, v).State != acceptedFresh {
		t.Fatalf("%+v", v.Events[0])
	}
}

// El tiempo de cada parada es el del cálculo: el mismo que su replay, en los dos
// modos y con o sin ruedas nuevas, y suma lo del plan.
func TestPitSecondsMatchTheReplay(t *testing.T) {
	s, v := planned(t, newRoot(t))
	scratch := *s.doc
	manual := core.ReadManualEvent(s.doc, 0, 0)
	input, err := manual.Prepare(&scratch, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	solved, err := core.SolveV2Fixed(context.Background(), &input, nil)
	if err != nil {
		t.Fatal(err)
	}
	var pits []core.PitDecision
	total := 0.0
	for _, p := range solved.Result.PitStops {
		pits = append(pits, core.PitDecision{Lap: p.Lap, FuelLiters: p.FuelLiters, VEPercent: p.VEPercent, ChangeTyres: p.ChangeTyres})
	}
	for _, p := range v.Plan.Result.Timeline.Pits {
		total += p.PitSeconds.float()
	}
	if math.Abs(total-float64(solved.Result.Expected.PitSeconds)) > 1e-6 {
		t.Fatal(total, solved.Result.Expected.PitSeconds)
	}
	for _, mode := range []string{"parallel", "sequential"} {
		for _, tyres := range []bool{true, false} {
			copied := input
			copied.PitCost.ServiceMode, copied.TyreLifeLaps.Value = mode, 0
			changed := slices.Clone(pits)
			for i := range changed {
				changed[i].ChangeTyres = tyres
			}
			decision := decisionOf(solved.Result.Stints, changed)
			replay, err := core.ReplayDecisionV2(&copied, &decision)
			if err != nil || !replay.Feasible {
				t.Fatal(mode, tyres, err, replay.Reasons)
			}
			for i := range changed {
				if want := float64(replay.Stints[i].Evaluation.PitSeconds); math.Abs(pitSeconds(&copied, &changed[i])-want) > 1e-9 {
					t.Fatal(mode, tyres, i, pitSeconds(&copied, &changed[i]), want)
				}
			}
		}
	}
}
