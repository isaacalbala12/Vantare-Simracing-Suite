package strategy

import (
	"cmp"
	"path/filepath"
	"slices"

	core "vantare/core/internal/strategy"

	"vantare/core/internal/planreserve"
)

// keepReserve encola el archivo que lee el núcleo con la reserva de los planes
// aceptados del documento abierto; sin ninguno, lo borra. Si el documento no se
// ha podido leer no se sabe qué planes hay, y se deja como está.
func (s *state) keepReserve() {
	if s.doc == nil && s.status != stateEmpty {
		return
	}
	var op *draftOp
	if data := planreserve.Marshal(acceptedReserves(s.doc)); data != nil {
		op = &draftOp{raw: data}
	}
	s.draft.writer.put(filepath.Join(s.root, planreserve.Name), op)
}

// acceptedReserves da el plan de cada variante: primero el que está en pantalla
// y después del más reciente al más antiguo.
func acceptedReserves(doc *core.Document) []planreserve.Plan {
	if doc == nil {
		return nil
	}
	type entry struct {
		planreserve.Plan
		active bool
	}
	var found []entry
	activeEvent, activeVariant, _ := activeIndices(doc)
	for i, event := range arr(get(doc.Value(), "events")) {
		for j, variant := range arr(get(event, "strategies")) {
			plan, err := readPlan(variant, true)
			if err != nil || plan == nil {
				continue
			}
			fields := &plan.Entries.Fields
			found = append(found, entry{planreserve.Plan{Track: fields.Track, Class: fields.Class, AcceptedAt: plan.AcceptedAt,
				// El formulario pide la reserva solo en combustible.
				FuelLaps: plan.Result.Metrics.FuelReserveRequiredLaps.float()}, i == activeEvent && j == activeVariant})
		}
	}
	slices.SortStableFunc(found, func(a, b entry) int {
		if a.active != b.active {
			if a.active {
				return -1
			}
			return 1
		}
		return cmp.Compare(b.AcceptedAt, a.AcceptedAt)
	})
	out := make([]planreserve.Plan, len(found))
	for i := range found {
		out[i] = found[i].Plan
	}
	return out
}
