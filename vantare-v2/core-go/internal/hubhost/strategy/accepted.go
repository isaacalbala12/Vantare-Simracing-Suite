package strategy

// El plan aceptado: el que una persona eligió, guardado en el documento con las
// entradas de las que salió, para ver un cambio de datos sin borrar el plan.

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"vantare/core/internal/hubhost/strict"
	"vantare/core/internal/jsonx"
	core "vantare/core/internal/strategy"
)

const (
	// Un texto cambiado más largo viaja sin valor: nunca se corta.
	changeTextLimit = 64
	pitLimit        = 16
	maxRaceLaps     = 100_000
)

// planIsValid son las comprobaciones de todo plan guardado.
func planIsValid(plan *acceptedPlan) bool {
	result := &plan.Result
	m, t := result.Metrics, result.Timeline
	if m == nil || t == nil || result.Certificate == nil {
		return false
	}
	switch *result.Certificate {
	case certProven:
		if result.Reason != nil {
			return false
		}
	case certNotProven:
		// La pantalla solo admite estos dos para un plan con calendario.
		if result.Reason == nil || *result.Reason != reasonBudget && *result.Reason != reasonFineGrid {
			return false
		}
	default:
		return false
	}
	if len(t.Stints) != len(t.Pits)+1 || len(t.Pits) > pitLimit {
		return false
	}
	from := uint32(1)
	for i, s := range t.Stints {
		if s.FromLap != from || s.ToLap < s.FromLap || s.ToLap > maxRaceLaps {
			return false
		}
		from = s.ToLap + 1
		if i < len(t.Pits) && t.Pits[i].Lap != s.ToLap {
			return false
		}
	}
	numbers := []Number{m.TotalSeconds, m.FuelReserveRequiredLaps, t.BasePaceSeconds, t.FuelStartLiters,
		t.FuelFinishLiters, t.VEStartPercent, t.VEFinishPercent}
	for _, n := range []*Number{m.FuelReserveRealLaps, result.Steps.FuelLiters, result.Steps.VEPercent} {
		if n != nil {
			numbers = append(numbers, *n)
		}
	}
	for _, p := range t.Pits {
		numbers = append(numbers, p.FuelLiters, p.VEPercent, p.PitSeconds)
	}
	if slices.ContainsFunc(numbers, func(n Number) bool { return !(n.float() >= 0) }) {
		return false
	}
	_, err := manualWith(&plan.Entries.Fields, &plan.Entries.Inputs, validText)
	return err == nil && validText(plan.AcceptedAt) && isRFC3339(plan.AcceptedAt) && validText(t.Pilot)
}

// planIsWritable: un plan que se acepta ahora no copia marcas engañosas.
func planIsWritable(plan *acceptedPlan) bool {
	_, err := manualWith(&plan.Entries.Fields, &plan.Entries.Inputs, writableText)
	return err == nil && writableText(plan.AcceptedAt) &&
		(plan.Result.Timeline == nil || writableText(plan.Result.Timeline.Pilot))
}

// isRFC3339: la fecha como la escribe la pantalla y además real:
// AAAA-MM-DDTHH:MM:SS, fracción opcional y `Z` o `±HH:MM`.
func isRFC3339(text string) bool {
	if len(text) < 20 {
		return false
	}
	for i := range 19 {
		c := text[i]
		switch i {
		case 4, 7:
			if c != '-' {
				return false
			}
		case 10:
			if c != 'T' {
				return false
			}
		case 13, 16:
			if c != ':' {
				return false
			}
		default:
			if c < '0' || c > '9' {
				return false
			}
		}
	}
	rest := text[19:]
	if fraction, ok := strings.CutPrefix(rest, "."); ok {
		rest = strings.TrimLeft(fraction, "0123456789")
		if rest == fraction {
			return false
		}
	}
	if rest != "Z" {
		if len(rest) != 6 || rest[0] != '+' && rest[0] != '-' || rest[3] != ':' {
			return false
		}
		hours, errH := strconv.ParseUint(rest[1:3], 10, 8)
		minutes, errM := strconv.ParseUint(rest[4:], 10, 8)
		if errH != nil || errM != nil || hours > 23 || minutes > 59 {
			return false
		}
	}
	head := text[:19]
	if head[17:] == "60" { // segundo intercalar, que chrono admite
		head = head[:17] + "59"
	}
	_, err := time.Parse("2006-01-02T15:04:05", head)
	return err == nil
}

var errNotOurPlan = errors.New("strategy: plan guardado no válido")

// readPlan es el plan guardado en una variante: nil si no hay, error si lo que
// hay no es un plan válido o el esquema no los admite.
func readPlan(variant any, schemaAllows bool) (*acceptedPlan, error) {
	stored := get(variant, "acceptedPlan")
	if stored == nil {
		return nil, nil
	}
	if !schemaAllows {
		return nil, errNotOurPlan
	}
	data, err := jsonx.Marshal(stored)
	if err != nil {
		return nil, errNotOurPlan
	}
	plan := &acceptedPlan{}
	if strict.Unmarshal(data, plan) != nil || !planIsValid(plan) {
		return nil, errNotOurPlan
	}
	return plan, nil
}

