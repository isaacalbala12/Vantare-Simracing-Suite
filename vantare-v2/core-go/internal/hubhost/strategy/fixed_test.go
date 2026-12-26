package strategy

// Lo fijado a mano hasta el documento, y los casos sueltos del formulario y del
// cálculo (strategy_accepted_tests.rs, strategy_editing_tests.rs,
// strategy_data_tests.rs, strategy_calculation_tests.rs).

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

// roomy: 20 vueltas en tramos de cinco, recalculadas; cabe más de una cantidad
// en cada parada.
func roomy(t testing.TB, s *state) view {
	t.Helper()
	v := computeForm(t, s, eventForm(func(f *ComputeForm) { f.Inputs.RaceLaps = "20" }))
	if len(v.Plan.Edit.Stops) != 3 {
		t.Fatal("se esperaban 3 paradas")
	}
	for i, lap := range []uint32{5, 10, 15} {
		must[view](t)(s.edit(s.revision, *s.view().Plan.ComputeID, func(e *editing) error {
			return e.moveBoundary(uint32(i), lap)
		}))
	}
	return recalculated(t, s)
}

func recalculated(t testing.TB, s *state) view {
	t.Helper()
	v := s.view()
	must[view](t)(s.recalculate(v.Revision, *v.Plan.ComputeID))
	join(s)
	return s.view()
}

func fix(s *state, revision string, id, index uint32, fuel *Number, tyres *bool) (view, error) {
	return s.edit(revision, id, func(e *editing) error { return e.setStopService(index, fuel, nil, tyres) })
}

func TestFixedAmountsAreOfTheSessionUntilAccepted(t *testing.T) {
	r := newRoot(t)
	s, plain := planned(t, r)
	before := roomy(t, s)
	id := *before.Plan.ComputeID
	draft, disk := s.doc.Bytes(), r.read(primaryName)
	amount := numberOf(before.Plan.Edit.Stops[0].FuelLiters.float() + 1)

	// Cada rechazo, en su orden, sin cambiar nada.
	_, err := fix(s, "not-a-revision", id, 0, amount, nil)
	wantError(t, err, module.ErrRejected)
	for _, c := range []struct {
		revision string
		id       uint32
	}{{strings.Repeat("f", 64), id}, {before.Revision, id + 1}, {before.Revision, *plain.Plan.ComputeID}} {
		_, err = fix(s, c.revision, c.id, 0, amount, nil)
		wantError(t, err, conflictError)
	}
	_, err = fix(s, before.Revision, id, 99, amount, nil)
	wantError(t, err, module.ErrRejected)
	_, err = fix(s, before.Revision, id, 0, numberOf(7.5), nil)
	wantError(t, err, &module.Error{Kind: "strategyInvalidStopService"})
	if !sameJSON(t, s.view(), before) {
		t.Fatal("un rechazo cambió algo")
	}

	pending := must[view](t)(fix(s, before.Revision, id, 0, amount, nil))
	if pending.Plan.State != planEdited || *pending.Plan.Edit.Stops[0].Fixed.FuelLiters != *amount ||
		pending.Revision != before.Revision || pending.Dirty != before.Dirty || !bytes.Equal(s.doc.Bytes(), draft) ||
		!bytes.Equal(r.read(primaryName), disk) || !sameJSON(t, pending.Plan.Result, before.Plan.Result) {
		t.Fatalf("%+v", pending.Plan)
	}
	_, err = s.accept(pending.Revision, id, now)
	wantError(t, err, errEditPending)

	proposal := recalculated(t, s)
	pits := proposal.Plan.Result.Timeline.Pits
	// roomy ha movido las paradas: ya no puede decir que es el más rápido.
	if proposal.Plan.State != planPartial || *proposal.Plan.Result.Reason != reasonChosenStops || pits[0].FuelLiters != *amount || pits[0].Pinned != (pinned{FuelLiters: true}) ||
		bytes.Contains(s.doc.Bytes(), []byte("pinned")) {
		t.Fatalf("%+v", pits[0])
	}
	got := accept(t, s)
	if !sameJSON(t, acceptedOf(t, got).Result, proposal.Plan.Result) {
		t.Fatal("el aceptado no es la propuesta")
	}
	member := planMember(t, s.doc.Bytes())
	if !bytes.Contains(member, []byte(`"pinned":{"changeTyres":false,"fuelLiters":true,"vePercent":false}`)) {
		t.Fatal(string(member))
	}
	for _, key := range []string{`"limits"`, `"fixed"`, `"automatic"`, `"cause"`, `"edit"`} {
		if bytes.Contains(s.doc.Bytes(), []byte(key)) {
			t.Error(key, "en el documento")
		}
	}
	must[view](t)(s.save(got.Revision))
	reopened := must[view](t)(r.state().open())
	if acceptedOf(t, reopened).State != acceptedFresh || !sameJSON(t, acceptedOf(t, reopened).Result, proposal.Plan.Result) ||
		reopened.Plan.Edit != nil {
		t.Fatalf("%+v", reopened.Plan)
	}
	// La exportación lo marca.
	if text := must[string](t)(exported(s, acceptedTarget)); !strings.Contains(text, " L (fijado a mano)") {
		t.Fatal(text)
	}
}

