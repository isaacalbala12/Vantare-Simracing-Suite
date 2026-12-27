package strategy

// Edición en memoria del plan calculado: mover un límite o una parada, fijar a
// mano lo que carga, recalcular con eso como restricción o volver al último plan
// viable. El documento no se toca hasta aceptar.

import (
	"context"
	"math"
	"reflect"
	"slices"

	"vantare/core/internal/hubhost/module"
	core "vantare/core/internal/strategy"
)

type recalculation struct {
	view            planView
	feasible        bool
	unreachableStop *int
	err             string // vacío si el recálculo terminó
}

type editing struct {
	input core.Input
	pilot string
	// base es el último plan viable, al que vuelve reset; shown es lo que enseña
	// result sin nada pendiente.
	base, shown  planView
	baseSchedule core.EditedPlan
	edited       core.EditedPlan
	pending      bool
	err          *string
	fixed        []core.FixedStop // uno por parada de edited
	baseFixed    []core.FixedStop
	cause        *editCause
	// automatic es el último plan viable sin nada fijado.
	automatic         *automaticPlan
	automaticSchedule core.EditedPlan
	grid              core.Discretization
	// previous es el plan que había antes de «usar este plan».
	previous *editing
	// optimal es el horario que halló la búsqueda libre: solo ese puede decir que
	// es el más rápido. Vacío si las paradas las eligió la persona.
	optimal core.EditedPlan
}

// chosenByHand quita «el más rápido con estos datos» de un plan comprobado con
// las paradas que puso la persona.
func chosenByHand(view *planView) {
	if view.Result == nil || view.Result.Certificate == nil || *view.Result.Certificate != certProven {
		return
	}
	result, certificate, reason := *view.Result, certNotProven, reasonChosenStops
	result.Certificate, result.Reason = &certificate, &reason
	view.Result, view.State = &result, planPartial
}

func clonePlan(p core.EditedPlan) core.EditedPlan {
	return core.EditedPlan{Stints: slices.Clone(p.Stints), PitStopLaps: slices.Clone(p.PitStopLaps)}
}

func samePlan(a, b core.EditedPlan) bool {
	return slices.Equal(a.Stints, b.Stints) && slices.Equal(a.PitStopLaps, b.PitStopLaps)
}

func sameStop(a, b core.FixedStop) bool { return reflect.DeepEqual(a, b) }

func anyFixed(stops []core.FixedStop) bool {
	return slices.ContainsFunc(stops, func(s core.FixedStop) bool { return !s.IsAutomatic() })
}

// newEditing: solo un plan viable con calendario que el cálculo aceptaría de
// vuelta; nil si no.
func newEditing(input *core.Input, solved *core.SolverOutcome, view *planView, pilot string) *editing {
	result := &solved.Result
	if view.Result == nil || view.Result.Timeline == nil || !result.Feasible || len(result.Stints) == 0 ||
		len(result.PitStops)+1 != len(result.Stints) || len(result.PitStops) > pitLimit ||
		len(view.Result.Timeline.Pits) != len(result.PitStops) {
		return nil
	}
	schedule := core.EditedPlan{Stints: slices.Clone(result.Stints)}
	total := uint64(0)
	for i, laps := range result.Stints {
		total += uint64(laps)
		if laps == 0 || i < len(result.PitStops) && uint64(result.PitStops[i].Lap) != total {
			return nil
		}
	}
	if total != uint64(input.RaceLaps) {
		return nil
	}
	for _, p := range result.PitStops {
		schedule.PitStopLaps = append(schedule.PitStopLaps, p.Lap)
	}
	grid, err := core.ManualServiceGrid(input)
	if err != nil {
		return nil
	}
	return &editing{
		input: *input, pilot: pilot, base: *view, shown: *view,
		baseSchedule: schedule, edited: clonePlan(schedule),
		fixed: make([]core.FixedStop, len(schedule.PitStopLaps)), baseFixed: make([]core.FixedStop, len(schedule.PitStopLaps)),
		automatic: figuresOf(view), automaticSchedule: clonePlan(schedule), grid: grid,
		optimal: clonePlan(schedule),
	}
}

