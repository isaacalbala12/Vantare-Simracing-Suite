package strategy

// Cantidades y ruedas fijadas por parada contra una fuerza bruta escrita aparte
// desde la definición, sin código del paquete.

import (
	"context"
	"math"
	"slices"
	"testing"
)

func micro(v float64) int64 { return int64(math.Round(v * 1_000_000)) }
func plain(u int64) float64 { return float64(u) / 1_000_000 }

type tank struct{ capacity, perLap, step, reserve int64 }

type smallRace struct {
	laps, tyreLife                                                         uint32
	base, degradation, formation, transit, refuelRate, veRate, tyreSeconds float64
	parallel                                                               bool
	fuel, ve                                                               tank
	minStops, maxStops                                                     *int
	windows                                                                []Window
}

func (r *smallRace) pitSeconds(f, v int64, change bool) float64 {
	a, b, t := plain(f)/r.refuelRate, plain(v)/r.veRate, 0.0
	if change {
		t = r.tyreSeconds
	}
	if r.parallel {
		return r.transit + max(a, b, t)
	}
	return r.transit + a + b + t
}

// brutePlan es lo fijado en una parada, en el modelo de la prueba.
type brutePlan struct {
	fuel, ve *int64
	change   *bool
}

func (p brutePlan) free() bool { return p.fuel == nil && p.ve == nil && p.change == nil }

func brutePlans(fixed []FixedStop) []brutePlan {
	out := make([]brutePlan, len(fixed))
	for i, f := range fixed {
		if f.FuelLiters != nil {
			n := micro(float64(*f.FuelLiters))
			out[i].fuel = &n
		}
		if f.VEPercent != nil {
			n := micro(float64(*f.VEPercent))
			out[i].ve = &n
		}
		out[i].change = f.ChangeTyres
	}
	return out
}

// brute recorre todos los planes y devuelve el tiempo del más rápido que cumple
// las reglas y respeta lo fijado; con calendar, solo esos tramos.
func brute(r *smallRace, fixed []brutePlan, calendar []uint32) (float64, bool) {
	required := 0
	for i, p := range fixed {
		if !p.free() {
			required = i + 1
		}
	}
	best := math.Inf(1)
	type key struct {
		done, age uint32
		stops     int
		fuel, ve  int64
		windows   int
	}
	seen := map[key]float64{}
	loads := func(t tank, level int64, fixed *int64) []int64 {
		if fixed != nil {
			if level+*fixed <= t.capacity {
				return []int64{*fixed}
			}
			return nil
		}
		var out []int64
		for n := int64(0); n <= (t.capacity-level)/t.step; n++ {
			out = append(out, n*t.step)
		}
		return out
	}
	var walk func(k key, seconds float64)
	walk = func(k key, seconds float64) {
		if calendar == nil {
			if old, ok := seen[k]; ok && old <= seconds+1e-9 {
				return
			}
			seen[k] = seconds
		}
		from, to := uint32(1), r.laps-k.done
		if calendar != nil {
			if k.stops >= len(calendar) {
				return
			}
			from, to = calendar[k.stops], min(calendar[k.stops], r.laps-k.done)
		}
		for laps := from; laps <= to; laps++ {
			fuel, ve := k.fuel-int64(laps)*r.fuel.perLap, k.ve-int64(laps)*r.ve.perLap
			if fuel < 0 || ve < 0 || (r.tyreLife > 0 && k.age+laps > r.tyreLife) {
				break
			}
			n := float64(laps)
			total := seconds + n*r.base + r.degradation*n*(n-1)/2 + r.degradation*n*float64(k.age)
			end := k.done + laps
			if end == r.laps {
				if fuel >= r.fuel.reserve && ve >= r.ve.reserve && k.stops >= required &&
					(r.minStops == nil || k.stops >= *r.minStops) && (r.maxStops == nil || k.stops <= *r.maxStops) &&
					k.windows == 1<<len(r.windows)-1 && (calendar == nil || k.stops+1 == len(calendar)) {
					best = min(best, total)
				}
				continue
			}
			if r.maxStops != nil && k.stops >= *r.maxStops {
				continue
			}
			windows := k.windows
			for i, w := range r.windows {
				if end >= w.FromLap && end <= w.ToLap {
					windows |= 1 << i
				}
			}
			var p brutePlan
			if k.stops < len(fixed) {
				p = fixed[k.stops]
			}
			change := p.change == nil || *p.change
			for _, f := range loads(r.fuel, fuel, p.fuel) {
				for _, v := range loads(r.ve, ve, p.ve) {
					age := uint32(0)
					if !change {
						age = k.age + laps
					}
					walk(key{end, age, k.stops + 1, fuel + f, ve + v, windows}, total+r.pitSeconds(f, v, change))
				}
			}
		}
	}
	walk(key{fuel: r.fuel.capacity, ve: r.ve.capacity}, r.formation)
	return best, !math.IsInf(best, 1)
}

