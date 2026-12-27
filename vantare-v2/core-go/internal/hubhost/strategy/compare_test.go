package strategy

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"

	"vantare/core/internal/hubhost/module"
	core "vantare/core/internal/strategy"
)

// onScreen deja en la sesión el plan de una carrera corta ya calculado.
func onScreen(t *testing.T, input core.Input) (*calculation, uint32) {
	t.Helper()
	_, v, e := solve(t, input)
	if e == nil {
		t.Fatal("sin plan editable")
	}
	c := &calculation{}
	t.Cleanup(c.close)
	if err := c.start(func(context.Context) outcome { return outcome{view: v, editing: e} }); err != nil {
		t.Fatal(err)
	}
	id := *c.view.ComputeID
	settle(c)
	return c, id
}

func settle(c *calculation) {
	for c.worker != nil {
		c.poll()
	}
}

func compareNow(t *testing.T, c *calculation) *comparisonView {
	t.Helper()
	if err := c.compare(); err != nil {
		t.Fatal(err)
	}
	settle(c)
	if c.comparison == nil || c.comparison.State != comparisonReady {
		t.Fatal(c.comparison)
	}
	return c.comparison
}

func TestCompareOneStopFewerAndMore(t *testing.T) {
	c, id := onScreen(t, shortRace(t, race, false))
	before := c.view
	stops := len(c.editing.edited.PitStopLaps)
	got := compareNow(t, c)
	// Fuji corta: con una menos no llega con la carga del depósito.
	if got.Fewer == nil || got.Fewer.Unavailable == nil || *got.Fewer.Unavailable != alternativeNoPlan || got.Fewer.Result != nil {
		t.Fatalf("%+v", got.Fewer)
	}
	more := got.More
	if more == nil || more.Unavailable != nil || int(more.Result.Metrics.PitCount) != stops+1 || len(more.Result.Timeline.Pits) != stops+1 {
		t.Fatalf("%+v", more)
	}
	// El plan en pantalla no se toca.
	if *c.view.ComputeID != id || c.view.State != before.State || c.view.Result != before.Result {
		t.Fatal("la comparación cambió el plan")
	}
	// El mismo horario puesto a mano da el mismo tiempo.
	schedule := more.editing.baseSchedule
	done, err := core.RecalculateEditedPlanFixed(context.Background(), &c.editing.input, &schedule, nil)
	if err != nil || !done.Outcome.Result.Feasible {
		t.Fatal(err)
	}
	if hand := numberOf(float64(done.Outcome.Result.Expected.TotalSeconds)); *hand != more.Result.Metrics.TotalSeconds {
		t.Fatal(*hand, more.Result.Metrics.TotalSeconds)
	}
	// Desde el plan con una más, la de una menos es el plan de antes.
	if done, err := c.use(got.ComputeID, more.Stops); !done || err != nil {
		t.Fatal(done, err)
	}
	back := compareNow(t, c)
	if back.Fewer.Unavailable != nil || back.Fewer.Result.Metrics.TotalSeconds != before.Result.Metrics.TotalSeconds {
		t.Fatalf("%+v", back.Fewer)
	}
}

func TestCompareRespectsEventRules(t *testing.T) {
	input := shortRace(t, race, false)
	_, v, _ := solve(t, input)
	stops := int(v.Result.Metrics.PitCount)
	input.EventRules.MaxPitStops = &stops
	c, _ := onScreen(t, input)
	got := compareNow(t, c)
	if got.More.Unavailable == nil || *got.More.Unavailable != alternativeRules || got.More.Result != nil {
		t.Fatalf("%+v", got.More)
	}
	if _, err := c.use(got.ComputeID, got.More.Stops); !errors.Is(err, module.ErrRejected) {
		t.Fatal("un plan que no existe no se puede usar", err)
	}
}