func TestFixWhileRecalculatingAndWithoutAPlan(t *testing.T) {
	r := newRoot(t)
	s := r.state()
	_, err := fix(s, strings.Repeat("a", 64), 1, 0, numberOf(7), nil)
	wantError(t, err, module.ErrDenied)
	_, err = fix(s, must[view](t)(s.open()).Revision, 1, 0, numberOf(7), nil)
	wantError(t, err, conflictError)

	s, _ = planned(t, newRoot(t))
	v := roomy(t, s)
	id := *v.Plan.ComputeID
	must[view](t)(fix(s, v.Revision, id, 0, numberOf(7), nil))
	release := make(chan struct{})
	if err := s.calc.recalculateWith(func(context.Context) outcome {
		<-release
		return outcome{recalculation: &recalculation{err: editFailed}}
	}); err != nil {
		t.Fatal(err)
	}
	running := s.view()
	_, err = fix(s, v.Revision, *running.Plan.ComputeID, 1, numberOf(7), nil)
	wantError(t, err, module.ErrBusy)
	_, err = fix(s, v.Revision, id, 1, numberOf(7), nil)
	wantError(t, err, conflictError)
	_, err = s.recalculate(v.Revision, id)
	wantError(t, err, conflictError)
	_, err = s.resetEdit(v.Revision, id)
	wantError(t, err, conflictError)
	close(release)
	join(s)

	r = newRoot(t)
	r.write(primaryName, document(t, "9.0.0", "event-1"))
	s = r.state()
	protected := must[view](t)(s.open())
	_, err = fix(s, protected.Revision, 1, 0, numberOf(7), nil)
	wantError(t, err, module.ErrProtected)
	_, err = s.confirm(&confirmParams{"event-1", "variant-1", protected.Revision, eventFields(), nil})
	wantError(t, err, module.ErrProtected)
}