// randomRace: 3 a 9 vueltas con rejilla gruesa.
func randomRace(t testing.TB, r *rng) (Input, smallRace) {
	laps := uint32(3 + r.below(7))
	race := smallRace{
		laps: laps, base: pick(r, 60.0, 90.5), degradation: pick(r, 0.0, 0.0, 0.25), formation: pick(r, 0.0, 30.0),
		transit: pick(r, 5.0, 20.0), refuelRate: pick(r, 1.0, 2.0, 4.0), veRate: pick(r, 5.0, 12.5),
		tyreSeconds: pick(r, 0.0, 3.0, 10.0), parallel: r.below(2) == 0, tyreLife: uint32(pick(r, 0, 0, 3, 4, 5)),
	}
	input := fuji(t, laps, true, 1_000_000)
	input.EventRules = Rules{}
	input.BaseLapSeconds = ManualScalar(race.base)
	input.DegradationPerLapSeconds = ManualScalar(race.degradation)
	input.Formation.Seconds = ManualScalar(race.formation)
	input.PitCost.TransitSeconds = ManualScalar(race.transit)
	input.PitCost.RefuelRateLPerS = ManualScalar(race.refuelRate)
	input.PitCost.VERatePPerS = ManualScalar(race.veRate)
	input.PitCost.TyreSeconds = ManualScalar(race.tyreSeconds)
	input.PitCost.ServiceMode = "sequential"
	if race.parallel {
		input.PitCost.ServiceMode = "parallel"
	}
	input.TyreLifeLaps = ManualScalar(float64(race.tyreLife))
	capacity, perLap, step := pick(r, 8.0, 10.0, 12.0), pick(r, 2.0, 3.0, 4.0), pick(r, 2.0, 4.0)
	reserve := pick(r, 0.0, 0.0, 1.0)
	input.FuelCapacityLiters, input.FuelPerLapLiters = ManualScalar(capacity), ManualScalar(perLap)
	input.Discretization.FuelLiters = F64(step)
	input.FuelReserve = nil
	if reserve > 0 {
		input.FuelReserve = amountReserve(reserve)
	}
	race.fuel = tank{micro(capacity), micro(perLap), micro(step), micro(reserve)}
	input.VirtualEnergyReserve = nil
	if r.below(2) == 0 {
		perLap, step := pick(r, 20.0, 25.0, 34.0, 50.0), pick(r, 25.0, 50.0)
		input.VECapacityPercent, input.VEPerLapPercent = ManualScalar(100), ManualScalar(perLap)
		input.Discretization.VEPercent = F64(step)
		race.ve = tank{micro(100), micro(perLap), micro(step), 0}
	} else {
		input.VECapacityPercent, input.VEPerLapPercent = ManualScalar(0), ManualScalar(0)
		race.ve = tank{step: 1}
	}
	switch r.below(5) {
	case 0:
		n := int(r.below(3))
		race.minStops = &n
	case 1:
		n := int(1 + r.below(3))
		race.maxStops = &n
	}
	if r.below(3) == 0 {
		from := uint32(1 + r.below(uint64(laps-1)))
		race.windows = []Window{{from, min(from+uint32(r.below(2)), laps-1)}}
	}
	input.EventRules = Rules{MinPitStops: race.minStops, MaxPitStops: race.maxStops, RequiredWindows: race.windows}
	return input, race
}

