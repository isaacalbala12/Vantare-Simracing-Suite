package strategy

// Un cálculo cancelable por sesión.

import (
	"context"
	"strconv"
	"strings"
	"vantare/core/internal/guard"

	"vantare/core/internal/hubhost/module"
	core "vantare/core/internal/strategy"
)

// manualFields convierte los 13 campos, cada uno válido para text.
func manualFields(f *Fields, text func(string) bool) (core.ManualEvent, error) {
	for _, value := range []string{f.Name, f.DurationMinutes, f.FuelCapacityLiters, f.PitTransitSeconds, f.Track,
		f.Class, f.VariantName, f.VariantNote, f.VariantMode, f.StartAt, f.Team, f.DriverName, f.DriverInitials} {
		if !text(value) {
			return core.ManualEvent{}, errInvalidText
		}
	}
	return core.ManualEvent{
		Name: f.Name, DurationMinutes: f.DurationMinutes, FuelCapacityLiters: f.FuelCapacityLiters,
		PitTransitSeconds: f.PitTransitSeconds, Track: f.Track, Class: f.Class, VariantName: f.VariantName,
		VariantNote: f.VariantNote, VariantMode: f.VariantMode, StartAt: f.StartAt, Team: f.Team,
		DriverName: f.DriverName, DriverInitials: f.DriverInitials,
	}, nil
}

// manualWith añade las 15 entradas del cálculo, con la misma regla de textos.
func manualWith(f *Fields, in *SolverFields, text func(string) bool) (core.ManualEvent, error) {
	manual, err := manualFields(f, text)
	if err != nil {
		return manual, err
	}
	for _, e := range []struct {
		value string
		to    *string
	}{
		{in.BasePaceSeconds, &manual.BasePaceSeconds}, {in.FuelPerLapLiters, &manual.FuelPerLapLiters},
		{in.RaceLaps, &manual.RaceLaps}, {in.VECapacityPercent, &manual.VECapacityPercent},
		{in.VEPerLapPercent, &manual.VEPerLapPercent}, {in.TyreLifeLaps, &manual.TyreLifeLaps},
		{in.DegradationSeconds, &manual.DegradationSeconds}, {in.RefuelRate, &manual.RefuelRate},
		{in.VERate, &manual.VERate}, {in.TyreServiceSeconds, &manual.TyreServiceSeconds},
		{in.FormationSeconds, &manual.FormationSeconds}, {in.FuelStep, &manual.FuelStep},
		{in.VEStep, &manual.VEStep}, {in.ReserveLaps, &manual.ReserveLaps}, {in.ServiceMode, &manual.ServiceMode},
	} {
		if !text(e.value) {
			return manual, errInvalidText
		}
		*e.to = e.value
	}
	return manual, nil
}

// readForm es el formulario de lo que guarda el documento; nil si algún texto no
// cabe en el cable: nunca se corta ni se vacía.
func readForm(m *core.ManualEvent) *ComputeForm {
	for _, f := range core.AllManualFields() {
		if !validText(*m.Field(f)) {
			return nil
		}
	}
	return &ComputeForm{
		Fields{m.Name, m.DurationMinutes, m.FuelCapacityLiters, m.PitTransitSeconds, m.Track, m.Class,
			m.VariantName, m.VariantNote, m.VariantMode, m.StartAt, m.Team, m.DriverName, m.DriverInitials},
		SolverFields{m.BasePaceSeconds, m.FuelPerLapLiters, m.RaceLaps, m.VECapacityPercent, m.VEPerLapPercent,
			m.TyreLifeLaps, m.DegradationSeconds, m.RefuelRate, m.VERate, m.TyreServiceSeconds,
			m.FormationSeconds, m.FuelStep, m.VEStep, m.ReserveLaps, m.ServiceMode},
	}
}