func TestKeptTyresReachTheDocumentOnlyWhenAccepted(t *testing.T) {
	r := newRoot(t)
	s, _ := planned(t, r)
	v := roomy(t, s)
	no := false
	pending := must[view](t)(fix(s, v.Revision, *v.Plan.ComputeID, 0, nil, &no))
	stop := pending.Plan.Edit.Stops[0]
	if pending.Plan.State != planEdited || *stop.Fixed.ChangeTyres || stop.Tyres.ArrivalLaps != 5 ||
		stop.Tyres.KeptLaps != 10 || pending.Dirty != v.Dirty || pending.Revision != v.Revision {
		t.Fatalf("%+v", stop)
	}
	recalculated(t, s)
	got := accept(t, s)
	if acceptedOf(t, got).Result.Timeline.Pits[0].Pinned != (pinned{ChangeTyres: true}) ||
		acceptedOf(t, got).Result.Timeline.Pits[0].ChangeTyres {
		t.Fatalf("%+v", acceptedOf(t, got).Result.Timeline.Pits[0])
	}
	must[view](t)(s.save(got.Revision))
	if reopened := must[view](t)(r.state().open()); !sameJSON(t, acceptedOf(t, reopened).Result, acceptedOf(t, got).Result) {
		t.Fatal("no sobrevive")
	}
	// Con otros datos se repite con las mismas ruedas.
	form := eventForm(func(f *ComputeForm) { f.Inputs.RaceLaps, f.Inputs.TyreLifeLaps = "20", "8" })
	plan := acceptedOf(t, confirmInputsOf(t, s, form.Fields, &form.Inputs))
	if plan.State != acceptedUnreachable || plan.Unreachable.Cause != causeResource || *plan.Unreachable.FailLap != 9 {
		t.Fatalf("%+v", plan.Unreachable)
	}
	form = eventForm(func(f *ComputeForm) { f.Inputs.RaceLaps, f.Inputs.DegradationSeconds = "20", "0.5" })
	plan = acceptedOf(t, confirmInputsOf(t, s, form.Fields, &form.Inputs))
	if plan.State != acceptedStale || plan.Unreachable != nil {
		t.Fatalf("%+v", plan)
	}
}

// withTyres: tramos de cinco vueltas con ruedas que duran life y pierden wear.
func withTyres(t testing.TB, life, wear float64) *editing {
	t.Helper()
	input := shortRace(t, race, false)
	input.TyreLifeLaps.Value, input.DegradationPerLapSeconds.Value = core.F64(life), core.F64(wear)
	_, _, e := solve(t, input)
	return fiveLapStints(t, e)
}

func TestTyresAndFuelInTheSameStop(t *testing.T) {
	e := withTyres(t, 10, 0)
	automatic := e.planView(nil)
	at, amount, minimum, maximum := stopWithRoom(t, e)
	index, no := uint32(at), false
	if err := e.setStopService(index, numberOf(amount), nil, &no); err != nil {
		t.Fatal(err)
	}
	if r := e.view().Stops[at].Limits.Fuel.Range; r.Min.float() != minimum || r.Max.float() != maximum {
		t.Fatal("las ruedas no mueven el combustible")
	}
	if !run(t, e) {
		t.Fatal("sin plan")
	}
	for i, p := range e.planView(nil).Result.Timeline.Pits {
		fixed := i == at
		if p.ChangeTyres == fixed || p.Pinned != (pinned{FuelLiters: fixed, ChangeTyres: fixed}) {
			t.Fatal(i, p)
		}
	}
	// La petición dice la parada entera: sin ruedas, vuelven a automático.
	if err := e.setStopService(index, numberOf(amount), nil, nil); err != nil || e.fixed[at].ChangeTyres != nil ||
		float64(*e.fixed[at].FuelLiters) != amount {
		t.Fatal(err)
	}
	e.reset()
	if e.fixed[at].ChangeTyres == nil {
		t.Fatal("reset")
	}
	e.clearStopServices()
	if !e.pending || anyFixed(e.fixed) || !run(t, e) || !sameJSON(t, e.planView(nil).Result, automatic.Result) {
		t.Fatal("volver a automático")
	}
}

