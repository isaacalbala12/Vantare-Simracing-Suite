package strategy

// Porta strategy_editing_tests.rs y strategy_calculation_tests.rs.

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"os"
	"reflect"
	"slices"
	"testing"

	"vantare/core/internal/hubhost/module"
	core "vantare/core/internal/strategy"
)

func fuji(t testing.TB) core.Input {
	t.Helper()
	data, err := os.ReadFile("../../../../native/strategy/testdata/fuji-1450-input.json")
	if err != nil {
		t.Fatal(err)
	}
	var input core.Input
	if err := json.Unmarshal(data, &input); err != nil {
		t.Fatal(err)
	}
	// El tope de candidatos, no el reloj, acaba la búsqueda.
	input.Budget.P95Millis, input.Budget.MaxCandidates = 60_000, 250_000
	return input
}

// shortRace es Fuji como lo arma el formulario (sin extra), con un depósito de
// unas seis vueltas para que una carrera corta tenga varias paradas.
func shortRace(t testing.TB, laps uint32, ve bool) core.Input {
	input := fuji(t)
	input.Extra = map[string]any{}
	input.RaceLaps = laps
	input.FuelCapacityLiters.Value = 12
	if !ve {
		input.VECapacityPercent.Value, input.VEPerLapPercent.Value = 0, 0
	}
	return input
}

func solve(t testing.TB, input core.Input) (core.SolverOutcome, planView, *editing) {
	t.Helper()
	prepared, err := core.PrepareManual(input)
	if err != nil {
		t.Fatal(err)
	}
	solved, err := core.CalculateDetailed(context.Background(), &prepared, core.SourceOpen)
	if err != nil {
		t.Fatal(err)
	}
	v, err := project(prepared.Input(), &solved.Outcome, "Pilot", hasRules(prepared.Input()), solved.Fallback)
	if err != nil {
		t.Fatal(err)
	}
	return solved.Outcome, v, newEditing(prepared.Input(), &solved.Outcome, &v, "Pilot")
}

const race = 24

func editable(t testing.TB) *editing {
	t.Helper()
	_, _, e := solve(t, shortRace(t, race, false))
	if e == nil {
		t.Fatal("sin plan editable")
	}
	return e
}

func stopLaps(e *editing) []uint32 { return slices.Clone([]uint32(e.edited.PitStopLaps)) }

// run recalcula la edición como el trabajador; true si hay plan.
func run(t testing.TB, e *editing) bool {
	t.Helper()
	done := e.job()(context.Background()).recalculation
	if done.err != "" {
		t.Fatal(done.err)
	}
	e.apply(done)
	return done.feasible
}

// fiveLapStints lleva el plan a tramos de cinco vueltas y lo recalcula: queda
// sitio en cada parada para más de una cantidad.
func fiveLapStints(t testing.TB, e *editing) *editing {
	t.Helper()
	for i, lap := range []uint32{5, 10, 15, 20} {
		if err := e.moveBoundary(uint32(i), lap); err != nil {
			t.Fatal(err)
		}
	}
	if !run(t, e) || e.view().CanReset {
		t.Fatal("cinco vueltas caben en el depósito")
	}
	return e
}