func amountReserve(value float64) any {
	evidence := map[string]any{
		"provenance": map[string]any{"kind": "manual", "sourceId": "test:e5e"},
		"confidence": map[string]any{"level": "low", "basis": "prueba"},
	}
	return map[string]any{"kind": "amount", "amount": map[string]any{"value": F64(value), "evidence": evidence}, "selection": evidence}
}

func f64p(v float64) *F64 { n := F64(v); return &n }
func boolp(v bool) *bool  { return &v }

func randomFixed(r *rng, race *smallRace) []FixedStop {
	fixed := make([]FixedStop, 3)
	onGrid := func(t tank) *F64 {
		return f64p(plain(int64(r.below(uint64(t.capacity/t.step)+1)) * t.step))
	}
	for range 1 + r.below(2) {
		stop := r.below(3)
		if r.below(2) == 0 {
			fixed[stop].ChangeTyres = boolp(r.below(4) == 0)
		}
		if r.below(2) == 0 {
			fixed[stop].FuelLiters = onGrid(race.fuel)
		}
		if race.ve.capacity > 0 && r.below(3) == 0 {
			fixed[stop].VEPercent = onGrid(race.ve)
		}
	}
	return fixed
}

func close9(a, b float64) bool { return math.Abs(a-b) <= max(math.Abs(a), math.Abs(b), 1)*1e-9 }

func TestFixedSearchMatchesBruteForce(t *testing.T) {
	for _, extended := range []bool{false, true} {
		r := &rng{0x2691_1001}
		if extended {
			r.state++
		}
		plans, none, kept := 0, 0, 0
		cases := 300
		if extended {
			cases = 160
		}
		for index := range cases {
			input, race := randomRace(t, r)
			fixed := randomFixed(r, &race)
			if extended {
				// Una carga inicial explícita (el depósito lleno) lleva a la extendida.
				input.Extra = map[string]any{"initialFuelLiters": ManualScalar(float64(input.FuelCapacityLiters.Value))}
				input.Budget.MaxCandidates, input.Budget.MaxIterations = 0, 0
			}
			if RunsExtendedSearch(&input) != extended {
				t.Fatal("ruta", index)
			}
			outcome, err := SolveV2Fixed(context.Background(), &input, fixed)
			if err != nil {
				t.Fatal(index, err)
			}
			want := 0
			for _, f := range fixed {
				if !f.IsAutomatic() {
					want++
				}
			}
			if outcome.Certificate.FixedStops != want {
				t.Fatal(index, "fixedStops", outcome.Certificate.FixedStops, want)
			}
			expected, ok := brute(&race, brutePlans(fixed), nil)
			if !ok {
				none++
				if outcome.Certificate.Status != NoSolution || outcome.Result.Feasible {
					t.Fatal(index, "hay plan donde la fuerza bruta no", outcome.Certificate.Status)
				}
				continue
			}
			plans++
			if outcome.Certificate.Status != Proven || !close9(float64(*outcome.CostSeconds), expected) {
				t.Fatalf("%d: %s %v, fuerza bruta %v (%+v)", index, outcome.Certificate.Status, outcome.Result.Expected.TotalSeconds, expected, race)
			}
			for i, stop := range outcome.Result.PitStops {
				if i < len(fixed) && !fixed[i].keptBy(stop) {
					t.Fatal(index, "no respeta lo fijado", i)
				}
				if !stop.ChangeTyres {
					kept++
				}
			}
			decision := decisionOfResult(&outcome.Result)
			replayed, err := ReplayDecisionV2(&input, &decision)
			if err != nil || !replayed.Feasible || !close9(float64(replayed.Evaluation.TotalSeconds), expected) {
				t.Fatal(index, "replay", err, replayed.Reasons)
			}
		}
		if plans < 40 || none < 30 || kept < 20 {
			t.Fatal("corpus pobre", plans, none, kept)
		}
	}
}