func TestKeptTyresPayTheirWearAsTheReplaySaysAndAreBlamed(t *testing.T) {
	e := withTyres(t, 10, 0.5)
	automatic := e.planView(nil).Result.Metrics.TotalSeconds.float()
	no := false
	if err := e.setStopService(0, nil, nil, &no); err != nil || !run(t, e) {
		t.Fatal(err)
	}
	result := e.planView(nil).Result
	var pits []core.PitDecision
	for i := range result.Timeline.Pits {
		pits = append(pits, pitDecision(&result.Timeline.Pits[i]))
	}
	decision := decisionOf(e.edited.Stints, pits)
	replay, err := core.ReplayDecisionV2WithResources(&e.input, &decision, result.Timeline.FuelStartLiters.float(),
		result.Timeline.VEStartPercent.float())
	total := result.Metrics.TotalSeconds.float()
	if err != nil || !replay.Feasible || math.Abs(float64(replay.Evaluation.TotalSeconds)-total) > 1e-6 ||
		math.Abs(float64(replay.Evaluation.DegradationSeconds)-35.5) > 1e-6 || !(total < automatic) {
		t.Fatal(err, replay.Evaluation, total, automatic)
	}

	// Un calendario sin plan no culpa a nada fijado.
	e = withTyres(t, 0, 0)
	at, amount, _, _ := stopWithRoom(t, e)
	if err := e.setStopService(uint32(at), numberOf(amount), nil, nil); err != nil {
		t.Fatal(err)
	}
	stops := e.view().Stops
	widest := 0
	for i, s := range stops {
		if s.MaxLap-s.Lap >= stops[widest].MaxLap-stops[widest].Lap {
			widest = i
		}
	}
	if err := e.moveBoundary(uint32(widest), stops[widest].MaxLap); err != nil || run(t, e) || e.view().Cause != nil {
		t.Fatal(err, e.view().Cause)
	}

	// Con el paso engrosado: cuenta las ruedas y no nombra parada.
	e = withTyres(t, 9, 0)
	e.input.Discretization.FuelLiters, e.input.Budget.MaxCandidates = 0.01, 2_000
	if err := e.setStopService(1, nil, nil, &no); err != nil {
		t.Fatal(err)
	}
	stop := e.view().Stops[1]
	if stop.Limits.Kind != "unavailable" || stop.Tyres.Issue == nil || stop.Tyres.KeptLaps != 10 || run(t, e) || e.view().Cause != nil {
		t.Fatalf("%+v", stop)
	}
}

// Lo que dice la vista (rueda señalada o cantidad fuera de límites) es
// exactamente cuándo el recálculo no da plan.
func TestMarksSayWhenThereIsNoPlan(t *testing.T) {
	yes, no := true, false
	options := []*bool{nil, &yes, &no}
	plans, without := 0, 0
	for _, life := range []float64{0, 9, 15} {
		e := withTyres(t, life, 0)
		withFuel, _, minimum, _ := stopWithRoom(t, e)
		for code := 0; code < 81; code += 4 {
			for _, fuel := range []*Number{nil, numberOf(minimum), numberOf(minimum - 1)} {
				for i, weight := 0, 1; i < 4; i, weight = i+1, weight*3 {
					var amount *Number
					if i == withFuel {
						amount = fuel
					}
					if err := e.setStopService(uint32(i), amount, nil, options[code/weight%3]); err != nil {
						t.Fatal(err)
					}
				}
				stops := e.view().Stops
				marked := slices.IndexFunc(stops, func(s editStop) bool { return s.Tyres.Issue != nil })
				short := slices.ContainsFunc(stops, func(s editStop) bool { return s.Limits.Fuel.Issue != nil })
				feasible := run(t, e)
				if feasible != (marked < 0 && !short) {
					t.Fatal(life, code, marked, short)
				}
				if fuel == nil {
					cause := e.view().Cause
					if (cause != nil) != (marked >= 0) || cause != nil && int(cause.Stop) != marked {
						t.Fatal(life, code, cause, marked)
					}
				}
				if feasible {
					plans++
				} else {
					without++
				}
			}
		}
	}
	if plans < 30 || without < 30 {
		t.Fatal(plans, without)
	}
}

