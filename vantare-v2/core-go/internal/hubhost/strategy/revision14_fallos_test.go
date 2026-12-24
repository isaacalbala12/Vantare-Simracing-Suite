//go:build r14fallos

package strategy

import (
	"os"
	"path/filepath"
	"testing"

	"vantare/core/internal/planreserve"
)

// Un plan aceptado y sin guardar es del borrador de una persona. Con otra cuenta,
// el núcleo sigue contando con él hasta que se abre Estrategia.
func TestR14FalloReservaDeOtraCuenta(t *testing.T) {
	r := newRoot(t)
	s := created(t, r)
	w := &drafts{root: r.dir}
	s.draft.writer = w
	one, two := "generación 1", "generación 2"
	s.generation, s.person = &one, "ana"
	computeForm(t, s, eventForm(func(f *ComputeForm) { f.Inputs.ReserveLaps = "1.5" }))
	accept(t, s)
	s.keep()
	w.flush()
	path := filepath.Join(r.dir, planreserve.Name)
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
	s.observe(&two, "berta", true)
	s.keep()
	w.flush()
	if data, err := os.ReadFile(path); err == nil {
		t.Fatalf("con la cuenta de berta sigue el plan sin guardar de ana: %s", data)
	}
}