// Con calendario fijo el respaldo es exacto: hay plan cuando existe y culpa a
// la primera parada fijada con la que deja de haberlo.
func TestFallbackIsExactOnFixedCalendars(t *testing.T) {
	r := &rng{0x2690_0042}
	plans, blamed := 0, 0
	for index := 0; index < 600; index++ {
		input, race := randomRace(t, r)
		race.minStops, race.maxStops, race.windows = nil, nil, nil
		input.EventRules = Rules{}
		var stints []uint32
		for left := race.laps; left > 0; {
			n := 1 + uint32(r.below(uint64(min(left, 4))))
			stints = append(stints, n)
			left -= n
		}
		if len(stints) < 2 {
			continue
		}
		edited := editedSchedule(stints...)
		fixed := randomFixed(r, &race)[:min(3, len(stints)-1)]
		recalculation, err := RecalculateEditedPlanFixed(context.Background(), &input, &edited, fixed)
		if err != nil {
			t.Fatal(index, err)
		}
		model := brutePlans(fixed)
		_, ok := brute(&race, model, stints)
		if recalculation.Outcome.Result.Feasible != ok {
			t.Fatalf("%d: recálculo %v, fuerza bruta %v (%v %v)", index, !ok, ok, stints, fixed)
		}
		if ok {
			plans++
			if recalculation.UnreachableStop != nil {
				t.Fatal(index, "culpa con plan")
			}
			continue
		}
		var want *int
		if _, free := brute(&race, nil, stints); free {
			for stop := range model {
				if model[stop].free() {
					continue
				}
				if _, ok := brute(&race, model[:stop+1], stints); !ok {
					want = &stop
					blamed++
					break
				}
			}
		}
		if (want == nil) != (recalculation.UnreachableStop == nil) || (want != nil && *want != *recalculation.UnreachableStop) {
			t.Fatalf("%d: culpa %v, se esperaba %v (%v %v)", index, recalculation.UnreachableStop, want, stints, fixed)
		}
	}
	if plans < 100 || blamed < 50 {
		t.Fatal("corpus pobre", plans, blamed)
	}
}

func editedSchedule(stints ...uint32) EditedPlan {
	edited := EditedPlan{Stints: stints}
	lap := uint32(0)
	for _, n := range stints[:len(stints)-1] {
		lap += n
		edited.PitStopLaps = append(edited.PitStopLaps, lap)
	}
	return edited
}

// baseBounds es la entrada de Fuji sin extras con el límite de candidatos bajo.
func baseBounds(t testing.TB) Input {
	input := fuji(t, 236, true, 2_000)
	input.RaceLaps = 236
	return input
}

func twelveLaps(t testing.TB) Input {
	input := fuji(t, 12, false, 1_000_000)
	input.FuelCapacityLiters, input.FuelPerLapLiters = ManualScalar(20), ManualScalar(2)
	input.Discretization.FuelLiters = 1
	input.FuelReserve, input.VirtualEnergyReserve = nil, nil
	input.TyreLifeLaps = ManualScalar(0)
	return input
}

func liters(v float64) FixedStop { return FixedStop{FuelLiters: f64p(v)} }

func fuelLoads(o *SolverOutcome) []float64 {
	var out []float64
	for _, s := range o.Result.PitStops {
		out = append(out, float64(s.FuelLiters))
	}
	return out
}