func TestSchedulesThatCannotBeEdited(t *testing.T) {
	solved, v, e := solve(t, shortRace(t, race, false))
	input := e.input
	broken := func(change func(*core.ResultV2)) bool {
		copied := solved
		copied.Result.Stints = slices.Clone(solved.Result.Stints)
		copied.Result.PitStops = slices.Clone(solved.Result.PitStops)
		change(&copied.Result)
		return newEditing(&input, &copied, &v, "Pilot") == nil
	}
	if broken(func(*core.ResultV2) {}) {
		t.Fatal("el plan sin cambios se edita")
	}
	for name, change := range map[string]func(*core.ResultV2){
		"tramo vacío":   func(r *core.ResultV2) { r.Stints[0] = 0 },
		"no acumulan":   func(r *core.ResultV2) { r.Stints[0]++; r.Stints[1]-- },
		"parada fuera":  func(r *core.ResultV2) { r.PitStops[0].Lap++ },
		"último vacío":  func(r *core.ResultV2) { r.Stints[len(r.Stints)-1] = 0; r.Stints[0]++ },
		"no cubre todo": func(r *core.ResultV2) { r.Stints[len(r.Stints)-1]-- },
	} {
		if !broken(change) {
			t.Error(name)
		}
	}
	// 240 vueltas pedidas y 236 recorridas: con calendario pero sin edición.
	_, v, e = solve(t, fuji(t))
	if v.Result.Timeline == nil || e != nil {
		t.Fatal("Fuji extendido")
	}
}

func TestRecalculationGrids(t *testing.T) {
	ve := shortRace(t, 236, true)
	ve.FuelCapacityLiters.Value = 82
	stints, stops := []uint32{43, 42, 42, 43, 42, 24}, []uint32{43, 85, 127, 170, 212}
	for _, move := range []int{-1, 0, 3, 4} {
		edited := core.EditedPlan{Stints: slices.Clone(stints), PitStopLaps: slices.Clone(stops)}
		if move >= 0 {
			edited.PitStopLaps[move]--
			edited.Stints[move]--
			edited.Stints[move+1]++
		}
		done := recalculatePlan(context.Background(), &ve, &edited, nil, "Pilot")
		if done.err != "" || !done.feasible || len(done.view.Result.Timeline.Pits) != 5 ||
			done.view.Result.Timeline.Pits[0].Lap != edited.PitStopLaps[0] {
			t.Fatal(move, done.err)
		}
	}
	fine := shortRace(t, 100, false)
	fine.FuelCapacityLiters.Value, fine.Discretization.FuelLiters, fine.Budget.MaxCandidates = 90, 0.25, 1
	edited := core.EditedPlan{Stints: []uint32{49, 51}, PitStopLaps: []uint32{49}}
	done := recalculatePlan(context.Background(), &fine, &edited, nil, "Pilot")
	if done.err != "" || done.feasible || *done.view.Result.Reason != reasonFineGrid {
		t.Fatalf("%s %+v", done.err, done.view.Result)
	}
}

