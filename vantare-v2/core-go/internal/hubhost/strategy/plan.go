package strategy

// Las órdenes sobre el plan: calcular, editar, aceptar.

import (
	"context"
	"fmt"
	"time"

	"vantare/core/internal/hubhost/module"
	core "vantare/core/internal/strategy"
)

func (s *state) compute(p *computeParams) (view, error) {
	if err := s.requireEdit(p.Revision); err != nil {
		return view{}, err
	}
	if s.calc.running() {
		return view{}, module.ErrBusy
	}
	if s.calc.editPending() {
		return view{}, errEditPending
	}
	if s.doc == nil {
		return view{}, module.ErrRejected
	}
	event, variant, err := indices(s.doc, p.EventID, p.StrategyID)
	if err != nil {
		return view{}, err
	}
	if !s.isActive(p.EventID, event, p.StrategyID) {
		return view{}, module.ErrRejected
	}
	manual, err := manualWith(&p.Form.Fields, &p.Form.Inputs, writableText)
	if err != nil {
		return view{}, err
	}
	doc := *s.doc
	if err := s.calc.start(func(ctx context.Context) outcome {
		return compute(ctx, doc, event, variant, manual)
	}); err != nil {
		return view{}, err
	}
	return s.view(), nil
}

// cancelCalculation: un id antiguo no cambia nada y responde con la vista.
func (s *state) cancelCalculation(id uint32) (view, error) {
	if err := s.requireOpen(); err != nil {
		return view{}, err
	}
	if id == 0 {
		return view{}, module.ErrRejected
	}
	s.calc.cancel(id)
	return s.view(), nil
}

// edit cambia solo el plan que id nombra y solo en memoria.
func (s *state) edit(revision string, id uint32, change func(*editing) error) (view, error) {
	if err := s.requireEdit(revision); err != nil {
		return view{}, err
	}
	done, err := s.calc.edit(id, change)
	if err != nil {
		return view{}, err
	}
	if !done {
		return view{}, s.conflict()
	}
	return s.view(), nil
}

func (s *state) recalculate(revision string, id uint32) (view, error) {
	if err := s.requireEdit(revision); err != nil {
		return view{}, err
	}
	if !s.calc.names(id) {
		return view{}, s.conflict()
	}
	if err := s.calc.recalculate(); err != nil {
		return view{}, err
	}
	return s.view(), nil
}

func (s *state) resetEdit(revision string, id uint32) (view, error) {
	if err := s.requireEdit(revision); err != nil {
		return view{}, err
	}
	if !s.calc.reset(id) {
		return view{}, s.conflict()
	}
	return s.view(), nil
}

// accept copia en el documento, en memoria, el plan que id nombra con las
// entradas de las que salió.
func (s *state) accept(revision string, id uint32, now time.Time) (view, error) {
	if err := s.requireEdit(revision); err != nil {
		return view{}, err
	}
	current := &s.calc.view
	if !s.calc.names(id) {
		return view{}, s.conflict()
	}
	switch current.State {
	case planCalculating:
		return view{}, module.ErrBusy
	case planEdited:
		return view{}, errEditPending
	case planCalculated, planPartial:
	default:
		return view{}, errNotAcceptable
	}
	if current.Result == nil {
		return view{}, errNotAcceptable
	}
	result := *current.Result
	if s.doc == nil {
		return view{}, module.ErrRejected
	}
	event, variant, ok := activeIndices(s.doc)
	if !ok {
		return view{}, errNotAcceptable
	}
	manual := core.ReadManualEvent(s.doc, event, variant)
	entries := readForm(&manual)
	if entries == nil {
		return view{}, errNotAcceptable
	}
	plan := acceptedPlan{now.UTC().Format("2006-01-02T15:04:05Z"), *entries, result}
	if !planIsValid(&plan) {
		return view{}, errNotAcceptable
	}
	// Los textos se escriben ahora: una marca antigua se lee, no se copia.
	if !planIsWritable(&plan) {
		return view{}, errInvalidText
	}
	next := *s.doc
	if next.SchemaVersion() != core.SchemaVersionV2Plan {
		if next.Set("/schemaVersion", core.SchemaVersionV2Plan) != nil {
			return view{}, module.ErrRejected
		}
	}
	if next.Put(planPointer(event, variant), plan) != nil {
		return view{}, module.ErrRejected
	}
	if err := validateProjection(&next, errInvalidText); err != nil {
		return view{}, err
	}
	// El cálculo en pantalla sigue siendo el del plan.
	s.apply(&next)
	return s.view(), nil
}

func planPointer(event, variant int) string {
	return fmt.Sprintf("/events/%d/strategies/%d/acceptedPlan", event, variant)
}

// unaccept quita el plan de la variante activa. Con un cálculo en marcha es busy:
// su copia del documento lo devolvería al acabar.
func (s *state) unaccept(revision string) (view, error) {
	if err := s.requireEdit(revision); err != nil {
		return view{}, err
	}
	if s.calc.running() {
		return view{}, module.ErrBusy
	}
	if s.doc == nil {
		return view{}, module.ErrRejected
	}
	event, variant, ok := activeIndices(s.doc)
	if !ok || planOf(s.doc, event, variant) == nil {
		return view{}, errNoAcceptedPlan
	}
	next := *s.doc
	if next.Remove(planPointer(event, variant)) != nil {
		return view{}, module.ErrRejected
	}
	s.apply(&next)
	return s.view(), nil
}

// showAccepted quita la propuesta de la pantalla; el documento no cambia.
func (s *state) showAccepted(revision string) (view, error) {
	if err := s.requireRevision(revision); err != nil {
		return view{}, err
	}
	if s.accepted.active == nil {
		return view{}, errNoAcceptedPlan
	}
	s.calc.invalidate(false)
	return s.view(), nil
}

// poll aplica al borrador el documento de un cálculo terminado.
func (s *state) poll() {
	if doc := s.calc.poll(); doc != nil {
		s.apply(doc)
	}
}