// planOf es el plan válido de la variante (event, variant), si lo tiene.
func planOf(doc *core.Document, event, variant int) *acceptedPlan {
	plan, err := readPlan(item(get(item(get(doc.Value(), "events"), event), "strategies"), variant), true)
	if err != nil {
		return nil
	}
	return plan
}

func numericField(f core.ManualField) bool {
	switch f {
	case core.FieldServiceMode:
		return false
	case core.FieldDurationMinutes, core.FieldFuelCapacityLiters, core.FieldPitTransitSeconds:
		return true
	}
	return f.IsScalar()
}

// finiteNumber lee un número como str::parse::<f64> de Rust, solo si es finito.
func finiteNumber(s string) (float64, bool) {
	if strings.ContainsAny(s, "xX_") {
		return 0, false
	}
	n, err := strconv.ParseFloat(s, 64)
	return n, err == nil && !math.IsNaN(n) && !math.IsInf(n, 0)
}

// sameEntry: `1.83` y `1.830` son el mismo número; un texto se compara tal cual.
func sameEntry(f core.ManualField, before, after string) bool {
	before, after = strings.TrimSpace(before), strings.TrimSpace(after)
	if before == after {
		return true
	}
	if !numericField(f) {
		return false
	}
	a, okA := finiteNumber(before)
	b, okB := finiteNumber(after)
	const epsilon = 0x1p-52
	return okA && okB && math.Abs(a-b) <= epsilon*math.Max(math.Abs(a), math.Abs(b))
}

// shownText es el texto de un cambio si puede viajar: corto y sin marcas.
func shownText(text string) *string {
	if len(text) > changeTextLimit || !writableText(text) {
		return nil
	}
	return &text
}

// changesBetween son las entradas que difieren de la copia, en el orden del
// formulario. Nombres y notas son etiquetas: nunca dejan viejo un plan.
func changesBetween(copy *ComputeForm, now *core.ManualEvent) list[change] {
	out := list[change]{}
	before, err := manualWith(&copy.Fields, &copy.Inputs, validText)
	if err != nil {
		return out
	}
	for _, f := range core.AllManualFields() {
		if f == core.FieldName || f == core.FieldVariantName || f == core.FieldVariantNote {
			continue
		}
		a, b := *before.Field(f), *now.Field(f)
		if !sameEntry(f, a, b) {
			out = append(out, change{fieldNames[f], shownText(a), shownText(b)})
		}
	}
	return out
}

func pitDecision(p *pit) core.PitDecision {
	return core.PitDecision{
		Lap: p.Lap, FuelLiters: core.F64(p.FuelLiters.float()), VEPercent: core.F64(p.VEPercent.float()),
		ChangeTyres: p.ChangeTyres,
	}
}

// decisionOf es el plan como lo toma el replay: largos de tramo y paradas.
func decisionOf(stints []uint32, pits []core.PitDecision) core.DecisionVector {
	decision := core.DecisionVector{PitStops: pits}
	for i, laps := range stints {
		decision.Stints = append(decision.Stints, core.StintDecision{Index: i, Laps: laps})
	}
	return decision
}

// pitSeconds es lo que dura una parada tal como la tarifa el modelo: tránsito más
// servicio, a la vez o seguido. Una prueba lo ata al replay.
func pitSeconds(input *core.Input, p *core.PitDecision) float64 {
	cost := &input.PitCost
	fuel := float64(p.FuelLiters) / float64(cost.RefuelRateLPerS.Value)
	ve := float64(p.VEPercent) / float64(cost.VERatePPerS.Value)
	tyres := 0.0
	if p.ChangeTyres {
		tyres = float64(cost.TyreSeconds.Value)
	}
	service := fuel + ve + tyres
	if cost.ServiceMode == "parallel" {
		service = rustMax(rustMax(fuel, ve), tyres)
	}
	return float64(cost.TransitSeconds.Value) + service
}

// rustMax es f64::max: ignora un NaN.
func rustMax(a, b float64) float64 {
	if math.IsNaN(a) {
		return b
	}
	if math.IsNaN(b) {
		return a
	}
	return math.Max(a, b)
}