var inputFieldNames = map[core.InputField]string{
	core.InputRaceLaps: "raceLaps", core.InputBasePace: "basePaceSeconds", core.InputPitTransit: "pitTransitSeconds",
	core.InputRefuelRate: "refuelRate", core.InputVERate: "veRate", core.InputTyreService: "tyreServiceSeconds",
	core.InputFormation: "formationSeconds", core.InputFuelCapacity: "fuelCapacityLiters",
	core.InputVECapacity: "veCapacityPercent", core.InputTyreLife: "tyreLifeLaps",
	core.InputFuelPerLap: "fuelPerLapLiters", core.InputVEPerLap: "vePerLapPercent",
	core.InputDegradation: "degradationSeconds", core.InputFuelStep: "fuelStep", core.InputVEStep: "veStep",
	core.InputServiceMode: "serviceMode",
}

// invalidField es el campo culpable de un rechazo del cálculo: el primero que no
// es el número que debe o el que nombre el propio cálculo. Sin inputs solo se
// miran los campos.
func invalidField(m *core.ManualEvent, inputs bool) *string {
	for _, f := range core.AllManualFields() {
		if (inputs || !f.IsScalar()) && notANumber(m, f) {
			return &fieldNames[f]
		}
	}
	if inputs {
		if name, ok := inputFieldNames[m.InputField()]; ok {
			return &name
		}
	}
	// El combustible no puede ser cero: lo rechaza el documento, sin decir cuál.
	for _, f := range []core.ManualField{core.FieldFuelCapacityLiters, core.FieldFuelPerLapLiters} {
		if value, ok := finiteNumber(strings.TrimSpace(*m.Field(f))); (inputs || !f.IsScalar()) && ok && value <= 0 {
			return &fieldNames[f]
		}
	}
	return nil
}

func notANumber(m *core.ManualEvent, f core.ManualField) bool {
	text := strings.TrimSpace(*m.Field(f))
	switch f {
	case core.FieldRaceLaps, core.FieldDurationMinutes:
		_, err := strconv.ParseUint(strings.TrimPrefix(text, "+"), 10, 32)
		return err != nil || strings.HasPrefix(text, "++")
	case core.FieldFuelCapacityLiters, core.FieldPitTransitSeconds:
	case core.FieldServiceMode:
		return false
	default:
		if !f.IsScalar() {
			return false
		}
	}
	_, ok := finiteNumber(text)
	return !ok
}

// reasonOf da el motivo cerrado solo desde hechos tipados del cálculo, nunca de
// su texto. constrained: hay reglas o un calendario editado.
func reasonOf(status core.OptimalityStatus, fallback core.Fallback, constrained bool) *planReason {
	var reason planReason
	switch {
	case status == core.Proven:
		return nil
	case status == core.NoSolution && constrained:
		reason = reasonUnsatisfiable
	case status == core.NoSolution:
		reason = reasonNoPlan
	case fallback.Kind == core.FallbackRefused && fallback.Refusal.Reason == core.GreedyNotScalar:
		reason = reasonFineGrid
	default:
		reason = reasonBudget
	}
	return &reason
}

func hasRules(input *core.Input) bool {
	rules := &input.EventRules
	return rules.MinPitStops != nil || rules.MaxPitStops != nil || len(rules.RequiredWindows) > 0 || len(rules.Extra) > 0
}

// El cálculo redondea los pasos a 1e-6; por encima, los ha engrosado.
const stepTolerance = 1e-6

var errCalculation = &failure{err: errorFailed}

type failure struct {
	err   planError
	field *string
}

func (f *failure) Error() string { return "strategy: " + string(f.err) }

// numbers convierte decimales del cálculo y recuerda si alguno no puede viajar.
type numbers struct{ bad bool }

func (n *numbers) of(v float64) Number {
	out := numberOf(v)
	if out == nil {
		n.bad = true
		return "0.0"
	}
	return *out
}

