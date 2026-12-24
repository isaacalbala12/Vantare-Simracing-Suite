package strategy

import (
	"math"
	"slices"
)

// greedySeed es un primer plan por capacidad en carreras por duración, nunca
// una prueba: cada prefijo pasa el mismo replay que el editor.
func greedySeed(done <-chan struct{}, m *model, deadline limit) (*ReplayResult, error) {
	// La mayor parte del presupuesto es de la búsqueda exacta.
	seed := limit{deadline.started, 200}
	if deadline.millis >= 0 {
		seed.millis = min(deadline.millis/4, 200)
	}
	if m.dims.RaceDurationSeconds == nil {
		return nil, nil
	}
	duration := float64(*m.dims.RaceDurationSeconds)
	overrun := func(seconds float64) bool { return timeCmp(seconds, duration) >= 0 }
	initial := m.initialLoad()
	minimumStints := len(m.dims.DriverSequence)
	stops := 0
	if n := m.input.EventRules.MinPitStops; n != nil {
		stops = min(*n, math.MaxInt32)
	}
	minimumStints = max(minimumStints, stops+1)
	_, _, _, _, fullPitSeconds := m.input.PitCost.times(amount(m.res[0].capacity), amount(m.res[1].capacity), true)
	fastest := m.fastestLap()
	for _, initialTyre := range m.tyres.initial() {
		for levelIndex := range m.levels {
			level := &m.levels[levelIndex]
			var decision DecisionVector
			tyre := initialTyre
			tank, err := unitsOf(F64(initial[0]), F64(initial[1]))
			if err != nil {
				return nil, err
			}
			var lap uint32
			elapsed := float64(m.input.Formation.Seconds.Value)
			repaired := false
			for lap < m.input.RaceLaps {
				var selected *DecisionVector
				var selectedReplay ReplayResult
				var selectedLaps uint32
				// Otro juego en cada parada; con inventario sigue con su edad.
				set := mounted{compound: tyre.compound}
				if tyre.fitment != nil {
					for _, s := range decision.Stints {
						if sameFitment(s.TyreFitment, tyre.fitment) {
							set.age += s.Laps
						}
					}
				}
				for driverIndex := range m.drivers {
					driver := &m.drivers[driverIndex]
					if !m.sequenceAllows(len(decision.Stints), driver.id) {
						continue
					}
					// Vuelta a vuelta: pedir el horizonte entero sería cuadrático.
					var used pair
					var upper uint32
					for laps := uint32(1); laps <= m.input.RaceLaps-lap; laps++ {
						if cancelled(done) {
							return nil, errCancelled
						}
						if seed.exceeded() {
							return nil, nil
						}
						one, err := m.usage(lap+laps, 1, driver.id, level)
						if err != nil {
							return nil, err
						}
						used = used.plus(one)
						if !used.fits(tank) || m.wornOut(laps) {
							break
						}
						upper = laps
					}
					for laps := upper; laps >= 1; laps-- {
						if cancelled(done) {
							return nil, errCancelled
						}
						if seed.exceeded() {
							return nil, nil
						}
						used, err := m.usage(lap+1, laps, driver.id, level)
						if err != nil {
							return nil, err
						}
						if !used.fits(tank) {
							continue
						}
						// Con el reloj ya conocido, descarta tramos finales pasados
						// antes de reproducir toda su historia.
						if (m.fuelWeight == 0 || m.dims.InitialFuelLiters != nil) && laps > 1 {
							e, err := m.stint(lap+1, laps-1, tank[0], driver.id, level, set)
							if err != nil {
								return nil, err
							}
							if overrun(elapsed + float64(e.TotalSeconds)) {
								continue
							}
						}
						if slices.ContainsFunc(m.input.EventRules.RequiredWindows, func(w Window) bool {
							return lap+laps > w.ToLap && !slices.ContainsFunc(decision.PitStops, func(p PitDecision) bool {
								return p.Lap >= w.FromLap && p.Lap <= w.ToLap
							})
						}) {
							continue
						}
						trial := DecisionVector{decision.PitStops, append(slices.Clip(decision.Stints), StintDecision{
							Index: len(decision.Stints), Laps: laps, Driver: driver.id, SavingLevel: level.Level,
							Compound: tyre.compound, TyreFitment: tyre.fitment,
						})}
						replayed, err := replayModel(m, &trial, &initial, false, false)
						if err != nil {
							return nil, err
						}
						if !replayed.Feasible {
							continue
						}
						remaining := max(minimumStints-len(trial.Stints), 0)
						if remaining > 0 && float64(replayed.Evaluation.TotalSeconds)+float64(float64(remaining)*(fastest+fullPitSeconds)) >= duration {
							continue
						}
						late := overrun(float64(replayed.Evaluation.TotalSeconds))
						if (m.fuelWeight != 0 && m.dims.InitialFuelLiters == nil) || late {
							complete, err := replayModel(m, &trial, nil, true, false)
							if err != nil {
								return nil, err
							}
							if complete.Feasible {
								return trimLastPit(done, m, trial, seed)
							}
						}
						// Reserva terminal también en los intermedios: es heurística.
						if !replayed.Reserve.Satisfied || late {
							continue
						}
						selected, selectedReplay, selectedLaps = &trial, replayed, laps
						break
					}
					if selected != nil {
						break
					}
				}
				var replayed ReplayResult
				var end uint32
				if selected != nil {
					decision, replayed, end = *selected, selectedReplay, lap+selectedLaps
				} else {
					if repaired {
						break
					}
					// El último tramo puede acabar justo antes de la duración y su
					// servicio después: se adelanta esa parada una vuelta.
					n := len(decision.Stints)
					if n == 0 || decision.Stints[n-1].Laps <= 1 {
						break
					}
					trial := DecisionVector{slices.Clone(decision.PitStops), slices.Clone(decision.Stints)}
					if len(trial.PitStops) > 0 {
						trial.PitStops = trial.PitStops[:len(trial.PitStops)-1]
					}
					last := &trial.Stints[n-1]
					last.Laps--
					tyre = choice{last.Compound, last.TyreFitment}
					r, err := replayModel(m, &trial, &initial, false, false)
					if err != nil {
						return nil, err
					}
					if !r.Feasible {
						break
					}
					repaired = true
					decision, replayed, end = trial, r, lap-1
				}
				lap = end
				if tank, err = unitsOf(replayed.Reserve.Fuel.RemainingAmount, replayed.Reserve.VirtualEnergy.RemainingAmount); err != nil {
					return nil, err
				}
				if n := m.input.EventRules.MaxPitStops; n != nil && len(decision.PitStops) >= *n {
					break
				}
				options := m.tyres.next(tyre)
				i := slices.IndexFunc(options, func(o tyreOption) bool { return o.change })
				if i < 0 {
					break
				}
				next := options[i]
				fill := pair{m.res[0].top(tank[0]), m.res[1].top(tank[1])}
				load := fill.minus(tank)
				pit := PitDecision{Lap: lap, FuelLiters: F64(amount(load[0])), VEPercent: F64(amount(load[1])),
					Compound: next.choice.compound, TyreFitment: next.choice.fitment, ChangeTyres: true}
				_, _, _, _, seconds := m.input.PitCost.times(amount(load[0]), amount(load[1]), true)
				elapsed = float64(replayed.Evaluation.TotalSeconds) + seconds
				decision.PitStops = append(slices.Clip(decision.PitStops), pit)
				tank, tyre = fill, next.choice
			}
		}
	}
	return nil, nil
}