func TestCalculationHonesty(t *testing.T) {
	coarse := fuji(t)
	coarse.Extra = map[string]any{}
	coarse.RaceLaps = 3
	coarse.Discretization = core.Discretization{FuelLiters: 0.1, VEPercent: 0.100_000_04}
	_, v, _ := solve(t, coarse)
	if *v.Result.Steps.FuelLiters != "0.8" || *v.Result.Steps.VEPercent != "0.8" || !v.Result.Degraded {
		t.Fatalf("%+v", v.Result)
	}
	scalar := func(change func(*core.Input)) core.Input {
		input := fuji(t)
		input.Extra = map[string]any{}
		change(&input)
		return input
	}
	// Sin plan y con el respaldo negado por las reglas: sin certificado.
	rules := scalar(func(i *core.Input) {
		one := 1
		i.RaceLaps, i.Budget.MaxCandidates, i.EventRules.MaxPitStops = 100, 1, &one
	})
	_, v, _ = solve(t, rules)
	if v.State != planPartial || v.Result.Certificate != nil || v.Result.Metrics != nil || v.Result.Timeline != nil ||
		*v.Result.Reason != reasonBudget {
		t.Fatalf("%+v", v.Result)
	}
	// Carrera larga: plan del respaldo, nunca presentado como probado.
	solved, v, _ := solve(t, scalar(func(i *core.Input) { i.RaceLaps = 240 }))
	r := v.Result
	if v.State != planPartial || *r.Certificate != certNotProven || solved.Certificate.Proof != nil || r.Degraded ||
		r.Metrics.Laps != 240 || r.Metrics.PitCount != 5 || len(r.Timeline.Stints) != 6 ||
		r.Metrics.TotalSeconds.float() != float64(solved.Result.Expected.TotalSeconds) ||
		r.Metrics.FuelReserveRealLaps.float() < r.Metrics.FuelReserveRequiredLaps.float()-1e-3 {
		t.Fatalf("%+v", r)
	}
	// Más paradas de las que caben en el calendario: se queda el resumen.
	_, v, _ = solve(t, scalar(func(i *core.Input) { i.RaceLaps = 960 }))
	if *v.Result.Certificate != certNotProven || v.Result.Timeline != nil || v.Result.Metrics.PitCount != 22 ||
		v.Result.Degraded || *v.Result.Steps.FuelLiters != "1.0" {
		t.Fatalf("%+v", v.Result)
	}
	// «Sin plan» probado en una rejilla engrosada dice en cuál.
	dry := scalar(func(i *core.Input) {
		i.RaceLaps, i.FuelCapacityLiters.Value, i.FuelPerLapLiters.Value = 5, 90, 200
		i.VECapacityPercent.Value, i.VEPerLapPercent.Value, i.Discretization.FuelLiters = 0, 0, 0.25
	})
	_, v, _ = solve(t, dry)
	if *v.Result.Certificate != certNoSolution || !v.Result.Degraded || v.Result.Steps.FuelLiters == nil ||
		*v.Result.Reason != reasonNoPlan {
		t.Fatalf("%+v", v.Result)
	}
}

func TestFormFollowsTheDraft(t *testing.T) {
	r := newRoot(t)
	s := r.state()
	a, b, c := "account-a", "account-b", "account-c"
	s.observe(&a, "", true)
	empty := must[view](t)(s.open())
	if empty.Form != nil || empty.File.Name != primaryName {
		t.Fatalf("%+v", empty)
	}
	// Sin entradas guardadas: los campos, y vacías las entradas.
	fields := eventFields()
	fields.Team, fields.VariantNote, fields.FuelCapacityLiters = "Local team", "Reviewed", "82"
	draft := must[view](t)(create(s, fields, nil))
	want := fields
	want.FuelCapacityLiters, want.PitTransitSeconds = "82.0", "25.0"
	if draft.Form.Fields != want || draft.Form.Inputs != (SolverFields{}) || draft.Events[0].HasInputs {
		t.Fatalf("%+v", draft.Form)
	}
	// Con un borrador, discard no deja evento ni formulario.
	if v := must[view](t)(s.discard(draft.Revision)); v.Form != nil || len(v.Events) != 0 {
		t.Fatalf("%+v", v)
	}
	pace, consumption := "90", "2"
	paced := must[view](t)(s.create(&createParams{Revision: s.revision, Fields: fields, BasePaceSeconds: &pace,
		FuelPerLapLiters: &consumption}, now))
	if paced.Form.Inputs != (SolverFields{BasePaceSeconds: "90.0", FuelPerLapLiters: "2.0"}) {
		t.Fatalf("%+v", paced.Form.Inputs)
	}
	saved := must[view](t)(s.save(paced.Revision))
	// Un segundo evento con entradas pasa a ser el activo y el plan empieza de
	// cero; cuenta ya en el borrador y discard lo quita.
	inputs := eventInputs()
	second := must[view](t)(create(s, eventFields(), &inputs))
	if activeEvent(second) == activeEvent(saved) || second.Events[0].HasInputs || !second.Events[1].HasInputs ||
		second.Plan.State != planUncalculated {
		t.Fatalf("%+v", second)
	}
	if v := must[view](t)(s.discard(second.Revision)); !sameJSON(t, v, saved) {
		t.Fatal("discard")
	}
	edited := eventFields()
	edited.Name, edited.Team = "Unsaved", "Draft team"
	draft = confirmInputsOf(t, s, edited, nil)
	if draft.Form.Fields.Team != "Draft team" || must[view](t)(r.state().open()).Form.Fields.Team != "Local team" {
		t.Fatal("el formulario es el del borrador, no el del archivo")
	}
	s.observe(&b, "", true)
	_, err := s.viewOpened()
	wantError(t, err, module.ErrDenied)
	if v := must[view](t)(s.open()); !sameJSON(t, v.Form, saved.Form) || s.view().File == nil {
		t.Fatalf("%+v", v.Form)
	}
	s.observe(&c, "", true)
	if s.view().File != nil {
		t.Fatal("sin sesión no hay archivo")
	}
}