// project escribe en el cable la respuesta del cálculo.
func project(input *core.Input, outcome *core.SolverOutcome, pilot string, constrained bool, fallback core.Fallback) (planView, error) {
	status, result := outcome.Certificate.Status, &outcome.Result
	var cert *certificate
	switch {
	case status == core.Proven:
		c := certProven
		cert = &c
	case status == core.NotProven && result.Feasible:
		c := certNotProven
		cert = &c
	case status == core.NoSolution:
		c := certNoSolution
		cert = &c
	}
	grid, err := core.ManualServiceGrid(input)
	if err != nil {
		return planView{}, errCalculation
	}
	var n numbers
	step := func(v float64) *Number {
		if !(v > 0) {
			return nil
		}
		out := n.of(v)
		return &out
	}
	coarser := func(step, requested float64) bool {
		if requested == 0 {
			requested = 1
		}
		return step > 0 && step-requested > stepTolerance
	}
	calculated := &calculationView{
		Certificate: cert,
		Steps:       serviceSteps{step(float64(grid.FuelLiters)), step(float64(grid.VEPercent))},
		Degraded: coarser(float64(grid.FuelLiters), float64(input.Discretization.FuelLiters)) ||
			coarser(float64(grid.VEPercent), float64(input.Discretization.VEPercent)),
		Reason: reasonOf(status, fallback, constrained),
	}
	if result.Feasible {
		if calculated.Metrics, err = metricsOf(input, result, &n); err != nil {
			return planView{}, err
		}
		if len(result.PitStops) <= pitLimit && len(result.Stints) <= pitLimit+1 {
			if calculated.Timeline, err = timelineOf(input, result, pilot, &n); err != nil {
				return planView{}, err
			}
		}
	}
	if n.bad {
		return planView{}, errCalculation
	}
	state := planCalculated
	if status == core.NotProven {
		state = planPartial
	}
	return planView{State: state, Result: calculated}, nil
}

func metricsOf(input *core.Input, result *core.ResultV2, n *numbers) (*metrics, error) {
	var actual *Number
	if reserve := result.Reserve; reserve != nil {
		if reserve.Fuel.EffectiveLapsAvailable {
			v := n.of(float64(reserve.Fuel.EffectiveLaps))
			actual = &v
		}
	} else if perLap := float64(input.FuelPerLapLiters.Value); perLap > 0 {
		v := n.of(float64(result.FuelRemainingLiters) / perLap)
		actual = &v
	}
	required := 0.0
	switch v := get(input.FuelReserve, "laps", "value").(type) {
	case core.F64:
		required = float64(v)
	case float64:
		required = v
	case int64:
		required = float64(v)
	case uint64:
		required = float64(v)
	}
	laps := uint64(0)
	for _, l := range result.Stints {
		laps += uint64(l)
	}
	if laps > 0xffff_ffff {
		return nil, errCalculation
	}
	return &metrics{
		TotalSeconds: n.of(float64(result.Expected.TotalSeconds)), Laps: uint32(laps),
		PitCount: uint32(len(result.PitStops)), FuelReserveRealLaps: actual,
		FuelReserveRequiredLaps: n.of(required),
	}, nil
}

func timelineOf(input *core.Input, result *core.ResultV2, pilot string, n *numbers) (*timeline, error) {
	out := &timeline{
		Pilot: pilot, BasePaceSeconds: n.of(float64(input.BaseLapSeconds.Value)),
		FuelStartLiters: n.of(float64(result.FuelStartLiters)), FuelFinishLiters: n.of(float64(result.FuelRemainingLiters)),
		VEStartPercent: n.of(float64(result.VEStartPercent)), VEFinishPercent: n.of(float64(result.VERemainingPercent)),
	}
	lap := uint64(0)
	for _, length := range result.Stints {
		from := lap + 1
		lap += uint64(length)
		if from > 0xffff_ffff || lap > 0xffff_ffff {
			return nil, errCalculation
		}
		out.Stints = append(out.Stints, stint{uint32(from), uint32(lap)})
	}
	for _, p := range result.PitStops {
		service := pitService(p.ServiceMode)
		if service != serviceParallel && service != serviceSequential {
			return nil, errCalculation
		}
		decision := core.PitDecision{Lap: p.Lap, FuelLiters: p.FuelLiters, VEPercent: p.VEPercent, ChangeTyres: p.ChangeTyres}
		out.Pits = append(out.Pits, pit{
			Lap: p.Lap, FuelLiters: n.of(float64(p.FuelLiters)), VEPercent: n.of(float64(p.VEPercent)),
			ChangeTyres: p.ChangeTyres, Service: service, PitSeconds: n.of(pitSeconds(input, &decision)),
		})
	}
	return out, nil
}