func TestBoundaries(t *testing.T) {
	e := editable(t)
	before := stopLaps(e)
	if len(before) < 2 {
		t.Fatal("hacen falta dos paradas")
	}
	stop := e.view().Stops[0]
	if err := e.moveBoundary(0, stop.Lap); err != nil || e.pending || e.view().CanReset {
		t.Fatal("moverla a donde está no cambia nada")
	}
	if err := e.moveBoundary(0, stop.Lap+1); err != nil {
		t.Fatal(err)
	}
	after := stopLaps(e)
	v := e.view()
	if after[0] != before[0]+1 || !slices.Equal(after[1:], before[1:]) || !e.pending || !v.CanReset ||
		v.Stints[0].FromLap != 1 || v.Stints[len(v.Stints)-1].ToLap != race {
		t.Fatal(after)
	}
	total := uint32(0)
	for i, s := range v.Stints {
		if i > 0 && v.Stints[i-1].ToLap+1 != s.FromLap {
			t.Fatal("tramos no contiguos")
		}
		total += s.ToLap - s.FromLap + 1
	}
	if total != race {
		t.Fatal(total)
	}
	e.reset()
	for i := range e.view().Stops {
		s := e.view().Stops[i]
		index, held := uint32(i), stopLaps(e)
		for _, bad := range []uint32{0, s.MinLap - 1, s.MaxLap + 1, race, race + 1, math.MaxUint32} {
			if !errors.Is(e.moveBoundary(index, bad), module.ErrRejected) || !slices.Equal(stopLaps(e), held) {
				t.Fatal("parada", i, "a", bad)
			}
		}
		for _, edge := range []uint32{s.MinLap, s.MaxLap} {
			if err := e.moveBoundary(index, edge); err != nil || slices.Contains(e.edited.Stints, 0) {
				t.Fatal(edge, err)
			}
		}
		e.reset()
	}
	count := uint32(len(before))
	if !errors.Is(e.moveBoundary(count, 1), module.ErrRejected) {
		t.Fatal("tras el último tramo no hay límite")
	}
	for _, delta := range []int8{0, 2, -2, math.MinInt8, math.MaxInt8} {
		if !errors.Is(e.moveStop(1, delta), module.ErrRejected) {
			t.Fatal(delta)
		}
	}
	if !errors.Is(e.moveStop(math.MaxUint32, 1), module.ErrRejected) {
		t.Fatal("parada inexistente")
	}
	// Todas lo más tarde y lo antes posible: nunca se cruzan ni llegan a meta.
	for i := int(count) - 1; i >= 0; i-- {
		for e.moveStop(uint32(i), 1) == nil {
		}
	}
	pushed := stopLaps(e)
	for i := 1; i < len(pushed); i++ {
		if pushed[i] != pushed[i-1]+1 {
			t.Fatal(pushed)
		}
	}
	if pushed[len(pushed)-1] != race-1 {
		t.Fatal(pushed)
	}
	for i := range count {
		for e.moveStop(i, -1) == nil {
		}
	}
	for i, lap := range stopLaps(e) {
		if lap != uint32(i+1) {
			t.Fatal(stopLaps(e))
		}
	}
}

func TestOnlyAPlanWithAScheduleCanBeEdited(t *testing.T) {
	if _, _, e := solve(t, shortRace(t, 3, false)); e == nil || len(e.view().Stops) != 0 ||
		e.moveBoundary(0, 1) == nil || e.moveStop(0, 1) == nil {
		t.Fatal("un solo tramo no tiene límites")
	}
	many := shortRace(t, 30, false)
	many.FuelCapacityLiters.Value = 4 // dos vueltas por depósito
	solved, v, e := solve(t, many)
	if len(solved.Result.PitStops) <= pitLimit || v.Result.Timeline != nil || e != nil {
		t.Fatal("más de 16 paradas no se editan")
	}
	if v.Result.Metrics.PitCount <= pitLimit || v.Result.Metrics.Laps != 30 {
		t.Fatal(v.Result.Metrics)
	}
	dry := shortRace(t, 5, false)
	dry.FuelCapacityLiters.Value = 1
	if solved, _, e := solve(t, dry); solved.Result.Feasible || e != nil {
		t.Fatal("un plan inviable no se edita")
	}
}

func TestRecalculate(t *testing.T) {
	e := editable(t)
	amounts := func() (out []Number) {
		for _, s := range e.view().Stops {
			out = append(out, s.FuelLiters, s.VEPercent)
		}
		return out
	}
	held := amounts()
	stop := e.view().Stops[0]
	lap := stop.Lap + 1
	if stop.Lap > stop.MinLap {
		lap = stop.Lap - 1
	}
	if err := e.moveBoundary(0, lap); err != nil || !slices.Equal(amounts(), held) {
		t.Fatal("las cantidades no se mueven con la vuelta")
	}
	edited := e.view()
	schedule := clonePlan(e.edited)
	recalculated, err := core.RecalculateEditedPlanFixed(context.Background(), &e.input, &schedule, nil)
	expected := recalculated.Outcome
	if err != nil {
		t.Fatal(err)
	}
	done := e.job()(context.Background()).recalculation
	timeline := done.view.Result.Timeline
	if done.err != "" || !done.feasible || !slices.Equal(timeline.Stints, edited.Stints) ||
		done.view.Result.Metrics.TotalSeconds.float() != float64(*expected.CostSeconds) {
		t.Fatal(done.err)
	}
	e.apply(done)
	v := e.planView(nil)
	if e.pending || v.State == planEdited || !slices.Equal(v.Edit.Stints, edited.Stints) || v.Edit.CanReset {
		t.Fatalf("%+v", v.Edit)
	}
	e.reset()
	if !slices.Equal(e.view().Stints, edited.Stints) {
		t.Fatal("reset vuelve al recalculado")
	}
}

