package strategy

// Comparar el plan que se ve con el mejor de una parada menos y de una más. La
// respuesta va aparte del plan: no toca el documento ni el plan en pantalla, y se
// tira en cuanto cambian.

import (
	"context"

	"vantare/core/internal/hubhost/module"
	core "vantare/core/internal/strategy"
)

const (
	comparisonCalculating = "calculating"
	comparisonReady       = "ready"
	comparisonFailed      = "failed"

	alternativeRules    = "rules"
	alternativeNoPlan   = "noPlan"
	alternativeNotFound = "notFound"
)

type comparisonView struct {
	ComputeID uint32       `json:"computeId"`
	State     string       `json:"state"`
	Fewer     *alternative `json:"fewer"`
	More      *alternative `json:"more"`
}

// alternative es el mejor plan con Stops paradas, o por qué no lo hay.
type alternative struct {
	Stops       uint32           `json:"stops"`
	Unavailable *string          `json:"unavailable"`
	Result      *calculationView `json:"result"`
	editing     *editing         // con el que «usar este plan» sigue adelante
}

type compared struct{ fewer, more *alternative }

// compareJob busca, con los mismos datos y reglas, el mejor plan con una parada
// menos y con una más que el de e. nil en un lado: ese número no existe.
func compareJob(e *editing) job {
	input, pilot, stops := e.input, e.pilot, len(e.edited.PitStopLaps)
	return func(ctx context.Context) outcome {
		var out compared
		for _, side := range []struct {
			stops int
			to    **alternative
		}{{stops - 1, &out.fewer}, {stops + 1, &out.more}} {
			if side.stops < 0 || side.stops > pitLimit {
				continue
			}
			found, err := bestWith(ctx, &input, side.stops, pilot)
			if err != nil {
				return outcome{fail: errCalculation}
			}
			*side.to = found
		}
		return outcome{comparison: &out}
	}
}

// bestWith fija el número de paradas con las reglas mínima y máxima.
func bestWith(ctx context.Context, input *core.Input, stops int, pilot string) (*alternative, error) {
	out := &alternative{Stops: uint32(stops)}
	refuse := func(why string) (*alternative, error) {
		out.Unavailable = &why
		return out, nil
	}
	rules := input.EventRules
	if rules.MinPitStops != nil && stops < *rules.MinPitStops || rules.MaxPitStops != nil && stops > *rules.MaxPitStops {
		return refuse(alternativeRules)
	}
	constrained := *input
	constrained.EventRules.MinPitStops, constrained.EventRules.MaxPitStops = &stops, &stops
	prepared, err := core.PrepareManual(constrained)
	if err != nil {
		return nil, err
	}
	solved, err := core.CalculateDetailed(ctx, &prepared, core.SourceOpen)
	if err != nil {
		return nil, err
	}
	view, err := project(prepared.Input(), &solved.Outcome, pilot, true, solved.Fallback)
	if err != nil {
		return nil, err
	}
	// El que se adopte lleva los datos de siempre, sin el número fijado.
	out.editing = newEditing(input, &solved.Outcome, &view, pilot)
	if out.editing == nil {
		if solved.Outcome.Certificate.Status == core.NoSolution {
			return refuse(alternativeNoPlan)
		}
		return refuse(alternativeNotFound)
	}
	out.Result = view.Result
	return out, nil
}

func (s *state) compare(revision string, id uint32) (view, error) {
	if err := s.requireEdit(revision); err != nil {
		return view{}, err
	}
	if !s.calc.names(id) {
		return view{}, s.conflict()
	}
	if err := s.calc.compare(); err != nil {
		return view{}, err
	}
	return s.view(), nil
}

// useComparison: id es el de la comparación, no el del plan.
func (s *state) useComparison(revision string, id, stops uint32) (view, error) {
	if err := s.requireEdit(revision); err != nil {
		return view{}, err
	}
	done, err := s.calc.use(id, stops)
	if err != nil {
		return view{}, err
	}
	if !done {
		return view{}, s.conflict()
	}
	return s.view(), nil
}

func (c *calculation) compare() error {
	if c.editing == nil || c.view.State != planCalculated && c.view.State != planPartial ||
		c.view.Result == nil || c.view.Result.Metrics == nil {
		return module.ErrRejected
	}
	id, err := c.spawn(compareJob(c.editing))
	if err != nil {
		return err
	}
	c.comparison = &comparisonView{ComputeID: id, State: comparisonCalculating}
	return nil
}

func (c *calculation) comparing() bool {
	return c.comparison != nil && c.comparison.State == comparisonCalculating
}

// dropComparison olvida la comparación y para su cálculo.
func (c *calculation) dropComparison() {
	if c.comparing() {
		c.stopWorker()
	}
	c.comparison = nil
}

// use deja el plan alternativo como propuesta. Restablecer vuelve al de antes.
func (c *calculation) use(id, stops uint32) (bool, error) {
	if c.comparison == nil || c.comparison.ComputeID != id || c.comparison.State != comparisonReady {
		return false, nil
	}
	var chosen *alternative
	for _, side := range []*alternative{c.comparison.Fewer, c.comparison.More} {
		if side != nil && side.Stops == stops && side.editing != nil {
			chosen = side
		}
	}
	if chosen == nil {
		return false, module.ErrRejected
	}
	next := *chosen.editing
	next.previous = c.editing
	// «El más rápido con estos datos» solo vale con ese número de paradas, que
	// ahora ha elegido la persona.
	if result := *next.shown.Result; result.Certificate != nil && *result.Certificate == certProven {
		certificate, reason := certNotProven, reasonChosenStops
		result.Certificate, result.Reason = &certificate, &reason
		next.shown.Result, next.base.Result, next.shown.State, next.base.State = &result, &result, planPartial, planPartial
	}
	c.comparison = nil
	c.editing = &next
	if c.nextID++; c.nextID == 0 {
		c.nextID = 1
	}
	adopted := c.nextID
	c.showEdit(&adopted)
	return true, nil
}