// trimLastPit quita servicio a la última parada mientras siga llegando la
// última vuelta a la duración con su reserva.
func trimLastPit(done <-chan struct{}, m *model, best DecisionVector, deadline limit) (*ReplayResult, error) {
	detailed := func() (*ReplayResult, error) {
		r, err := replayModel(m, &best, nil, true, true)
		return &r, err
	}
	for _, fuel := range []bool{true, false} {
		for {
			if cancelled(done) {
				return nil, errCancelled
			}
			if deadline.exceeded() {
				return detailed()
			}
			trial := DecisionVector{slices.Clone(best.PitStops), best.Stints}
			if len(trial.PitStops) == 0 {
				break
			}
			pit := &trial.PitStops[len(trial.PitStops)-1]
			amountOf, step := &pit.VEPercent, m.res[1].step
			if fuel {
				amountOf, step = &pit.FuelLiters, m.res[0].step
			}
			current, err := units(float64(*amountOf))
			if err != nil {
				return nil, err
			}
			if current < step {
				break
			}
			*amountOf = F64(amount(current - step))
			replayed, err := replayModel(m, &trial, nil, true, false)
			if err != nil {
				return nil, err
			}
			if !replayed.Feasible {
				break
			}
			best = trial
		}
	}
	return detailed()
}