// outcome es lo que entrega el trabajo: un cálculo (documento, plan y calendario
// editable, o fail) o un recálculo de la edición.
type outcome struct {
	doc           *core.Document
	view          planView
	editing       *editing
	fail          *failure
	recalculation *recalculation
	comparison    *compared
}

type job func(context.Context) outcome

type worker struct {
	id         uint32
	generation uint64
	cancel     context.CancelFunc
	done       chan outcome // un solo envío; nil si el trabajo entró en pánico
}

type calculation struct {
	nextID     uint32
	generation uint64
	worker     *worker
	view       planView
	editing    *editing
	// comparison va aparte del plan; nil si no se está comparando.
	comparison *comparisonView
}

func (c *calculation) running() bool { return c.worker != nil }

func (c *calculation) editPending() bool { return c.editing != nil && c.editing.pending }

// cancel solo cancela el cálculo que se nombra; otro id es antiguo y se ignora.
// Un recálculo cancelado deja la edición pendiente, como estaba.
func (c *calculation) cancel(id uint32) {
	// También cierra una comparación ya calculada.
	if c.comparison != nil && c.comparison.ComputeID == id {
		c.dropComparison()
		return
	}
	if c.view.State != planCalculating || !c.names(id) {
		return
	}
	if c.editing != nil {
		c.stopWorker()
		c.showEdit(&id)
		return
	}
	c.invalidate(false)
}

func (c *calculation) names(id uint32) bool {
	return c.view.ComputeID != nil && *c.view.ComputeID == id
}

func (c *calculation) invalidate(edited bool) {
	c.stopWorker()
	c.editing, c.comparison = nil, nil
	state := planUncalculated
	if edited && c.view.State != planUncalculated {
		state = planPendingChanges
	}
	c.view = planView{State: state}
}

// stopWorker descarta lo que traiga el trabajo en curso.
func (c *calculation) stopWorker() {
	c.generation++
	if c.worker != nil {
		c.worker.cancel()
	}
}

func (c *calculation) showEdit(id *uint32) {
	if c.editing != nil {
		c.view = c.editing.planView(id)
	}
}

func (c *calculation) start(run job) error {
	id, err := c.spawn(run)
	if err != nil {
		return err
	}
	c.editing, c.comparison = nil, nil
	c.view = planView{State: planCalculating, ComputeID: &id}
	return nil
}

// recalculate recalcula el calendario editado en el mismo hueco, con otro id.
func (c *calculation) recalculate() error {
	if c.editing == nil || !c.editing.pending {
		return module.ErrRejected
	}
	return c.recalculateWith(c.editing.job())
}

func (c *calculation) recalculateWith(run job) error {
	if c.editing == nil {
		return module.ErrRejected
	}
	view := c.editing.planView(nil)
	id, err := c.spawn(run)
	if err != nil {
		return err
	}
	view.ComputeID, view.State = &id, planCalculating
	c.view, c.comparison = view, nil
	return nil
}

func (c *calculation) spawn(run job) (uint32, error) {
	if c.running() {
		return 0, module.ErrBusy
	}
	if c.nextID++; c.nextID == 0 {
		c.nextID = 1
	}
	ctx, cancel := context.WithCancel(context.Background())
	w := &worker{id: c.nextID, generation: c.generation, cancel: cancel, done: make(chan outcome, 1)}
	// Un pánico del cálculo es un fallo del cálculo, no del Hub: done se cierra
	// sin resultado.
	guard.Go("cálculo de estrategia", func() {
		defer close(w.done)
		w.done <- run(ctx)
	})
	c.worker = w
	return w.id, nil
}

// edit aplica change al calendario del plan id. false: ese plan ya no está o no
// se puede editar; mientras recalcula, busy.
func (c *calculation) edit(id uint32, change func(*editing) error) (bool, error) {
	if !c.names(id) || c.editing == nil {
		return false, nil
	}
	if c.view.State == planCalculating {
		return false, module.ErrBusy
	}
	if err := change(c.editing); err != nil {
		return false, err
	}
	c.dropComparison()
	c.showEdit(&id)
	return true, nil
}