// reach dice si el plan aceptado aún llega a meta con los datos de ahora: nil si
// llega. El plan sale con la carga con la que se aceptó y no se repara.
func reach(doc *core.Document, event, variant int, plan *acceptedPlan) *unreachable {
	other := &unreachable{Cause: causeOther}
	t := plan.Result.Timeline
	if t == nil {
		return other
	}
	scratch := *doc
	manual := core.ReadManualEvent(doc, event, variant)
	input, err := manual.Prepare(&scratch, event, variant)
	if err != nil {
		return other
	}
	if _, err := core.PrepareManual(input); err != nil {
		return other
	}
	var stints []uint32
	total := uint64(0)
	for _, s := range t.Stints {
		laps := s.ToLap - s.FromLap + 1
		stints = append(stints, laps)
		total += uint64(laps)
	}
	if total != uint64(input.RaceLaps) {
		return &unreachable{Cause: causeSchedule}
	}
	var pits []core.PitDecision
	for i := range t.Pits {
		pits = append(pits, pitDecision(&t.Pits[i]))
	}
	decision := decisionOf(stints, pits)
	replay, err := core.ReplayDecisionV2WithResources(&input, &decision, t.FuelStartLiters.float(), t.VEStartPercent.float())
	if err != nil {
		return other
	}
	if replay.Feasible {
		return nil
	}
	cause := causeOther
	if len(replay.Reasons) > 0 {
		switch replay.Reasons[0].Code {
		case "resource_exhausted":
			cause = causeResource
		case "reserve_not_met":
			cause = causeReserve
		}
	}
	out := &unreachable{Cause: cause}
	if cause == causeResource && replay.Failure != nil {
		lap := replay.Failure.Lap
		out.FailLap = &lap
	}
	return out
}

// inspection es lo que se calcula una vez por documento.
type inspection struct {
	marks  []string // una por evento
	active *activePlan
}

// activePlan es el plan aceptado de la variante activa con lo que dicen los datos.
type activePlan struct {
	eventID, variantID string
	plan               *acceptedPlan
	changes            list[change]
	unreachable        *unreachable
}

func inspect(doc *core.Document) inspection {
	var out inspection
	root := doc.Value()
	activeEvent, _ := get(root, "activeEventId").(string)
	for i, event := range arr(get(root, "events")) {
		mark := markNone
		for j, v := range arr(get(event, "strategies")) {
			plan, err := readPlan(v, true)
			if err != nil || plan == nil {
				continue
			}
			now := core.ReadManualEvent(doc, i, j)
			changes := changesBetween(&plan.Entries, &now)
			if len(changes) > 0 {
				mark = markStale
			} else if mark == markNone {
				mark = markAccepted
			}
			eventID, _ := get(event, "id").(string)
			variantID, _ := get(v, "id").(string)
			activeVariant, _ := get(event, "activeStrategyId").(string)
			if eventID == activeEvent && variantID == activeVariant {
				active := &activePlan{eventID: eventID, variantID: variantID, plan: plan, changes: changes}
				if len(changes) > 0 {
					active.unreachable = reach(doc, i, j, plan)
				}
				out.active = active
			}
		}
		out.marks = append(out.marks, mark)
	}
	return out
}

func sameCalendar(a, b *calculationView) bool {
	if a.Timeline == nil || b.Timeline == nil {
		return false
	}
	return slices.Equal(a.Timeline.Stints, b.Timeline.Stints) &&
		slices.EqualFunc(a.Timeline.Pits, b.Timeline.Pits, func(x, y pit) bool {
			return x.Lap == y.Lap && x.FuelLiters.float() == y.FuelLiters.float() &&
				x.VEPercent.float() == y.VEPercent.float() && x.ChangeTyres == y.ChangeTyres && x.Service == y.Service
		})
}

// compare enfrenta la propuesta al plan aceptado; nil sin propuesta con plan.
func compare(accepted, proposal *calculationView) *comparison {
	if proposal == nil || proposal.Metrics == nil || accepted.Metrics == nil {
		return nil
	}
	delta := numberOf(proposal.Metrics.TotalSeconds.float() - accepted.Metrics.TotalSeconds.float())
	if delta == nil {
		return nil
	}
	return &comparison{sameCalendar(accepted, proposal), *delta}
}

func (a *activePlan) view(saved bool, proposal *calculationView) acceptedView {
	state := acceptedFresh
	if len(a.changes) > 0 {
		state = acceptedStale
		if a.unreachable != nil {
			state = acceptedUnreachable
		}
	}
	return acceptedView{
		State: state, AcceptedAt: a.plan.AcceptedAt, Saved: saved, Result: a.plan.Result,
		Changes: a.changes, Unreachable: a.unreachable, Compare: compare(&a.plan.Result, proposal),
	}
}

// isSaved dice si el archivo tiene este mismo plan para la variante.
func isSaved(doc *core.Document, observed []byte, active *activePlan) bool {
	if observed == nil {
		return false
	}
	if bytes.Equal(observed, doc.Bytes()) {
		return true
	}
	if !json.Valid(observed) {
		return false
	}
	saved, err := core.ParseValue(observed)
	if err != nil {
		return false
	}
	plan := func(value any) []byte {
		stored := get(find(arr(get(find(arr(get(value, "events")), active.eventID), "strategies")), active.variantID), "acceptedPlan")
		if stored == nil {
			return nil
		}
		data, err := jsonx.Marshal(stored)
		if err != nil {
			return nil
		}
		return data
	}
	a, b := plan(saved), plan(doc.Value())
	return a != nil && bytes.Equal(a, b)
}