func TestUseAlternativeAndReset(t *testing.T) {
	c, id := onScreen(t, shortRace(t, race, false))
	before := c.view.Result
	got := compareNow(t, c)
	if done, _ := c.use(got.ComputeID+1, got.More.Stops); done {
		t.Fatal("otra comparación no vale")
	}
	if done, err := c.use(got.ComputeID, got.More.Stops); !done || err != nil {
		t.Fatal(done, err)
	}
	after := c.view
	if *after.ComputeID == id || after.State != planPartial || c.comparison != nil || !after.Edit.CanReset ||
		int(after.Result.Metrics.PitCount) != int(before.Metrics.PitCount)+1 {
		t.Fatalf("%+v", after)
	}
	// Ya no es «el más rápido»: el número de paradas lo ha elegido la persona.
	if *after.Result.Certificate != certNotProven || *after.Result.Reason != reasonChosenStops {
		t.Fatal(after.Result.Certificate, after.Result.Reason)
	}
	// Restablecer deshace primero lo movido y después el cambio de plan.
	adopted := *after.ComputeID
	laps := stopLaps(c.editing)
	if done, err := c.edit(adopted, func(e *editing) error {
		for i := range laps {
			if e.moveStop(uint32(i), -1) == nil || e.moveStop(uint32(i), 1) == nil {
				return nil
			}
		}
		return errors.New("ninguna parada se puede mover: " + fmt.Sprint(laps))
	}); !done || err != nil {
		t.Fatal(done, err)
	}
	if !c.reset(adopted) || !slices.Equal(stopLaps(c.editing), laps) || !c.view.Edit.CanReset {
		t.Fatal("primero, lo movido")
	}
	if !c.reset(adopted) || c.view.Result != before || c.view.Edit.CanReset || *c.view.ComputeID != adopted {
		t.Fatal("después, el plan de antes")
	}
}

func TestComparisonIsDroppedWhenThePlanChangesOrIsCancelled(t *testing.T) {
	for name, change := range map[string]func(c *calculation, plan, job uint32){
		"datos nuevos": func(c *calculation, _, _ uint32) { c.invalidate(true) },
		"editar": func(c *calculation, plan, _ uint32) {
			c.edit(plan, func(e *editing) error { return e.moveBoundary(0, e.edited.PitStopLaps[0]) })
		},
		"restablecer": func(c *calculation, plan, _ uint32) { c.reset(plan) },
		"cancelar":    func(c *calculation, _, job uint32) { c.cancel(job) },
	} {
		c, id := onScreen(t, shortRace(t, race, false))
		release := make(chan struct{})
		// Un trabajo que no acaba hasta que se le diga: el cambio llega a mitad.
		e := c.editing
		run := compareJob(e)
		worker, err := c.spawn(func(ctx context.Context) outcome { <-release; return run(context.Background()) })
		if err != nil {
			t.Fatal(err)
		}
		c.comparison = &comparisonView{ComputeID: worker, State: comparisonCalculating}
		change(c, id, worker)
		close(release)
		settle(c)
		if c.comparison != nil {
			t.Error(name, c.comparison.State)
		}
	}
}

func TestCompareDoesNotTouchTheDocumentNorTheAcceptedPlan(t *testing.T) {
	r := newRoot(t)
	s, _ := planned(t, r)
	if _, err := s.accept(s.revision, *s.calc.view.ComputeID, now); err != nil {
		t.Fatal(err)
	}
	revision, dirty, doc, files := s.revision, s.dirty(), string(s.doc.Bytes()), r.listing()
	accepted := s.planView().Accepted.Result
	if _, err := s.compare(revision, *s.calc.view.ComputeID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.compare(revision, *s.calc.view.ComputeID); !errors.Is(err, module.ErrBusy) {
		t.Fatal("un cálculo a la vez", err)
	}
	for s.calc.worker != nil {
		s.poll()
	}
	got := s.view().Comparison
	if s.revision != revision || s.dirty() != dirty || string(s.doc.Bytes()) != doc || len(r.listing()) < len(files) {
		t.Fatal("comparar tocó el documento")
	}
	side := got.More
	if side == nil || side.Result == nil {
		side = got.Fewer
	}
	if _, err := s.useComparison(revision, got.ComputeID, side.Stops); err != nil {
		t.Fatal(err)
	}
	// El aceptado sigue igual hasta aceptar el nuevo.
	v := s.planView()
	if s.revision != revision || v.Accepted.Result.Metrics.PitCount != accepted.Metrics.PitCount || v.Result.Metrics.PitCount != side.Stops {
		t.Fatal("el plan aceptado cambió")
	}
	if _, err := s.accept(revision, *v.ComputeID, now); err != nil {
		t.Fatal(err)
	}
	if after := s.planView().Accepted.Result; after.Metrics.PitCount != side.Stops {
		t.Fatal("no se aceptó el elegido")
	}
}