// «El más rápido» es del horario que halló la búsqueda, no del que pone la
// persona; de vuelta en el suyo, lo vuelve a ser.
func TestMovedStopsAreNoLongerTheFastest(t *testing.T) {
	e := editable(t)
	if *e.planView(nil).Result.Certificate != certProven {
		t.Fatal("el plan de partida no está comprobado")
	}
	stop := e.view().Stops[0]
	lap := stop.Lap + 1
	if stop.Lap > stop.MinLap {
		lap = stop.Lap - 1
	}
	recalculateAt := func(lap uint32) planView {
		t.Helper()
		if err := e.moveBoundary(0, lap); err != nil {
			t.Fatal(err)
		}
		if !run(t, e) {
			t.Fatal("sin plan con esa parada")
		}
		return e.planView(nil)
	}
	moved := recalculateAt(lap)
	if moved.State != planPartial || *moved.Result.Certificate != certNotProven || *moved.Result.Reason != reasonChosenStops {
		t.Fatal(moved.State, moved.Result.Certificate, moved.Result.Reason)
	}
	back := recalculateAt(stop.Lap)
	if back.State != planCalculated || *back.Result.Certificate != certProven || back.Result.Reason != nil {
		t.Fatal(back.State, back.Result.Certificate, back.Result.Reason)
	}
}