// Calcular confirma las entradas de su evento, también sin solución; un fallo no
// confirma nada.
func TestComputeConfirmsItsInputs(t *testing.T) {
	r := newRoot(t)
	s := r.state()
	must[view](t)(s.open())
	plain := must[view](t)(create(s, eventFields(), nil))
	failed := computeForm(t, s, eventForm(func(f *ComputeForm) { f.Inputs.BasePaceSeconds = "0" }))
	if failed.Plan.State != planFailed || failed.Events[0].HasInputs || failed.Revision != plain.Revision ||
		!sameJSON(t, failed.Form, plain.Form) {
		t.Fatalf("%+v", failed)
	}
	none := computeForm(t, s, eventForm(func(f *ComputeForm) { f.Inputs.FuelPerLapLiters = "100" }))
	if none.Plan.State != planCalculated || !none.Events[0].HasInputs || none.Form.Inputs.FuelPerLapLiters != "100" {
		t.Fatalf("%+v", none)
	}
}

func TestMoreFileCases(t *testing.T) {
	r := newRoot(t)
	s, v := planned(t, r)
	r.write("other.json", document(t, "2.1.0", "event-9"))
	// Un destino que otro escribe es busy y no cambia nada.
	release := lockFile(t, r.file("held.json.lock"))
	_, err := chooseFile(s, modeSaveAs, r.file("held.json"))
	wantError(t, err, module.ErrBusy)
	release()
	// Un abrir fallido deja el plan calculado.
	_, err = chooseFile(s, modeOpen, r.file("missing.json"))
	wantError(t, err, errFileUnavailable)
	if !sameJSON(t, s.view(), v) {
		t.Fatal("cambió el plan")
	}
	// Lo guardado en otro archivo se sigue leyendo al volver a abrir la pantalla.
	moved := must[view](t)(chooseFile(s, modeSaveAs, r.file("moved.json")))
	again := must[view](t)(s.open())
	if again.File.Name != "moved.json" || again.Revision != moved.Revision || again.State != stateReady {
		t.Fatalf("%+v", again)
	}
	var doc map[string]any
	if err := json.Unmarshal(r.read("moved.json"), &doc); err != nil {
		t.Fatal(err)
	}
}

// Un archivo escrito a mano con un equipo que el formulario no puede enseñar: el
// cambio se señala sin su valor.
func TestStoredControlCharacterIsReportedWithoutItsValue(t *testing.T) {
	r := newRoot(t)
	s, _ := planned(t, r)
	must[view](t)(s.save(accept(t, s).Revision))
	next := *s.doc
	if err := next.Put("/events/0/team", core.Manual("a\x01b")); err != nil {
		t.Fatal(err)
	}
	r.write(primaryName, next.Bytes())
	plan := acceptedOf(t, must[view](t)(r.state().open()))
	i := slices.IndexFunc(plan.Changes, func(c change) bool { return c.Field == "team" })
	if plan.State != acceptedStale || i < 0 || *plan.Changes[i].Before != "" || plan.Changes[i].After != nil {
		t.Fatalf("%+v", plan.Changes)
	}
}