func recalculate(t testing.TB, input *Input, edited EditedPlan, fixed ...FixedStop) FixedRecalculation {
	t.Helper()
	r, err := RecalculateEditedPlanFixed(context.Background(), input, &edited, fixed)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestFixedAmountsOnAKnownRace(t *testing.T) {
	calendar := editedSchedule(3, 6, 3)
	for _, candidates := range []int{1, 1_000_000} {
		input := twelveLaps(t)
		input.Budget.MaxCandidates = candidates
		free := recalculate(t, &input, calendar)
		if got := fuelLoads(&free.Outcome); !slices.Equal(got, []float64{0, 4}) {
			t.Fatal(candidates, "libre", got)
		}
		// La automática compensa a la fijada que carga menos.
		r := recalculate(t, &input, calendar, FixedStop{}, liters(0))
		status := Proven
		if candidates == 1 {
			status = NotProven
		}
		if got := fuelLoads(&r.Outcome); !slices.Equal(got, []float64{4, 0}) || r.UnreachableStop != nil ||
			r.Outcome.Certificate.FixedStops != 1 || r.Outcome.Certificate.Status != status {
			t.Fatal(candidates, got, r.Outcome.Certificate)
		}
		// Imposible: la culpable es la segunda.
		r = recalculate(t, &input, calendar, liters(0), liters(0))
		if r.Outcome.Result.Feasible || r.UnreachableStop == nil || *r.UnreachableStop != 1 {
			t.Fatal(candidates, "imposible", r.UnreachableStop)
		}
		if candidates == 1 && r.Fallback.String() != "Refused(FixedAmountUnreachable { stop: 1 })" {
			t.Fatal(r.Fallback)
		}
		if candidates > 1 && (r.Outcome.Certificate.Status != NoSolution || r.Fallback.Kind != FallbackNotApplicable) {
			t.Fatal(r.Outcome.Certificate, r.Fallback)
		}
		// No cabe: 7 L llegando con 14 a un depósito de 20.
		if r = recalculate(t, &input, calendar, liters(6)); !slices.Equal(fuelLoads(&r.Outcome), []float64{6, 0}) {
			t.Fatal("6 L", fuelLoads(&r.Outcome))
		}
		r = recalculate(t, &input, calendar, liters(7))
		if r.Outcome.Result.Feasible || r.UnreachableStop == nil || *r.UnreachableStop != 0 {
			t.Fatal("7 L", r.UnreachableStop)
		}
		// Un calendario imposible no es culpa de lo fijado.
		r = recalculate(t, &input, editedSchedule(11, 1), liters(2))
		if r.Outcome.Result.Feasible || r.UnreachableStop != nil {
			t.Fatal("calendario", r.UnreachableStop)
		}
	}
	input := twelveLaps(t)
	_, err := RecalculateEditedPlanFixed(context.Background(), &input, &calendar, []FixedStop{{}, {}, liters(2)})
	if err == nil || err.Error() != "fixed_stop_outside_edited_schedule" {
		t.Fatal(err)
	}
	recalculate(t, &input, calendar, liters(4), FixedStop{}, FixedStop{})
	// En la búsqueda libre, fijar la parada 2 obliga a tener dos paradas.
	outcome, err := SolveV2Fixed(context.Background(), &input, []FixedStop{{}, liters(3)})
	if err != nil || len(outcome.Result.PitStops) != 2 || outcome.Result.PitStops[1].FuelLiters != 3 || outcome.Certificate.Status != Proven {
		t.Fatal(err, outcome.Result.PitStops)
	}
	greedy, refusal := SolveGreedyFallbackFixed(&input, []FixedStop{{}, liters(3)})
	if refusal != nil || len(greedy.Result.PitStops) != 2 || greedy.Result.PitStops[1].FuelLiters != 3 {
		t.Fatal(refusal)
	}
	input.Budget.MaxCandidates = 5
	outcome, err = SolveV2Fixed(context.Background(), &input, []FixedStop{liters(4)})
	if err != nil || outcome.Certificate.Status != NotProven || outcome.Certificate.FixedStops != 1 {
		t.Fatal(err, outcome.Certificate)
	}
}

func TestFujiSecondStopLoadsFourLitresLessNotFive(t *testing.T) {
	input := baseBounds(t)
	input.Budget.MaxCandidates = 20_000
	edited := *witness(-1, 0)
	free := recalculate(t, &input, edited)
	if got := fuelLoads(&free.Outcome); !slices.Equal(got, []float64{74, 77, 79, 76, 46}) {
		t.Fatal(got)
	}
	r := recalculate(t, &input, edited, FixedStop{}, liters(73))
	if got := fuelLoads(&r.Outcome); r.Fallback.Kind != FallbackApplied || !slices.Equal(got, []float64{78, 73, 79, 76, 46}) || r.UnreachableStop != nil {
		t.Fatal(got, r.Fallback)
	}
	r = recalculate(t, &input, edited, FixedStop{}, liters(72))
	if r.Outcome.Result.Feasible || r.Fallback.Refusal != (GreedyRefusal{GreedyFixedAmountUnreachable, 1}) || *r.UnreachableStop != 1 {
		t.Fatal(r.Fallback)
	}
}

func TestFixedAmountMustBeAMultipleOfTheStep(t *testing.T) {
	input := twelveLaps(t)
	input.FuelCapacityLiters = ManualScalar(15)
	check := func(fixed FixedStop) string {
		t.Helper()
		invalid, err := CheckFixedStops(&input, []FixedStop{{}, fixed})
		if err != nil {
			t.Fatal(err)
		}
		if invalid == nil {
			return ""
		}
		return invalid.Error()
	}
	const off, out = "invalid_input: fixedStops[1].fuelLiters no es múltiplo del paso", "invalid_input: fixedStops[1].fuelLiters fuera de rango"
	a, b := 0.1, 0.2
	sum := a + b
	input.Discretization.FuelLiters = 0.1
	for _, v := range []float64{sum, 0.7 + 0.1 + 0.1} {
		if got := check(liters(v)); got != "" {
			t.Error(v, got)
		}
	}
	if got := check(liters(0.35)); got != off {
		t.Error(got)
	}
	input.Discretization.FuelLiters = 0.5
	for want, values := range map[string][]float64{
		"":  {0, 0.5, 1.5, 15, 0.1 + 0.4, 2.5 - 1e-9, 2.5 + 4e-7},
		off: {sum, 1.2, 1.499, 2.5 + 1e-6, 2.5 - 1e-6, 0.25},
		out: {-0.5, -1e-9, 15.5, math.NaN(), math.Inf(1)},
	} {
		for _, v := range values {
			if got := check(liters(v)); got != want {
				t.Error(v, got)
			}
		}
	}
	energy := func(v float64) FixedStop { return FixedStop{VEPercent: f64p(v)} }
	const veOut = "invalid_input: fixedStops[1].vePercent fuera de rango"
	if check(energy(0)) != "" || check(energy(5)) != veOut {
		t.Error("sin energía")
	}
	input.VECapacityPercent, input.VEPerLapPercent = ManualScalar(100), ManualScalar(10)
	input.Discretization.VEPercent = 2.5
	if check(energy(97.5)) != "" || check(energy(98)) != "invalid_input: fixedStops[1].vePercent no es múltiplo del paso" || check(energy(102.5)) != veOut {
		t.Error("energía")
	}
	// Cuenta el paso efectivo: 0,05 L en 15 L se engorda a 0,1 L.
	input = twelveLaps(t)
	input.FuelCapacityLiters = ManualScalar(15)
	input.Discretization.FuelLiters = 0.05
	if !RunsExtendedSearch(&input) || check(liters(0.2)) != "" || check(liters(0.15)) != off {
		t.Error("paso efectivo")
	}
	// La búsqueda, el respaldo y el recálculo rechazan lo mismo.
	input = twelveLaps(t)
	input.Discretization.FuelLiters = 0.5
	if _, err := SolveV2Fixed(context.Background(), &input, []FixedStop{liters(sum)}); err == nil ||
		err.Error() != "invalid_input: fixedStops[0].fuelLiters no es múltiplo del paso" {
		t.Error(err)
	}
	if _, refusal := SolveGreedyFallbackFixed(&input, []FixedStop{liters(sum)}); refusal == nil || refusal.Reason != GreedyServiceGrid {
		t.Error(refusal)
	}
	edited := editedSchedule(3, 6, 3)
	if _, err := RecalculateEditedPlanFixed(context.Background(), &input, &edited, []FixedStop{liters(sum)}); err == nil {
		t.Error("recálculo")
	}
}

func decisionWithStops(stints []uint32, stops [][3]float64) DecisionVector {
	var d DecisionVector
	for i, n := range stints {
		d.Stints = append(d.Stints, StintDecision{Index: i, Laps: n})
	}
	lap := uint32(0)
	for i, s := range stops {
		lap += stints[i]
		d.PitStops = append(d.PitStops, PitDecision{Lap: lap, FuelLiters: F64(s[0]), VEPercent: F64(s[1]), ChangeTyres: s[2] == 1})
	}
	return d
}

func TestReplaySaysWhereItRunsOut(t *testing.T) {
	energy := twelveLaps(t)
	energy.VECapacityPercent, energy.VEPerLapPercent = ManualScalar(100), ManualScalar(15)
	tied := twelveLaps(t)
	tied.VECapacityPercent, tied.VEPerLapPercent = ManualScalar(100), ManualScalar(10)
	worn := twelveLaps(t)
	worn.TyreLifeLaps = ManualScalar(5)
	short := twelveLaps(t)
	short.FuelReserve = amountReserve(3)
	for _, c := range []struct {
		name     string
		input    Input
		decision DecisionVector
		reason   string
		failure  *ReplayFailure
	}{
		{"combustible", twelveLaps(t), decisionWithStops([]uint32{3, 9}, [][3]float64{{0, 0, 1}}), "resource_exhausted", &ReplayFailure{1, 11, ExhaustedFuel}},
		{"combustible antes que energía", tied, decisionWithStops([]uint32{11, 1}, [][3]float64{{0, 0, 1}}), "resource_exhausted", &ReplayFailure{0, 11, ExhaustedFuel}},
		{"llega", twelveLaps(t), decisionWithStops([]uint32{3, 9}, [][3]float64{{4, 0, 1}}), "", nil},
		{"primer tramo", twelveLaps(t), decisionWithStops([]uint32{11, 1}, [][3]float64{{0, 0, 1}}), "resource_exhausted", &ReplayFailure{0, 11, ExhaustedFuel}},
		{"energía", energy, decisionWithStops([]uint32{8, 4}, [][3]float64{{4, 60, 1}}), "resource_exhausted", &ReplayFailure{0, 7, ExhaustedVirtualEnergy}},
		{"ruedas", worn, decisionWithStops([]uint32{4, 4, 4}, [][3]float64{{4, 0, 0}, {4, 0, 1}}), "resource_exhausted", &ReplayFailure{1, 6, ExhaustedTyres}},
		{"ruedas nuevas", worn, decisionWithStops([]uint32{4, 4, 4}, [][3]float64{{4, 0, 1}, {4, 0, 1}}), "", nil},
		{"reserva", short, decisionWithStops([]uint32{3, 9}, [][3]float64{{4, 0, 1}}), "reserve_not_met", nil},
	} {
		r, err := ReplayDecisionV2(&c.input, &c.decision)
		if err != nil {
			t.Fatal(c.name, err)
		}
		code := ""
		if len(r.Reasons) > 0 {
			code = r.Reasons[0].Code
		}
		same := (r.Failure == nil) == (c.failure == nil) && (r.Failure == nil || *r.Failure == *c.failure)
		if r.Feasible != (c.reason == "") || code != c.reason || !same {
			t.Error(c.name, code, r.Failure)
		}
		if !r.Feasible && (len(r.Stints) != 0 || has(tree(r), "failure")) {
			t.Error(c.name, "json")
		}
	}
}