func (e *editing) view() editView {
	var pits []pit
	if e.base.Result != nil && e.base.Result.Timeline != nil {
		pits = e.base.Result.Timeline.Pits
	}
	out := editView{Error: e.err, Cause: e.cause, CanReset: e.changedSinceBase() || e.previous != nil}
	from := uint32(1)
	for _, laps := range e.edited.Stints {
		out.Stints = append(out.Stints, stint{from, from + laps - 1})
		from += laps
	}
	// Los límites siguen a cada cambio: se calculan al enseñar la edición.
	bounds, boundsErr := core.FixedStopBounds(&e.input, &e.edited, e.fixed)
	tyres, tyresErr := core.FixedStopTyres(&e.input, &e.edited, e.fixed)
	for i, lap := range e.edited.PitStopLaps {
		minLap, maxLap, ok := e.lapRange(i)
		if !ok || i >= len(pits) || i >= len(e.fixed) || tyresErr != nil || i >= len(tyres) {
			continue
		}
		planned, fixed := pits[i], e.fixed[i]
		or := func(f *core.F64, n Number) core.F64 {
			if f != nil {
				return *f
			}
			return core.F64(n.float())
		}
		// Sin fijar, una parada monta ruedas nuevas.
		seconds := numberOf(pitSeconds(&e.input, &core.PitDecision{
			Lap: lap, FuelLiters: or(fixed.FuelLiters, planned.FuelLiters), VEPercent: or(fixed.VEPercent, planned.VEPercent),
			ChangeTyres: fixed.ChangeTyres == nil || *fixed.ChangeTyres,
		}))
		if seconds == nil {
			continue
		}
		limits := stopLimits{Kind: "unavailable"}
		if boundsErr == nil && i < len(bounds) {
			fuel, okFuel := amountLimitsOf(&bounds[i].Fuel, float64(e.grid.FuelLiters))
			ve, okVE := amountLimitsOf(&bounds[i].VE, float64(e.grid.VEPercent))
			if okFuel && okVE {
				limits = stopLimits{"exact", fuel, ve}
			}
		}
		number := func(f *core.F64) *Number {
			if f == nil {
				return nil
			}
			return numberOf(float64(*f))
		}
		t := &tyres[i]
		tyre := stopTyres{LifeLaps: t.LifeLaps, ArrivalLaps: t.ArrivalLaps, KeptLaps: t.KeptLaps}
		if t.BeyondLife {
			issue := issueBeyondLife
			tyre.Issue = &issue
		}
		out.Stops = append(out.Stops, editStop{
			Lap: lap, MinLap: minLap, MaxLap: maxLap, FuelLiters: planned.FuelLiters, VEPercent: planned.VEPercent,
			Fixed:      stopFixed{number(fixed.FuelLiters), number(fixed.VEPercent), fixed.ChangeTyres},
			PitSeconds: *seconds, Limits: limits, Tyres: tyre,
		})
	}
	if e.automatic != nil && anyFixed(e.fixed) && samePlan(e.automaticSchedule, e.edited) {
		out.Automatic = e.automatic
	}
	return out
}

// changedSinceBase: hay algo que restablecer dentro de este plan.
func (e *editing) changedSinceBase() bool { return e.pending || !reflect.DeepEqual(e.shown, e.base) }

// planView es lo que se enseña sin trabajo en curso.
func (e *editing) planView(id *uint32) planView {
	state := e.shown.State
	if e.pending {
		state = planEdited
	}
	edit := e.view()
	return planView{State: state, ComputeID: id, Result: e.shown.Result, Edit: &edit}
}

// lapRange: de una vuelta tras la parada anterior a una antes de la siguiente.
func (e *editing) lapRange(i int) (uint32, uint32, bool) {
	laps := e.edited.PitStopLaps
	if i < 0 || i >= len(laps) {
		return 0, 0, false
	}
	first := uint32(1)
	if i > 0 {
		first = laps[i-1] + 1
	}
	last := e.input.RaceLaps
	if i+1 < len(laps) {
		last = laps[i+1]
	}
	last--
	return first, last, first <= last
}

