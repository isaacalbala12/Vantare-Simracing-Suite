package strategy

import "math"

// El camino acotado de curva combinada de Go: con incertidumbre de consumo o
// vida optimiza planes viables en el caso adverso, solo donde hay cota
// multiparada que lo demuestre.

func onePit(done <-chan struct{}, m, worst, cost *model, risk bool, deadline limit) ([]ReplayResult, error) {
	n := m.input.RaceLaps
	rules := &m.input.EventRules
	if n < 2 || n > 64 || m.dims.RaceDurationSeconds != nil || m.dims.InitialFuelLiters != nil || m.dims.InitialVEPercent != nil ||
		len(m.pacePoints) == 0 || m.tyres.enabled() || len(m.dims.CompoundPace) > 0 || m.fuelWeight != 0 || m.dims.Weather != nil ||
		m.res[0].perLap <= 0 || m.res[1].perLap <= 0 || len(m.drivers) != 1 || len(m.levels) != 1 || len(m.dims.DriverSequence) > 0 ||
		rules.MinPitStops != nil || rules.MaxPitStops != nil || len(rules.RequiredWindows) > 0 || len(m.rules.MandatoryCompounds) > 0 ||
		len(m.rules.DriverLimits) > 0 || len(m.rules.AllowedCompoundsByClimate) > 0 {
		return nil, nil
	}
	d := &m.drivers[0]
	if d.use != (pair{m.res[0].perLap, m.res[1].perLap}) {
		return nil, nil
	}
	required := func(r resource, spec any) (int64, error) {
		value, err := reserveAmount(spec, amount(r.perLap), n)
		if err != nil {
			return 0, err
		}
		reserve, err := units(value)
		return max(int64(n)*r.perLap+reserve-r.capacity, 0), err
	}
	var needs [4]int64
	for i, c := range []struct {
		r    resource
		spec any
	}{{m.res[0], m.input.FuelReserve}, {worst.res[0], worst.input.FuelReserve}, {m.res[1], m.input.VirtualEnergyReserve}, {worst.res[1], worst.input.VirtualEnergyReserve}} {
		var err error
		if needs[i], err = required(c.r, c.spec); err != nil {
			return nil, err
		}
	}
	f := (max(needs[0], needs[1]) + m.res[0].step - 1) / m.res[0].step * m.res[0].step
	v := (max(needs[2], needs[3]) + m.res[1].step - 1) / m.res[1].step * m.res[1].step
	if f > min(m.res[0].capacity, worst.res[0].capacity) || v > min(m.res[1].capacity, worst.res[1].capacity) {
		return nil, nil
	}
	stint := func(index int, laps uint32) StintDecision {
		return StintDecision{Index: index, Laps: laps, Driver: d.id, SavingLevel: "none"}
	}
	var candidates []ReplayResult
	consider := func(decision DecisionVector) error {
		replayed, err := replayModel(m, &decision, nil, true)
		if err != nil || !replayed.Feasible {
			return nil // un plan que no se puede reproducir no es candidato
		}
		if risk {
			detail, err := candidateDetail(&replayed, cost, worst)
			if err != nil || !detail.WorstCaseFeasible {
				return err
			}
		}
		candidates = append(candidates, replayed)
		return nil
	}
	for split := uint32(1); split < n; split++ {
		if cancelled(done) {
			return nil, errCancelled
		}
		if deadline.exceeded() {
			return nil, nil
		}
		if err := consider(DecisionVector{
			Stints: []StintDecision{stint(0, split), stint(1, n-split)},
			PitStops: []PitDecision{{Lap: split, FuelLiters: F64(amount(f)), VEPercent: F64(amount(v)), Driver: d.id,
				SavingLevel: "none", ServiceMode: m.input.PitCost.ServiceMode, ChangeTyres: true}},
		}); err != nil {
			return nil, err
		}
	}
	if len(candidates) == 0 {
		return nil, nil
	}
	if err := consider(DecisionVector{Stints: []StintDecision{stint(0, n)}}); err != nil {
		return nil, err
	}
	lower, ok, err := multiPitBound(done, m, deadline)
	if err != nil || !ok {
		return nil, err
	}
	best := math.Inf(1)
	for _, c := range candidates {
		best = min(best, float64(c.Evaluation.TotalSeconds))
	}
	if timeCmp(best, lower) < 0 {
		return candidates, nil
	}
	return nil, nil
}

// multiPitBound: recursos y servicio gratis y ruedas nuevas sin límite, una
// cota optimista de cualquier partición de tres tramos o más.
func multiPitBound(done <-chan struct{}, m *model, deadline limit) (float64, bool, error) {
	n := int(m.input.RaceLaps)
	d := &m.drivers[0]
	costs := make([]float64, n+1)
	for length := 1; length <= n; length++ {
		e, err := m.stint(1, uint32(length), m.res[0].capacity, d.id, &m.levels[0], mounted{})
		if err != nil {
			return 0, false, err
		}
		costs[length] = float64(e.DegradationSeconds)
	}
	_, _, _, _, fixed := m.input.PitCost.times(0, 0, false)
	previous, next := make([]float64, n+1), make([]float64, n+1)
	for i := range previous {
		previous[i] = math.Inf(1)
	}
	previous[0] = 0
	lower := math.Inf(1)
	for stints := 1; stints <= n; stints++ {
		if cancelled(done) {
			return 0, false, errCancelled
		}
		if deadline.exceeded() {
			return 0, false, nil
		}
		for i := range next {
			next[i] = math.Inf(1)
		}
		for used := range n {
			for length := 1; length <= n-used; length++ {
				next[used+length] = min(next[used+length], previous[used]+costs[length])
			}
		}
		if stints >= 3 {
			lower = min(lower, next[n]+float64(float64(stints-1)*fixed))
		}
		previous, next = next, previous
	}
	lower += float64(m.input.Formation.Seconds.Value) + float64(float64(n)*d.base)
	return lower, true, nil
}
