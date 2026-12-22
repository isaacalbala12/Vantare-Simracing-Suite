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
	var initial load
	initial.fuel, initial.ve = m.initialLoad()
	minimumStints := len(m.dims.DriverSequence)
	stops := 0
	if n := m.input.EventRules.MinPitStops; n != nil {
		stops = min(*n, math.MaxInt32)
	}
	minimumStints = max(minimumStints, stops+1)
	_, fullPitSeconds := m.pit(PitDecision{FuelLiters: F64(amount(m.fuel.capacity)), VEPercent: F64(amount(m.ve.capacity)), ChangeTyres: true})
	fastest := m.fastestLap()
	for _, initialTyre := range m.tyres.initial() {
		for levelIndex := range m.levels {
			level := &m.levels[levelIndex]
			var decision DecisionVector
			tyre := initialTyre
			fuel, err := units(initial.fuel)
			if err != nil {
				return nil, err
			}
			ve, err := units(initial.ve)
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
					var usedF, usedV int64
					var upper uint32
					for laps := uint32(1); laps <= m.input.RaceLaps-lap; laps++ {
						if cancelled(done) {
							return nil, errCancelled
						}
						if seed.exceeded() {
							return nil, nil
						}
						f, v, err := m.usage(lap+laps, 1, driver.id, level)
						if err != nil {
							return nil, err
						}
						usedF += f
						usedV += v
						life := float64(m.input.TyreLifeLaps.Value)
						if usedF > fuel || usedV > ve || (life > 0 && float64(laps) > life) {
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
						f, v, err := m.usage(lap+1, laps, driver.id, level)
						if err != nil {
							return nil, err
						}
						if f > fuel || v > ve {
							continue
						}
						// Con el reloj ya conocido, descarta tramos finales pasados
						// antes de reproducir toda su historia.
						if (m.fuelWeight == 0 || m.dims.InitialFuelLiters != nil) && laps > 1 {
							e, err := m.stint(lap+1, laps-1, fuel, driver.id, level, set)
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
						replayed, err := replayModel(m, &trial, &initial, false)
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
							complete, err := replayModel(m, &trial, nil, true)
							if err != nil {
								return nil, err
							}
							if complete.Feasible {
								return trimLastPit(done, m, complete, seed)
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
					r, err := replayModel(m, &trial, &initial, false)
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
				if fuel, err = units(float64(replayed.Reserve.Fuel.RemainingAmount)); err != nil {
					return nil, err
				}
				if ve, err = units(float64(replayed.Reserve.VirtualEnergy.RemainingAmount)); err != nil {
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
				f := (m.fuel.capacity - fuel) / m.fuel.step * m.fuel.step
				v := (m.ve.capacity - ve) / m.ve.step * m.ve.step
				pit := PitDecision{Lap: lap, FuelLiters: F64(amount(f)), VEPercent: F64(amount(v)),
					Compound: next.choice.compound, TyreFitment: next.choice.fitment, ChangeTyres: true}
				_, seconds := m.pit(pit)
				elapsed = float64(replayed.Evaluation.TotalSeconds) + seconds
				decision.PitStops = append(slices.Clip(decision.PitStops), pit)
				fuel += f
				ve += v
				tyre = next.choice
			}
		}
	}
	return nil, nil
}

// trimLastPit quita servicio a la última parada mientras siga llegando la
// última vuelta a la duración con su reserva.
func trimLastPit(done <-chan struct{}, m *model, best ReplayResult, deadline limit) (*ReplayResult, error) {
	for _, fuel := range []bool{true, false} {
		for {
			if cancelled(done) {
				return nil, errCancelled
			}
			if deadline.exceeded() {
				return &best, nil
			}
			trial := DecisionVector{slices.Clone(best.Decision.PitStops), best.Decision.Stints}
			if len(trial.PitStops) == 0 {
				break
			}
			pit := &trial.PitStops[len(trial.PitStops)-1]
			amountOf, step := &pit.VEPercent, m.ve.step
			if fuel {
				amountOf, step = &pit.FuelLiters, m.fuel.step
			}
			current, err := units(float64(*amountOf))
			if err != nil {
				return nil, err
			}
			if current < step {
				break
			}
			*amountOf = F64(amount(current - step))
			replayed, err := replayModel(m, &trial, nil, true)
			if err != nil {
				return nil, err
			}
			if !replayed.Feasible {
				break
			}
			best = replayed
		}
	}
	return &best, nil
}
