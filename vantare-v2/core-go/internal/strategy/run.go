package strategy

import "errors"

// Un solo recorrido de la carrera por tramos y paradas: lo usan la búsqueda, el
// replay, los recursos del editor, el caso adverso y el balance escalar.

// pair es combustible y energía virtual, en millonésimas.
type pair [2]int64

func (p pair) plus(o pair) pair   { return pair{p[0] + o[0], p[1] + o[1]} }
func (p pair) minus(o pair) pair  { return pair{p[0] - o[0], p[1] - o[1]} }
func (p pair) fits(o pair) bool   { return p[0] <= o[0] && p[1] <= o[1] }
func (p pair) times(n int64) pair { return pair{p[0] * n, p[1] * n} }
func (p pair) requirement() ResourceRequirement {
	return ResourceRequirement{F64(amount(p[0])), F64(amount(p[1]))}
}

func unitsOf(fuel, ve F64) (pair, error) {
	f, err := units(float64(fuel))
	if err != nil {
		return pair{}, err
	}
	v, err := units(float64(ve))
	return pair{f, v}, err
}

// resources son los dos recursos, en el orden de pair.
type resources [2]resource

func (r *resources) capacity() pair { return pair{r[0].capacity, r[1].capacity} }
func (r *resources) perLap() pair   { return pair{r[0].perLap, r[1].perLap} }
func (r *resources) reserve() pair  { return pair{r[0].reserve, r[1].reserve} }

// tyreWear añade a total el desgaste de un tramo escalar: el de sus vueltas y, con
// ruedas sin cambiar, el de su edad en cada una.
func tyreWear(total F64, degradation float64, laps, age uint32) F64 {
	total += F64(float64(degradation*float64(laps)) * float64(laps-1) / 2)
	if age > 0 {
		total += F64(float64(degradation*float64(laps)) * float64(age))
	}
	return total
}

// minimumLoad es con cuánto hay que salir para cubrir cada tramo y la reserva,
// y lo que queda en meta.
func minimumLoad(used, service []pair, reserve pair) (start, left pair) {
	var spent pair
	for i := range used {
		spent = spent.plus(used[i])
		start = pair{max(start[0], spent[0]), max(start[1], spent[1])}
		if i < len(service) {
			spent = spent.minus(service[i])
		}
	}
	end := spent.plus(reserve)
	start = pair{max(start[0], end[0]), max(start[1], end[1])}
	return start, start.minus(spent)
}

// ledger es el consumo de cada tramo y la carga de cada parada de un plan.
type ledger struct {
	used, service            []pair
	total, terminal, reserve pair
	laps                     uint32
}

func (m *model) ledger(d *DecisionVector) (ledger, error) {
	var l ledger
	var level *savingLevel
	var err error
	for i := range d.Stints {
		s := &d.Stints[i]
		if level, err = m.level(s.SavingLevel); err != nil {
			return l, err
		}
		used, err := m.usage(l.laps+1, s.Laps, s.Driver, level)
		if err != nil {
			return l, err
		}
		l.used, l.total, l.laps = append(l.used, used), l.total.plus(used), l.laps+s.Laps
		if i < len(d.PitStops) {
			service, err := unitsOf(d.PitStops[i].FuelLiters, d.PitStops[i].VEPercent)
			if err != nil {
				return l, err
			}
			l.service = append(l.service, service)
		}
	}
	if len(d.Stints) == 0 {
		return l, errors.New("invalid_input: missing stint")
	}
	l.terminal, err = m.usage(l.laps, 1, d.Stints[len(d.Stints)-1].Driver, level)
	for i, spec := range m.input.reserves() {
		if err == nil {
			l.reserve[i], err = requiredReserve(spec, l.terminal[i], l.total[i], l.laps)
		}
	}
	return l, err
}

// run es el coche a media carrera. Copiarlo da otro independiente.
type run struct {
	laps, age  uint32
	used, tank pair
	tyre       choice
	tyreUsage  map[string]uint32
	drivers    driverState
	evaluation Evaluation
}

const resourceExhausted = "resource_exhausted"

// drive rueda un tramo. El código dice por qué no vale; si es por un límite del
// piloto, el tramo ya está sumado.
func (m *model) drive(r *run, laps uint32, driver int, level *savingLevel) (Evaluation, string, error) {
	var leg Evaluation
	id := m.drivers[driver].id
	if !m.weather.allowed(r.tyre.compound, r.laps+1, laps) {
		return leg, "compound_not_allowed_for_climate", nil
	}
	used, err := m.usage(r.laps+1, laps, id, level)
	if err != nil {
		return leg, "", err
	}
	// El desgaste sigue desde la misma edad que cuenta para la vida (#2691).
	set := r.tyre.mounted(r.tyreUsage, r.age)
	if !used.fits(r.tank) || m.wornOut(set.age+laps) {
		return leg, resourceExhausted, nil
	}
	if leg, err = m.stint(r.laps+1, laps, r.tank[0], id, level, set); err != nil {
		return leg, "", err
	}
	before := r.evaluation
	r.evaluation.add(&leg)
	code := m.applyDriver(&r.drivers, driver, r.laps+1, laps, &before, &r.evaluation)
	r.used, r.tank = r.used.plus(used), r.tank.minus(used)
	r.laps, r.age = r.laps+laps, r.age+laps
	r.tyreUsage = r.tyre.use(r.tyreUsage, laps)
	return leg, code, nil
}

// service carga y monta ruedas.
func (r *run) service(load pair, tyre tyreOption, seconds float64) {
	r.tank, r.tyre = r.tank.plus(load), tyre.choice
	if tyre.change {
		r.age = 0
	}
	r.evaluation.PitSeconds += F64(seconds)
	r.evaluation.total()
}

func (m *model) wornOut(age uint32) bool {
	life := float64(m.input.TyreLifeLaps.Value)
	return life > 0 && float64(age) > life
}

func (m *model) stintDecision(index int, laps uint32, driver string, tyre choice, level *savingLevel) StintDecision {
	return StintDecision{Index: index, Laps: laps, Driver: driver, Compound: tyre.compound, TyreFitment: tyre.fitment,
		SavingLevel: level.Level, FuelSavedPerLap: level.FuelSavedPerLap, VESavedPerLap: level.VESavedPerLap,
		TimeCostPerLap: level.TimeCostPerLap, SavingCostSeconds: level.TimeCostPerLap * F64(laps)}
}
