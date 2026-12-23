package strategy

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"vantare/core/internal/hubhost/module"
)

// landed suelta el disco y espera a que el guardado que venció llegue a path.
func landed(t *testing.T, away root, name, text string, free func()) {
	t.Helper()
	free()
	for deadline := time.Now().Add(10 * time.Second); !holds(away.file(name), text); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("el guardado tardío no llega al disco")
		}
	}
	time.Sleep(100 * time.Millisecond)
}

func holds(path, text string) bool {
	data, err := os.ReadFile(path)
	return err == nil && strings.Contains(string(data), text)
}

// Tras un guardado tardío se puede seguir editando y guardar; lo que otra
// persona escriba después sigue siendo un conflicto.
func TestWhatTheHubWroteLateIsNotAConflict(t *testing.T) {
	for _, foreign := range []bool{false, true} {
		r, away := newRoot(t), newRoot(t)
		away.write("equipo.json", document(t, "2.1.0", "event-2"))
		b, slow, free := slowHub(t, r, away)
		b.must("strategy.open", nil)
		must[view](t)(chooseFile(b.m.state, modeOpen, away.file("equipo.json")))
		makeDirty(t, b.m.state)

		b.m.state.files = slow
		if _, err := b.send("strategy.save", &revisionParams{Revision: b.must("strategy.view", nil).Revision}); !errors.Is(err, module.ErrLater) {
			t.Fatal(err)
		}
		b.answered()
		landed(t, away, "equipo.json", "Unsaved", free)
		b.m.deadline, b.m.grace = 30*time.Second, 30*time.Second
		if foreign {
			away.write("equipo.json", document(t, "2.1.0", "event-3"))
		}

		fields := eventFields()
		fields.Name, fields.FuelCapacityLiters = "Otra", "82"
		view := b.must("strategy.view", nil)
		next := b.must("strategy.confirm", &confirmParams{Revision: view.Revision, EventID: *view.ActiveEventID,
			StrategyID: *view.ActiveStrategyID, Fields: fields})
		_, err := b.send("strategy.save", &revisionParams{Revision: next.Revision})
		written := strings.Contains(string(away.read("equipo.json")), "Otra")
		var failure *module.Error
		conflict := errors.As(err, &failure) && failure.Kind == "strategyConflict"
		if foreign && (!conflict || written) || !foreign && (err != nil || !written) {
			t.Errorf("cambio ajeno=%v: %v, escrito=%v", foreign, err, written)
		}
	}
}

func TestALateSaveAsCanBeRepeated(t *testing.T) {
	r, away := newRoot(t), newRoot(t)
	b, slow, free := slowHub(t, r, away)
	b.must("strategy.open", nil)
	makeDirty(t, b.m.state)
	b.m.state.files = slow
	b.pickPath("saveAs", away.file("nuevo.json"))
	b.answered()
	landed(t, away, "nuevo.json", "Unsaved", free)
	b.m.deadline, b.m.grace = 30*time.Second, 30*time.Second
	b.pickPath("saveAs", away.file("nuevo.json"))
	got := b.h.replies[len(b.h.replies)-1]
	if v := b.must("strategy.view", nil); got.err != nil || v.Dirty || v.File == nil || v.File.Name != "nuevo.json" {
		t.Errorf("repetir «Guardar como…»: %v, %v", got.err, v.File)
	}
}

func TestAResourceMissingItsOtherHalfNamesIt(t *testing.T) {
	for _, c := range []struct{ capacity, veCapacity, perLap, vePerLap, want string }{
		{"100", "100", "1.8", "0", "vePerLapPercent"},
		{"100", "0", "1.8", "2", "veCapacityPercent"},
		{"100", "0", "0", "0", "fuelPerLapLiters"},
		{"0", "0", "1.8", "0", "fuelCapacityLiters"},
	} {
		fields, inputs := eventFields(), eventInputs()
		fields.FuelCapacityLiters = c.capacity
		inputs.VECapacityPercent, inputs.VEPerLapPercent, inputs.FuelPerLapLiters = c.veCapacity, c.vePerLap, c.perLap
		r := newRoot(t)
		s, _ := opened(t, r)
		manual, err := manualWith(&fields, &inputs, writableText)
		if err != nil {
			t.Fatal(err)
		}
		made := must[view](t)(s.create(&createParams{Revision: s.view().Revision, Fields: eventFields()}, now))
		event, variant, ok := activeIndices(s.doc)
		if !ok {
			t.Fatal(made)
		}
		out := compute(t.Context(), *s.doc, event, variant, manual)
		if out.fail == nil || out.fail.field == nil || *out.fail.field != c.want || out.fail.err != errorInvalidInput {
			got := "<nil>"
			if out.fail != nil && out.fail.field != nil {
				got = *out.fail.field
			}
			t.Errorf("%+v: campo %s, fallo %v", c, got, out.fail)
		}
	}
}