func TestScheduleWithoutSolutionAndErrors(t *testing.T) {
	e := editable(t)
	base := e.planView(nil)
	stops := e.view().Stops
	index := 0
	for i, s := range stops {
		if s.MaxLap-s.Lap >= stops[index].MaxLap-stops[index].Lap {
			index = i
		}
	}
	if err := e.moveBoundary(uint32(index), stops[index].MaxLap); err != nil {
		t.Fatal(err)
	}
	if run(t, e) {
		t.Fatal("un tramo más largo que el depósito no tiene plan")
	}
	shown := e.planView(nil)
	if *shown.Result.Certificate != certNoSolution || *shown.Result.Reason != reasonUnsatisfiable ||
		shown.Result.Metrics != nil || shown.Result.Timeline != nil || !shown.Edit.CanReset {
		t.Fatalf("%+v", shown.Result)
	}
	e.reset()
	if !reflect.DeepEqual(e.planView(nil), base) {
		t.Fatal("reset no vuelve al plan viable")
	}

	if err := e.moveStop(0, 1); err != nil {
		t.Fatal(err)
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if got := e.job()(cancelled).recalculation; got.err != editFailed {
		t.Fatal(got.err)
	}
	minimum := len(e.edited.PitStopLaps) + 1
	e.input.EventRules.MinPitStops = &minimum
	done := e.job()(context.Background()).recalculation
	if done.err != editRulesConflict {
		t.Fatal(done.err)
	}
	e.apply(done)
	if !e.pending || *e.view().Error != editRulesConflict {
		t.Fatal("la edición sigue pendiente con su error")
	}
	if err := e.moveStop(0, -1); err != nil || e.view().Error != nil {
		t.Fatal("otro cambio quita el error")
	}
	for text, want := range map[string]string{
		"invalid_edited_stint_schedule": editInvalidSchedule, "too_many_required_pit_windows": editInvalidSchedule,
		"edited_stop_count_conflicts_with_event_rules": editRulesConflict,
		"solver_did_not_preserve_edited_schedule":      editNotPreserved, "otra": editFailed,
	} {
		if editError(text) != want {
			t.Error(text)
		}
	}
}

func TestStopAmountRefusals(t *testing.T) {
	e := editable(t)
	f := func(v float64) *Number {
		if math.IsNaN(v) {
			return nil
		}
		return numberOf(v)
	}
	for _, c := range []struct {
		value        float64
		reason       string
		below, above float64
	}{
		// El depósito es de 12 L y el cálculo carga litros enteros.
		{7.5, refusalOffGrid, 7, 8}, {11.25, refusalOffGrid, 11, 12}, {0.0004, refusalOffGrid, 0, 1},
		{12.5, refusalAboveCapacity, 12, math.NaN()}, {90, refusalAboveCapacity, 12, math.NaN()},
		{math.MaxFloat64, refusalAboveCapacity, 12, math.NaN()},
		{-1, refusalNegative, math.NaN(), 0}, {-0.5, refusalNegative, math.NaN(), 0},
	} {
		err := e.setStopService(0, numberOf(c.value), nil, nil)
		var refused *module.Error
		if !errors.As(err, &refused) || refused.Kind != "strategyInvalidStopService" {
			t.Fatal(c.value, err)
		}
		want := invalidStopData{amountFuel, c.reason, f(c.below), f(c.above)}
		if !reflect.DeepEqual(refused.Data, want) || e.pending {
			t.Errorf("%v: %+v", c.value, refused.Data)
		}
	}
	// Este coche no usa energía virtual; una parada que no existe se rechaza.
	err := e.setStopService(0, nil, numberOf(1), nil)
	var refused *module.Error
	if !errors.As(err, &refused) || refused.Data.(invalidStopData).Reason != refusalNotInUse {
		t.Fatal(err)
	}
	if !errors.Is(e.setStopService(99, nil, nil, nil), module.ErrRejected) {
		t.Fatal("parada 99")
	}
	// -0 es 0, y el combustible se mira antes que la energía.
	if err := e.setStopService(0, numberOf(math.Copysign(0, -1)), nil, nil); err != nil || *e.view().Stops[0].Fixed.FuelLiters != "0.0" {
		t.Fatal(err)
	}
	err = e.setStopService(0, numberOf(7.5), numberOf(1), nil)
	if !errors.As(err, &refused) || refused.Data.(invalidStopData).Amount != amountFuel {
		t.Fatal(err)
	}

	_, _, withVE := solve(t, shortRace(t, race, true))
	for _, stop := range withVE.view().Stops {
		ve := stop.Limits.VE
		if stop.Limits.Kind != "exact" || ve.Kind != "used" || ve.Range.Min.float() > stop.VEPercent.float() ||
			stop.VEPercent.float() > ve.Range.Max.float() {
			t.Fatalf("%+v", stop.Limits)
		}
	}
	if err := withVE.setStopService(0, nil, numberOf(97), nil); err != nil || *withVE.view().Stops[0].Fixed.VEPercent != "97.0" {
		t.Fatal(err)
	}
	err = withVE.setStopService(0, nil, numberOf(103), nil)
	if !errors.As(err, &refused) || !reflect.DeepEqual(refused.Data, invalidStopData{amountVE, refusalAboveCapacity, numberOf(100), nil}) {
		t.Fatal(err)
	}
}

// stopWithRoom es una parada que admite más de una cantidad.
func stopWithRoom(t testing.TB, e *editing) (int, float64, float64, float64) {
	t.Helper()
	for i, s := range e.view().Stops {
		r := s.Limits.Fuel.Range
		if r == nil || !(r.Min.float() < r.Max.float()) {
			continue
		}
		other := s.FuelLiters.float() - 1
		if s.FuelLiters.float() < r.Max.float() {
			other = s.FuelLiters.float() + 1
		}
		return i, other, r.Min.float(), r.Max.float()
	}
	t.Fatal("ninguna parada admite dos cantidades")
	return 0, 0, 0, 0
}

func TestFixedAmounts(t *testing.T) {
	e := fiveLapStints(t, editable(t))
	v := e.view()
	if v.Cause != nil || v.Automatic != nil {
		t.Fatal("nada fijado todavía")
	}
	for _, s := range v.Stops {
		if s.Fixed != (stopFixed{}) || s.Limits.Kind != "exact" || s.Limits.VE.Kind != "unused" {
			t.Fatalf("%+v", s)
		}
	}
	automatic := e.planView(nil)
	at, amount, minimum, _ := stopWithRoom(t, e)
	index := uint32(at)

	// Menos del mínimo: se guarda, y la vista dice en qué vuelta se queda seco.
	if minimum < 1 {
		t.Fatal("hace falta sitio por debajo")
	}
	if err := e.setStopService(index, numberOf(minimum-1), nil, nil); err != nil {
		t.Fatal(err)
	}
	limits := e.view().Stops[at].Limits.Fuel
	if limits.Range.Min.float() != minimum || *limits.Issue != issueBelowMin || limits.FailLap == nil ||
		*limits.FailLap <= e.view().Stops[at].Lap || *limits.FailLap > race {
		t.Fatalf("%+v", limits)
	}
	if run(t, e) {
		t.Fatal("no hay plan con tan poco")
	}
	if got := e.view(); got.Cause == nil || got.Cause.Stop != index || got.Cause.Kind != "fixedAmountUnreachable" || got.Error != nil {
		t.Fatalf("%+v", got.Cause)
	}
	e.reset()

	if err := e.setStopService(index, numberOf(amount), nil, nil); err != nil {
		t.Fatal(err)
	}
	if e.view().Cause != nil || !run(t, e) {
		t.Fatal("con una cantidad que cabe hay plan")
	}
	got := e.planView(nil)
	for i, p := range got.Result.Timeline.Pits {
		if p.Pinned != (pinned{FuelLiters: i == at}) {
			t.Fatal(i, p.Pinned)
		}
	}
	edit := got.Edit
	if got.State == planEdited || got.Result.Timeline.Pits[at].FuelLiters.float() != amount || edit.CanReset ||
		edit.Cause != nil || edit.Stops[at].Fixed.FuelLiters.float() != amount ||
		edit.Stops[at].PitSeconds != got.Result.Timeline.Pits[at].PitSeconds ||
		edit.Automatic.TotalSeconds != automatic.Result.Metrics.TotalSeconds {
		t.Fatalf("%+v", edit)
	}
	if err := e.setStopService(index, nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	if e.moveStop(0, 1) != nil && e.moveStop(0, -1) != nil {
		t.Fatal("no se mueve")
	}
	e.reset()
	if !reflect.DeepEqual(e.planView(nil), got) {
		t.Fatal("reset vuelve al plan con lo fijado")
	}
	e.clearStopServices()
	if !e.pending || anyFixed(e.fixed) {
		t.Fatal("volver a automático")
	}

	// Un paso que el cálculo engrosa no tiene límites, pero cuenta las ruedas.
	coarse := editable(t)
	coarse.input.Discretization.FuelLiters = 0.01
	for _, s := range coarse.view().Stops {
		if s.Limits.Kind != "unavailable" || s.Limits.Fuel != nil {
			t.Fatalf("%+v", s.Limits)
		}
	}
}

func TestKeptTyres(t *testing.T) {
	input := shortRace(t, race, false)
	input.TyreLifeLaps.Value = 10
	_, _, base := solve(t, input)
	e := fiveLapStints(t, base)
	type tyres struct {
		arrival, kept uint32
		beyond        bool
	}
	count := func() (out []tyres) {
		for _, s := range e.view().Stops {
			out = append(out, tyres{s.Tyres.ArrivalLaps, s.Tyres.KeptLaps, s.Tyres.Issue != nil})
		}
		return out
	}
	fresh, last := tyres{5, 10, false}, tyres{5, 9, false}
	if !slices.Equal(count(), []tyres{fresh, fresh, fresh, last}) || *e.view().Stops[0].Tyres.LifeLaps != 10 {
		t.Fatal(count())
	}
	before := e.planView(nil)
	no := false
	if err := e.setStopService(1, nil, nil, &no); err != nil {
		t.Fatal(err)
	}
	v := e.planView(nil)
	if !e.pending || v.State != planEdited || !reflect.DeepEqual(v.Result, before.Result) ||
		!slices.Equal(count(), []tyres{fresh, fresh, {10, 15, false}, last}) || v.Edit.Automatic == nil {
		t.Fatal(count())
	}
	// Sin los 30 s de las ruedas: solo tránsito y repostaje.
	stop := v.Edit.Stops[1]
	want := 25 + stop.FuelLiters.float()/float64(e.input.PitCost.RefuelRateLPerS.Value)
	if math.Abs(before.Edit.Stops[1].PitSeconds.float()-55) > 1e-6 || math.Abs(stop.PitSeconds.float()-want) > 1e-6 {
		t.Fatal(stop.PitSeconds, want)
	}
	// Con ruedas que duran nueve, conservarlas no tiene plan y se señala.
	e.input.TyreLifeLaps.Value = 9
	if got := count()[1]; !got.beyond {
		t.Fatal(got)
	}
	if run(t, e) {
		t.Fatal("diez vueltas con ruedas de nueve")
	}
	if edit := e.view(); edit.Cause == nil || edit.Cause.Stop != 1 {
		t.Fatalf("%+v", edit.Cause)
	}
}

// --- El cálculo ---

func TestCalculationReportsWhatTheSolverDid(t *testing.T) {
	solved, v, _ := solve(t, fuji(t))
	r := v.Result
	if v.State != planPartial || *r.Certificate != certNotProven || *r.Steps.FuelLiters != "1.0" ||
		*r.Steps.VEPercent != "1.0" || r.Degraded || r.Metrics.Laps != 236 || r.Metrics.PitCount != 5 ||
		len(solved.Result.Stints) != 6 || len(r.Timeline.Stints) != 6 || len(r.Timeline.Pits) != 5 ||
		r.Timeline.Stints[0].FromLap != 1 || r.Timeline.Stints[5].ToLap != 236 || *r.Reason != reasonBudget {
		t.Fatalf("%+v", r)
	}
	_, v, _ = solve(t, shortRace(t, race, false))
	if *v.Result.Steps.FuelLiters != "1.0" || v.Result.Steps.VEPercent != nil || v.Result.Degraded || v.Result.Reason != nil {
		t.Fatalf("%+v", v.Result)
	}
	tiny := shortRace(t, race, false)
	tiny.Discretization.FuelLiters = 0.999_999_9
	if _, v, _ = solve(t, tiny); v.Result.Degraded {
		t.Fatal("el redondeo a millonésimas no engrosa")
	}
	impossible := shortRace(t, 5, false)
	impossible.FuelCapacityLiters.Value = 1
	_, v, _ = solve(t, impossible)
	if v.State != planCalculated || *v.Result.Certificate != certNoSolution || *v.Result.Reason != reasonNoPlan ||
		v.Result.Metrics != nil || v.Result.Timeline != nil {
		t.Fatalf("%+v", v.Result)
	}
}

func TestReasonComesOnlyFromTypedFacts(t *testing.T) {
	refused := func(r core.GreedyReason) core.Fallback {
		return core.Fallback{Kind: core.FallbackRefused, Refusal: core.GreedyRefusal{Reason: r}}
	}
	none := core.Fallback{Kind: core.FallbackNotApplicable}
	for _, c := range []struct {
		status      core.OptimalityStatus
		fallback    core.Fallback
		constrained bool
		want        planReason
	}{
		{core.Proven, none, false, ""},
		{core.Proven, refused(core.GreedyNotScalar), true, ""},
		{core.NoSolution, none, true, reasonUnsatisfiable},
		{core.NoSolution, none, false, reasonNoPlan},
		{core.NotProven, refused(core.GreedyNotScalar), false, reasonFineGrid},
		{core.NotProven, refused(core.GreedyMaxStops), true, reasonBudget},
		{core.NotProven, core.Fallback{Kind: core.FallbackApplied}, false, reasonBudget},
		{core.NotProven, none, true, reasonBudget},
	} {
		got := planReason("")
		if r := reasonOf(c.status, c.fallback, c.constrained); r != nil {
			got = *r
		}
		if got != c.want {
			t.Error(c, got)
		}
	}
	// Los nombres de campo son las 28 claves del cable.
	form := cleanForm()
	data, err := marshal(form)
	if err != nil || len(fieldNames) != len(core.AllManualFields()) {
		t.Fatal(err)
	}
	var wire map[string]map[string]string
	if err := json.Unmarshal(data, &wire); err != nil {
		t.Fatal(err)
	}
	for _, name := range fieldNames {
		_, a := wire["fields"][name]
		_, b := wire["inputs"][name]
		if a == b {
			t.Error(name)
		}
	}
}

// Cancelar no libera el hueco hasta que el trabajo acaba ni publica lo tardío.
func TestOneCalculationAtATime(t *testing.T) {
	c := calculation{view: planView{State: planUncalculated}}
	defer c.close()
	observed := make(chan bool, 1)
	release := make(chan struct{})
	if err := c.start(func(ctx context.Context) outcome {
		<-release
		observed <- ctx.Err() != nil
		return outcome{doc: &core.Document{}, view: planView{State: planCalculated}}
	}); err != nil {
		t.Fatal(err)
	}
	if c.view.State != planCalculating || c.poll() != nil {
		t.Fatal("sigue en marcha")
	}
	c.cancel(*c.view.ComputeID)
	if !errors.Is(c.start(nil), module.ErrBusy) {
		t.Fatal("el hueco sigue ocupado")
	}
	close(release)
	out, ok := <-c.worker.done
	if c.finish(out, ok) != nil || !<-observed || c.view.State != planUncalculated || c.running() {
		t.Fatalf("%+v", c.view)
	}
	// close cancela y espera.
	stopped := false
	if err := c.start(func(ctx context.Context) outcome {
		<-ctx.Done()
		stopped = true
		return outcome{fail: errCalculation}
	}); err != nil {
		t.Fatal(err)
	}
	c.close()
	if !stopped || c.running() {
		t.Fatal("close no esperó")
	}
}

// Un pánico del cálculo es un fallo; el de un recálculo deja la edición
// pendiente con su error; uno cancelado o antiguo no se aplica.
func TestPanicsAndLateRecalculations(t *testing.T) {
	c := calculation{view: planView{State: planUncalculated}}
	defer c.close()
	wait := func() *core.Document {
		out, ok := <-c.worker.done
		return c.finish(out, ok)
	}
	if err := c.start(func(context.Context) outcome { panic("boom") }); err != nil {
		t.Fatal(err)
	}
	if wait() != nil || c.view.State != planFailed || *c.view.Error != errorFailed {
		t.Fatalf("%+v", c.view)
	}
	c.editing = editable(t)
	c.showEdit(ptr(uint32(1)))
	if err := c.editing.moveStop(0, 1); err != nil {
		t.Fatal(err)
	}
	if err := c.recalculateWith(func(context.Context) outcome { panic("boom") }); err != nil {
		t.Fatal(err)
	}
	if wait() != nil || c.view.State != planEdited || *c.view.Edit.Error != editFailed || !c.editPending() {
		t.Fatalf("%+v", c.view)
	}
	for _, stop := range []func(uint32){c.cancel, func(id uint32) { c.reset(id) }} {
		if c.editing.pending == false {
			if err := c.editing.moveStop(0, 1); err != nil {
				t.Fatal(err)
			}
		}
		release := make(chan struct{})
		if err := c.recalculateWith(func(context.Context) outcome {
			<-release
			return outcome{recalculation: &recalculation{err: editRulesConflict}}
		}); err != nil {
			t.Fatal(err)
		}
		busy, err := c.edit(*c.view.ComputeID, func(*editing) error { return nil })
		if busy || !errors.Is(err, module.ErrBusy) {
			t.Fatal("editar recalculando es busy")
		}
		stop(*c.view.ComputeID)
		shown := c.view
		close(release)
		wait()
		if !reflect.DeepEqual(c.view, shown) {
			t.Fatal("se aplicó un resultado descartado")
		}
	}
	if done, err := c.edit(999, nil); done || err != nil || c.reset(999) {
		t.Fatal("un id antiguo no toca nada")
	}
}