// reset descarta la edición y vuelve al último plan viable.
func (c *calculation) reset(id uint32) bool {
	if !c.names(id) || c.editing == nil {
		return false
	}
	if c.view.State == planCalculating {
		c.stopWorker()
	}
	c.dropComparison()
	if previous := c.editing.previous; previous != nil && !c.editing.changedSinceBase() {
		c.editing = previous
	} else {
		c.editing.reset()
	}
	c.showEdit(&id)
	return true
}

// poll recoge el trabajo terminado y da el documento que confirmó.
func (c *calculation) poll() *core.Document {
	if c.worker == nil {
		return nil
	}
	select {
	case out, ok := <-c.worker.done:
		return c.finish(out, ok)
	default:
		return nil
	}
}

func (c *calculation) finish(out outcome, ok bool) *core.Document {
	w := c.worker
	c.worker = nil
	w.cancel()
	if c.generation != w.generation {
		return nil
	}
	id := w.id
	switch {
	case c.comparison != nil && c.comparison.ComputeID == id:
		if ok && out.comparison != nil {
			c.comparison.State, c.comparison.Fewer, c.comparison.More = comparisonReady, out.comparison.fewer, out.comparison.more
		} else {
			c.comparison.State = comparisonFailed
		}
	case ok && out.recalculation != nil:
		if c.editing != nil {
			c.editing.apply(out.recalculation)
		}
		c.showEdit(&id)
	case ok && out.fail == nil:
		c.editing = out.editing
		c.view = out.view
		c.view.ComputeID = &id
		return out.doc
	case ok:
		c.failed(id, out.fail)
	case c.editing != nil:
		c.editing.apply(&recalculation{err: editFailed})
		c.showEdit(&id)
	default:
		c.failed(id, errCalculation)
	}
	return nil
}

func (c *calculation) failed(id uint32, f *failure) {
	err := f.err
	c.view = planView{State: planFailed, ComputeID: &id, Error: &err, ErrorField: f.field}
}

// close cancela el trabajo y espera a que acabe.
func (c *calculation) close() {
	if c.worker != nil {
		c.worker.cancel()
		<-c.worker.done
		c.worker = nil
	}
}

// unpaired señala la mitad que falta de la energía virtual, que se puede dejar
// entera a cero pero no a medias: el cálculo lo rechaza sin nombrar el dato.
func unpaired(in *core.Input) *string {
	capacity, perLap := in.VECapacityPercent.Value, in.VEPerLapPercent.Value
	if (capacity == 0) == (perLap == 0) {
		return nil
	}
	name := inputFieldNames[core.InputVECapacity]
	if perLap == 0 {
		name = inputFieldNames[core.InputVEPerLap]
	}
	return &name
}

// compute confirma el formulario sobre una copia del documento y la calcula.
func compute(ctx context.Context, doc core.Document, event, variant int, manual core.ManualEvent) outcome {
	invalid := func() outcome {
		return outcome{fail: &failure{errorInvalidInput, invalidField(&manual, true)}}
	}
	input, err := manual.Prepare(&doc, event, variant)
	if err != nil {
		return invalid()
	}
	prepared, err := core.PrepareManual(input)
	if err != nil {
		return invalid()
	}
	if validateProjection(&doc, errInvalidText) != nil {
		return outcome{fail: &failure{err: errorInvalidInput}}
	}
	solved, err := core.CalculateDetailed(ctx, &prepared, core.SourceOpen)
	if err != nil {
		if field := unpaired(prepared.Input()); field != nil {
			return outcome{fail: &failure{errorInvalidInput, field}}
		}
		return outcome{fail: errCalculation}
	}
	pilot := strings.TrimSpace(manual.DriverName)
	view, err := project(prepared.Input(), &solved.Outcome, pilot, hasRules(prepared.Input()), solved.Fallback)
	if err != nil {
		return outcome{fail: errCalculation}
	}
	edit := newEditing(prepared.Input(), &solved.Outcome, &view, pilot)
	if edit != nil {
		v := edit.view()
		view.Edit = &v
	}
	return outcome{doc: &doc, view: view, editing: edit}
}