// moveBoundary lleva el fin del tramo index a lap sin tocar los demás límites ni
// el total. Fuera de su rango se rechaza, nunca se recorta.
func (e *editing) moveBoundary(index, lap uint32) error {
	i := int(index)
	first, last, ok := e.lapRange(i)
	if !ok || lap < first || lap > last {
		return module.ErrRejected
	}
	if e.edited.PitStopLaps[i] == lap {
		return nil
	}
	e.edited.Stints[i] = lap - (first - 1)
	e.edited.Stints[i+1] = last + 1 - lap
	e.edited.PitStopLaps[i] = lap
	e.changed()
	return nil
}

func (e *editing) changed() { e.pending, e.err, e.cause = true, nil, nil }

// setStopService fija lo que hace una parada: nil lo deja al cálculo. Una
// cantidad que no vale sea cual sea el resto se rechaza; una válida se guarda
// aunque deje sin plan.
func (e *editing) setStopService(index uint32, fuel, ve *Number, changeTyres *bool) error {
	i := int(index)
	if i >= len(e.fixed) {
		return module.ErrRejected
	}
	wanted := core.FixedStop{ChangeTyres: changeTyres}
	var err error
	if wanted.FuelLiters, err = e.amount(amountFuel, fuel); err != nil {
		return err
	}
	if wanted.VEPercent, err = e.amount(amountVE, ve); err != nil {
		return err
	}
	if !sameStop(e.fixed[i], wanted) {
		e.fixed[i] = wanted
		e.changed()
	}
	return nil
}

func (e *editing) clearStopServices() {
	if anyFixed(e.fixed) {
		clear(e.fixed)
		e.changed()
	}
}

// amount es la cantidad como la tomará el cálculo, o el rechazo con las
// cantidades válidas más cercanas a cada lado.
func (e *editing) amount(name string, value *Number) (*core.F64, error) {
	if value == nil {
		return nil, nil
	}
	v := value.float()
	step, capacity := float64(e.grid.FuelLiters), float64(e.input.FuelCapacityLiters.Value)
	if name == amountVE {
		step, capacity = float64(e.grid.VEPercent), float64(e.input.VECapacityPercent.Value)
	}
	fixed := func(v float64) []core.FixedStop {
		f := core.F64(v)
		if name == amountVE {
			return []core.FixedStop{{VEPercent: &f}}
		}
		return []core.FixedStop{{FuelLiters: &f}}
	}
	refuse := func(reason string, below, above *Number) error {
		return &module.Error{Kind: "strategyInvalidStopService", Data: invalidStopData{name, reason, below, above}}
	}
	if step <= 0 {
		return nil, refuse(refusalNotInUse, nil, nil)
	}
	problem, err := core.CheckFixedStops(&e.input, fixed(v))
	if err != nil {
		return nil, module.ErrRejected
	}
	if problem == nil {
		out := core.F64(wholeUnits(v))
		return &out, nil
	}
	reason := refusalNegative
	switch {
	case problem.Problem == core.OffGrid:
		reason = refusalOffGrid
	case v >= 0:
		reason = refusalAboveCapacity
	}
	// Los vecinos se proponen por el paso y solo se ofrecen si el cálculo los toma.
	accepted := func(candidate float64) *Number {
		candidate = wholeUnits(candidate)
		if problem, err := core.CheckFixedStops(&e.input, fixed(candidate)); err != nil || problem != nil {
			return nil
		}
		return numberOf(candidate)
	}
	steps := math.Floor(math.Min(math.Max(v, 0), capacity) / step)
	if v >= 0 {
		return nil, refuse(reason, accepted(steps*step), accepted((steps+1)*step))
	}
	return nil, refuse(reason, nil, accepted(0))
}

// moveStop mueve una parada una vuelta.
func (e *editing) moveStop(index uint32, delta int8) error {
	i := int(index)
	if delta != -1 && delta != 1 || i >= len(e.edited.PitStopLaps) {
		return module.ErrRejected
	}
	lap := int64(e.edited.PitStopLaps[i]) + int64(delta)
	if lap < 0 || lap > math.MaxUint32 {
		return module.ErrRejected
	}
	return e.moveBoundary(index, uint32(lap))
}

func (e *editing) reset() {
	e.edited = clonePlan(e.baseSchedule)
	e.fixed = slices.Clone(e.baseFixed)
	e.shown = e.base
	e.pending, e.err, e.cause = false, nil, nil
}

// job es el recálculo con el calendario editado y lo fijado; trabaja sobre copias.
func (e *editing) job() job {
	input, edited, fixed, pilot := e.input, clonePlan(e.edited), slices.Clone(e.fixed), e.pilot
	return func(ctx context.Context) outcome {
		return outcome{recalculation: recalculatePlan(ctx, &input, &edited, fixed, pilot)}
	}
}

func (e *editing) apply(done *recalculation) {
	if done.err != "" {
		err := done.err
		e.err = &err
		return
	}
	if !samePlan(e.edited, e.optimal) {
		chosenByHand(&done.view)
	}
	if done.feasible {
		e.base = done.view
		e.baseSchedule = clonePlan(e.edited)
		e.baseFixed = slices.Clone(e.fixed)
		if figures := figuresOf(&done.view); figures != nil && !anyFixed(e.fixed) {
			e.automatic, e.automaticSchedule = figures, clonePlan(e.edited)
		}
	}
	e.cause = nil
	if done.unreachableStop != nil {
		e.cause = &editCause{"fixedAmountUnreachable", uint32(*done.unreachableStop)}
	}
	e.shown = done.view
	e.pending, e.err = false, nil
}

// wholeUnits son millonésimas enteras, sin cero negativo.
func wholeUnits(v float64) float64 {
	const units = 1_000_000.0
	return math.Round(v*units)/units + 0.0
}

// amountLimitsOf: paso cero es un recurso que el coche no usa. false si un número
// no puede viajar.
func amountLimitsOf(bounds *core.ResourceBounds, step float64) (*amountLimits, bool) {
	if step <= 0 {
		return &amountLimits{Kind: "unused"}, true
	}
	ok := true
	convert := func(r *core.AmountRange) *amountRange {
		if r == nil {
			return nil
		}
		low, high := numberOf(r.Min), numberOf(r.Max)
		if low == nil || high == nil {
			ok = false
			return nil
		}
		return &amountRange{*low, *high}
	}
	out := &amountLimits{Kind: "used", Arrival: convert(bounds.Arrival), Range: convert(bounds.Service)}
	if p := bounds.Problem; p != nil {
		var issue string
		switch p.Kind {
		case core.BelowMin:
			issue, out.FailLap = issueBelowMin, p.FailLap
		case core.AboveMax:
			issue = issueAboveMax
		default:
			issue = issueNoRange
		}
		out.Issue = &issue
	}
	return out, ok
}

// figuresOf son las cifras con las que se compara un plan con cantidades fijadas.
func figuresOf(view *planView) *automaticPlan {
	r := view.Result
	if r == nil || r.Timeline == nil || r.Metrics == nil {
		return nil
	}
	return &automaticPlan{r.Metrics.TotalSeconds, r.Timeline.FuelFinishLiters, r.Timeline.VEFinishPercent}
}

func recalculatePlan(ctx context.Context, input *core.Input, edited *core.EditedPlan, fixed []core.FixedStop, pilot string) *recalculation {
	done, err := core.RecalculateEditedPlanFixed(ctx, input, edited, fixed)
	if err != nil {
		return &recalculation{err: editError(err.Error())}
	}
	// El calendario editado es una restricción: un «sin solución» habla de él.
	view, err := project(input, &done.Outcome, pilot, true, done.Fallback)
	if err != nil {
		return &recalculation{err: editFailed}
	}
	// El plan lleva exactamente lo fijado: se marca para que aceptar lo conserve.
	if view.Result != nil && view.Result.Timeline != nil {
		pits := view.Result.Timeline.Pits
		for i := range min(len(pits), len(fixed)) {
			pits[i].Pinned = pinned{fixed[i].FuelLiters != nil, fixed[i].VEPercent != nil, fixed[i].ChangeTyres != nil}
		}
	}
	return &recalculation{view: view, feasible: done.Outcome.Result.Feasible, unreachableStop: done.UnreachableStop}
}

// editError traduce los textos fijos del cálculo; otro es un fallo sin más.
func editError(text string) string {
	switch text {
	case "invalid_edited_stint_schedule", "too_many_required_pit_windows":
		return editInvalidSchedule
	case "edited_stop_count_conflicts_with_event_rules":
		return editRulesConflict
	case "solver_did_not_preserve_edited_schedule":
		return editNotPreserved
	}
	return editFailed
}
