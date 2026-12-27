package strategy

import (
	"context"
	"fmt"
	"math"
	"slices"
	"testing"
)

// Las pruebas de fuerza bruta de tests/tyre_wear.rs que no dependen solo del
// replay sin inventario: juegos físicos, curva combinada, compuesto en mojado y
// clima con pilotos. Misma semilla y mismo orden de consultas que Rust.

// wear es lo que pierde una vuelta según la edad de las ruedas (1 la primera).
type wear struct {
	slope  float64
	points [][2]float64 // edad, pérdida
	tail   float64
}

func (w wear) lap(age uint32) float64 {
	if w.points == nil {
		return w.slope * float64(age-1)
	}
	at := float64(age)
	first, last := w.points[0], w.points[len(w.points)-1]
	if at <= first[0] {
		return first[1]
	}
	if at > last[0] {
		slope := 0.0
		if n := len(w.points); n > 1 {
			slope = (last[1] - w.points[n-2][1]) / (last[0] - w.points[n-2][0])
		}
		return last[1] + (at-last[0])*max(slope, w.tail, 0)
	}
	right := slices.IndexFunc(w.points, func(p [2]float64) bool { return at <= p[0] })
	l, r := w.points[right-1], w.points[right]
	return l[1] + (at-l[0])/(r[0]-l[0])*(r[1]-l[1])
}

func (w wear) stint(age, laps uint32) float64 {
	sum := 0.0
	for lap := uint32(1); lap <= laps; lap++ {
		sum += w.lap(age + lap)
	}
	return sum
}

var testManual = map[string]any{"kind": "manual", "sourceId": "test:2691"}

func wearBase(t testing.TB) Input {
	input := fujiInput(t)
	input.Extra = map[string]any{}
	input.Budget = Budget{P95Millis: 60_000}
	input.FuelReserve, input.VirtualEnergyReserve = nil, nil
	input.VECapacityPercent, input.VEPerLapPercent = ManualScalar(0), ManualScalar(0)
	return input
}

func solved(t testing.TB, input *Input) SolverOutcome {
	t.Helper()
	o, err := SolveV2Cancellable(context.Background(), input)
	if err != nil {
		t.Fatal(err)
	}
	return o
}

// pitModel es la parada sin código del paquete.
func pitModel(transit, tyres, rate float64, parallel bool, liters uint32, change bool) float64 {
	fuel := float64(liters) / rate
	if !change {
		tyres = 0
	}
	if parallel {
		return transit + max(fuel, tyres)
	}
	return transit + fuel + tyres
}

func serviceMode(parallel bool) string {
	if parallel {
		return "parallel"
	}
	return "sequential"
}

type setCompound struct {
	name string
	pace float64
	wear wear
}

// setRace es una carrera con juegos contados: sets[i] es el compuesto del juego i.
type setRace struct {
	laps                         uint32
	base, formation, transit     float64
	refuelRate, tyreSeconds      float64
	parallel                     bool
	life, capacity, perLap, step uint32
	compounds                    []setCompound
	sets                         []int
}

type setStint struct {
	set  int
	laps uint32
}

func randomSetRace(r *rng) setRace {
	curve := wear{points: [][2]float64{{1, 0}, {2, pick(r, 0.5, 1.0)}, {3, 2}}}
	soft := setCompound{name: "soft", pace: pick(r, -1.0, -2.0)}
	if r.below(3) == 0 {
		soft.wear = curve
	} else {
		soft.wear = wear{slope: pick(r, 0.4, 0.8, 1.5)}
	}
	hard := setCompound{name: "hard", wear: wear{slope: pick(r, 0.0, 0.1, 0.3)}}
	race := setRace{compounds: []setCompound{hard, soft}}
	if r.below(4) == 0 {
		race.compounds = []setCompound{soft}
	}
	for compound := range race.compounds {
		for n := r.below(2) + 1; n > 0; n-- {
			race.sets = append(race.sets, compound)
		}
	}
	race.laps = 3 + uint32(r.below(4))
	race.base = 90
	race.formation = pick(r, 0.0, 3.0)
	race.transit = pick(r, 4.0, 10.0)
	race.refuelRate = pick(r, 1.0, 2.0)
	race.tyreSeconds = pick(r, 0.0, 1.0, 3.0)
	race.parallel = r.below(2) == 0
	race.life = pick[uint32](r, 0, 0, 3, 4)
	race.capacity = pick[uint32](r, 2, 4)
	race.perLap = 1
	race.step = pick[uint32](r, 1, 2)
	return race
}

func (s *setRace) tyreID(set, corner int) string {
	return fmt.Sprintf("%s-%d-%d", s.compounds[s.sets[set]].name, set, corner)
}

func (s *setRace) input(t testing.TB) Input {
	input := wearBase(t)
	input.RaceLaps = s.laps
	input.BaseLapSeconds, input.DegradationPerLapSeconds = ManualScalar(s.base), ManualScalar(0)
	input.Formation.Seconds = ManualScalar(s.formation)
	input.PitCost.TransitSeconds, input.PitCost.RefuelRateLPerS = ManualScalar(s.transit), ManualScalar(s.refuelRate)
	input.PitCost.TyreSeconds, input.PitCost.ServiceMode = ManualScalar(s.tyreSeconds), serviceMode(s.parallel)
	input.TyreLifeLaps = ManualScalar(float64(s.life))
	input.FuelCapacityLiters, input.FuelPerLapLiters = ManualScalar(float64(s.capacity)), ManualScalar(float64(s.perLap))
	input.Discretization.FuelLiters = F64(s.step)
	var tyres, paces []any
	for set := range s.sets {
		for corner := range 4 {
			tyres = append(tyres, map[string]any{
				"id": s.tyreID(set, corner), "compound": s.compounds[s.sets[set]].name, "origin": "event_allocation",
				"condition": map[string]any{"minimumRemainingPercent": 100, "maximumRemainingPercent": 100,
					"provenance": testManual, "confidence": map[string]any{"level": "high", "basis": "prueba"}},
				"state": "free", "stints": 0,
			})
		}
	}
	for _, c := range s.compounds {
		entry := map[string]any{"compound": c.name, "presence": "valid", "provenance": testManual,
			"confidence":       map[string]any{"sampleSize": 1, "computationVersion": "solver-input.v2"},
			"paceDeltaSeconds": c.pace, "degradationPerLapSeconds": c.wear.slope}
		if c.wear.points != nil {
			var points []any
			for _, p := range c.wear.points {
				points = append(points, map[string]any{"lapInStint": int(p[0]), "deltaSeconds": p[1]})
			}
			entry["curve"] = points
		}
		paces = append(paces, entry)
	}
	input.Extra["tyreInventory"] = map[string]any{"maximum": len(tyres), "tyres": tyres}
	input.Extra["compoundPace"] = paces
	return input
}

func (s *setRace) pitSeconds(liters uint32, change bool) float64 {
	return pitModel(s.transit, s.tyreSeconds, s.refuelRate, s.parallel, liters, change)
}

func (s *setRace) drive(set int, age, laps uint32) float64 {
	c := &s.compounds[s.sets[set]]
	return float64(laps)*(s.base+c.pace) + c.wear.stint(age, laps)
}

type setKey struct {
	done, fuel uint32
	set        int
	usage      [4]uint32
}

// best es el plan más rápido probando todo; false: no hay plan.
func (s *setRace) best() (float64, bool) {
	memo := map[setKey]float64{}
	var usage [4]uint32
	best := math.Inf(1)
	for set := range s.sets {
		best = min(best, s.rest(0, s.capacity, set, usage, memo))
	}
	return s.formation + best, !math.IsInf(best, 1)
}

// rest es lo mínimo que queda al empezar un tramo tras la vuelta done; +Inf si
// no se puede acabar.
func (s *setRace) rest(done, fuel uint32, set int, usage [4]uint32, memo map[setKey]float64) float64 {
	key := setKey{done, fuel, set, usage}
	if known, ok := memo[key]; ok {
		return known
	}
	best := math.Inf(1)
	for laps := uint32(1); laps <= s.laps-done; laps++ {
		if laps*s.perLap > fuel || (s.life > 0 && usage[set]+laps > s.life) {
			break
		}
		drive := s.drive(set, usage[set], laps)
		left := fuel - laps*s.perLap
		after := 0.0
		if done+laps != s.laps {
			worn := usage
			worn[set] += laps
			after = math.Inf(1)
			for load := uint32(0); load <= (s.capacity-left)/s.step*s.step; load += s.step {
				for next := range s.sets {
					after = min(after, s.pitSeconds(load, next != set)+s.rest(done+laps, left+load, next, worn, memo))
				}
			}
		}
		best = min(best, drive+after)
	}
	memo[key] = best
	return best
}

// evaluate recorre un plan vuelta a vuelta; fail es la primera vuelta que las
// ruedas no aguantan, o cero.
func (s *setRace) evaluate(plan []setStint, loads []uint32) (degradation, total float64, fail uint32) {
	var usage [4]uint32
	done := uint32(0)
	total = s.formation
	for i, stint := range plan {
		if s.life > 0 && usage[stint.set]+stint.laps > s.life {
			return 0, 0, done + s.life - usage[stint.set] + 1
		}
		degradation += s.compounds[s.sets[stint.set]].wear.stint(usage[stint.set], stint.laps)
		total += s.drive(stint.set, usage[stint.set], stint.laps)
		usage[stint.set] += stint.laps
		done += stint.laps
		if i+1 < len(plan) {
			total += s.pitSeconds(loads[i], plan[i+1].set != stint.set)
		}
	}
	return degradation, total, 0
}

func (s *setRace) decision(plan []setStint, loads []uint32) DecisionVector {
	var d DecisionVector
	lap := uint32(0)
	for i, stint := range plan {
		d.Stints = append(d.Stints, StintDecision{Index: i, Laps: stint.laps, Compound: s.compounds[s.sets[stint.set]].name,
			TyreFitment: &Fitment{s.tyreID(stint.set, 0), s.tyreID(stint.set, 1), s.tyreID(stint.set, 2), s.tyreID(stint.set, 3)}})
		if i+1 < len(plan) {
			lap += stint.laps
			d.PitStops = append(d.PitStops, PitDecision{Lap: lap, FuelLiters: F64(loads[i]), ChangeTyres: plan[i+1].set != stint.set})
		}
	}
	return d
}

// planOfDecision es el plan publicado en los términos del modelo.
func (s *setRace) planOfDecision(t testing.TB, d *DecisionVector) (plan []setStint, loads []uint32) {
	t.Helper()
	for _, stint := range d.Stints {
		set := 0
		for set < len(s.sets) && s.tyreID(set, 0) != stint.TyreFitment.FrontLeft {
			set++
		}
		plan = append(plan, setStint{set, stint.Laps})
	}
	for i, stop := range d.PitStops {
		liters := uint32(math.Round(float64(stop.FuelLiters)))
		if !close9(float64(stop.FuelLiters), float64(liters)) || stop.ChangeTyres != (plan[i].set != plan[i+1].set) {
			t.Fatal("parada", i, stop, plan)
		}
		loads = append(loads, liters)
	}
	return plan, loads
}

func keptAndChanged(plan []setStint) (kept, changed, remounted bool) {
	for i := 1; i < len(plan); i++ {
		if plan[i].set == plan[i-1].set {
			kept = true
			continue
		}
		changed = true
		remounted = remounted || slices.ContainsFunc(plan[:i-1], func(p setStint) bool { return p.set == plan[i].set })
	}
	return
}

func count(n *int, yes bool) {
	if yes {
		*n++
	}
}

func TestReplayWithTyreSetsWearsEachSetByItsAge(t *testing.T) {
	r := &rng{0x2691_0004}
	var kept, remounted, wornOut, curves int
	for index := range 400 {
		race := randomSetRace(r)
		// El depósito cubre la carrera: aquí solo se miran las ruedas.
		race.laps += uint32(r.below(6))
		race.capacity = race.laps
		race.life = pick[uint32](r, 0, 0, 5, 8)
		var plan []setStint
		for left := race.laps; left > 0; {
			laps := left
			if len(plan) != 4 {
				laps = 1 + uint32(r.below(uint64(min(left, 4))))
			}
			set := -1
			if len(plan) > 0 && r.below(2) == 0 {
				set = plan[len(plan)-1].set
			}
			if set < 0 {
				set = int(r.below(uint64(len(race.sets))))
			}
			plan = append(plan, setStint{set, laps})
			left -= laps
		}
		loads := make([]uint32, len(plan)-1)
		input, decision := race.input(t), race.decision(plan, loads)
		replayed, err := ReplayDecisionV2(&input, &decision)
		if err != nil {
			t.Fatal(index, err)
		}
		degradation, total, fail := race.evaluate(plan, loads)
		if fail != 0 {
			wornOut++
			if replayed.Feasible || replayed.Failure == nil || replayed.Failure.Resource != ExhaustedTyres || replayed.Failure.Lap != fail {
				t.Fatal(index, race, plan, fail, replayed.Failure)
			}
			continue
		}
		e := replayed.Evaluation
		if !replayed.Feasible || !close9(float64(e.DegradationSeconds), degradation) || !close9(float64(e.TotalSeconds), total) {
			t.Fatal(index, race, plan, replayed.Reasons, e.DegradationSeconds, degradation, e.TotalSeconds, total)
		}
		k, _, again := keptAndChanged(plan)
		count(&kept, k)
		count(&remounted, again)
		count(&curves, slices.ContainsFunc(plan, func(p setStint) bool { return race.compounds[race.sets[p.set]].wear.points != nil }))
	}
	if kept <= 100 || remounted <= 25 || wornOut <= 40 || curves <= 40 {
		t.Fatal("corpus pobre", kept, remounted, wornOut, curves)
	}
}

func TestSearchWithTyreSetsFindsTheFastestPlan(t *testing.T) {
	r := &rng{0x2691_0005}
	var plans, none, kept, changed int
	for index := range 110 {
		race := randomSetRace(r)
		race.laps = min(race.laps, 5)
		input := race.input(t)
		if !RunsExtendedSearch(&input) {
			t.Fatal(index, "con inventario")
		}
		o := solved(t, &input)
		best, ok := race.best()
		if !ok {
			none++
			if o.Certificate.Status != NoSolution {
				t.Fatal(index, race, "no hay plan", o.Certificate.Status)
			}
			continue
		}
		plans++
		if o.Certificate.Status != Proven || !close9(float64(*o.CostSeconds), best) {
			t.Fatal(index, race, o.Certificate.Status, o.CostSeconds, best)
		}
		plan, loads := race.planOfDecision(t, o.Result.Best)
		degradation, total, fail := race.evaluate(plan, loads)
		if fail != 0 || !close9(total, best) || !close9(float64(o.Result.Expected.DegradationSeconds), degradation) {
			t.Fatal(index, race, plan, fail, total, degradation)
		}
		k, c, _ := keptAndChanged(plan)
		count(&kept, k)
		count(&changed, c)
	}
	if plans <= 60 || none <= 3 || kept <= 10 || changed <= 15 {
		t.Fatal("corpus pobre", plans, none, kept, changed)
	}
}

func oracleNamed(t testing.TB, file, name string) any {
	t.Helper()
	for _, c := range cases(t, file) {
		if str(get(c, "name")) == name {
			return c
		}
	}
	t.Fatal("caso ausente", name)
	return nil
}

func TestCombinedCurveFollowsTyreAgeWhenTyresAreKept(t *testing.T) {
	c := oracleNamed(t, "solver-projection.json", "projection-curve")
	input := inputOf(t, get(c, "input"))
	if f64Or(get(c, "result", "expected", "degradationSeconds")) != 0.5 {
		t.Fatal("el oráculo ha cambiado")
	}
	curve := wear{points: [][2]float64{{1, -0.5}, {3, 1}}, tail: 1.5 / math.Sqrt(5)}
	if !close9(curve.stint(0, 2)+curve.stint(0, 3), 0.5) || !close9(curve.stint(0, 5), 5) {
		t.Fatal("modelo")
	}
	decision := decisionOfValue(t, get(c, "result", "best"))
	for i := range decision.PitStops {
		decision.PitStops[i].ChangeTyres = false
	}
	r, err := ReplayDecisionV2(&input, &decision)
	if err != nil || !r.Feasible || !close9(float64(r.Evaluation.DegradationSeconds), 5) {
		t.Fatal(err, r.Reasons, r.Evaluation.DegradationSeconds)
	}
}

func TestCompoundWearInTheWetFollowsTyreAge(t *testing.T) {
	c := oracleNamed(t, "solver-weather.json", "weather-override-compound")
	input := inputOf(t, get(c, "input"))
	var soft []string
	for _, tyre := range arr(get(input.Extra["tyreInventory"], "tyres")) {
		if str(get(tyre, "compound")) == "soft" {
			soft = append(soft, str(get(tyre, "id")))
		}
	}
	fitment := &Fitment{soft[0], soft[1], soft[2], soft[3]}
	decision := DecisionVector{
		Stints: []StintDecision{{Laps: 2, Compound: "soft", TyreFitment: fitment},
			{Index: 1, Laps: 3, Compound: "soft", TyreFitment: fitment}},
		PitStops: []PitDecision{{Lap: 2, FuelLiters: 2}},
	}
	r, err := ReplayDecisionV2(&input, &decision)
	if err != nil || !r.Feasible || !close9(float64(r.Evaluation.DegradationSeconds), 9.8) {
		t.Fatal(err, r.Reasons, r.Evaluation.DegradationSeconds)
	}
}

type pilot struct{ base, wetPace, wetFuel float64 }

// wetRace: pronóstico de lluvia, dos pilotos y un juego de blando y otro de duro.
type wetRace struct {
	laps                    uint32
	rain                    [5]float64
	formation, transit      float64
	refuelRate, tyreSeconds float64
	parallel                bool
	capacity                uint32
	humidPace, humidFuel    float64
	pilots                  [2]pilot
	compounds               [2][2]float64 // blando y duro: ritmo y pérdida
}

// oracleWet es `weather-driver`, tal como está en el oráculo.
var oracleWet = wetRace{laps: 5, rain: [5]float64{0, 20, 60, 80, 80}, formation: 3, transit: 10, refuelRate: 2, tyreSeconds: 3,
	parallel: true, capacity: 4, humidPace: 2, humidFuel: 0.9, pilots: [2]pilot{{90, 10, 0.9}, {91, 0, 0.5}},
	compounds: [2][2]float64{{-1, 0.8}, {0, 0.1}}}

func randomWet(r *rng) wetRace {
	var w wetRace
	w.laps = 4 + uint32(r.below(3))
	w.rain = pick(r, [5]float64{0, 20, 60, 80, 80}, [5]float64{0, 0, 30, 70, 90}, [5]float64{80, 60, 30, 0, 0}, [5]float64{0, 10, 25, 40, 10})
	w.formation = 3
	w.transit = pick(r, 4.0, 10.0)
	w.refuelRate = pick(r, 1.0, 2.0)
	w.tyreSeconds = pick(r, 0.0, 3.0, 6.0)
	w.parallel = r.below(2) == 0
	w.capacity = pick[uint32](r, 3, 4, 5)
	w.humidPace = pick(r, 0.0, 2.0)
	w.humidFuel = pick(r, 0.9, 1.0)
	w.pilots[0] = pilot{base: 90, wetPace: pick(r, 0.0, 4.0, 10.0), wetFuel: pick(r, 0.9, 1.2)}
	w.pilots[1].base = pick(r, 90.5, 91.0)
	w.pilots[1].wetPace = pick(r, 0.0, 3.0)
	w.pilots[1].wetFuel = pick(r, 0.5, 0.8)
	w.compounds[0][0] = pick(r, -1.0, -2.0)
	w.compounds[0][1] = pick(r, 0.4, 0.8, 1.5)
	w.compounds[1][1] = pick(r, 0.0, 0.1, 0.3)
	return w
}

// input es la entrada del oráculo con los números de esta carrera.
func (w *wetRace) input(t testing.TB) Input {
	input := get(oracleNamed(t, "solver-weather.json", "weather-driver"), "input")
	set := func(v any, key string, value any) { object(v)[key] = normalize(value) }
	set(input, "raceLaps", w.laps)
	set(get(input, "budget"), "p95Millis", 600_000)
	set(get(input, "formation", "seconds"), "value", w.formation)
	set(get(input, "fuelCapacityLiters"), "value", float64(w.capacity))
	cost := get(input, "pitCost")
	set(get(cost, "transitSeconds"), "value", w.transit)
	set(get(cost, "refuelRateLPerS"), "value", w.refuelRate)
	set(get(cost, "tyreSeconds"), "value", w.tyreSeconds)
	set(cost, "serviceMode", serviceMode(w.parallel))
	for i, node := range arr(get(input, "weather", "scenario", "nodes")) {
		set(node, "rainChance", w.rain[i])
	}
	for i, p := range w.pilots {
		set(get(arr(get(input, "driverProfiles"))[i], "manual"), "baseLapSeconds", p.base)
	}
	buckets := arr(get(input, "weather", "bucketParameters"))
	set(buckets[0], "paceDeltaSeconds", w.humidPace)
	set(buckets[0], "fuelPerLapLiters", w.humidFuel)
	for i, p := range w.pilots {
		wet := arr(get(buckets[1], "driverProfiles"))[i]
		set(wet, "paceDeltaSeconds", p.wetPace)
		set(wet, "fuelPerLapLiters", p.wetFuel)
	}
	for i, name := range []string{"soft", "hard"} {
		for _, entry := range arr(get(input, "compoundPace")) {
			if str(get(entry, "compound")) == name {
				set(entry, "paceDeltaSeconds", w.compounds[i][0])
				set(entry, "degradationPerLapSeconds", w.compounds[i][1])
			}
		}
	}
	return inputOf(t, input)
}

// sky: 0 seco, 1 húmedo (20 %), 2 mojado (60 %).
func (w *wetRace) sky(lap uint32) int {
	place := float64(lap-1) / float64(max(w.laps-1, 1)) * 4
	left := min(int(place), 4)
	rain := w.rain[4]
	if left < 4 {
		rain = w.rain[left] + (w.rain[left+1]-w.rain[left])*(place-float64(left))
	}
	switch {
	case rain >= 60:
		return 2
	case rain >= 20:
		return 1
	}
	return 0
}

// lap es el tiempo y las millonésimas de litro de una vuelta.
func (w *wetRace) lap(lap uint32, who, compound int, age uint32) (float64, int64) {
	p := w.pilots[who]
	weather, fuel := 0.0, 1.0
	switch w.sky(lap) {
	case 1:
		weather, fuel = w.humidPace, w.humidFuel
	case 2:
		weather, fuel = p.wetPace, p.wetFuel
	}
	c := w.compounds[compound]
	return p.base + weather + c[0] + c[1]*float64(age-1), micro(fuel)
}

type wetKey struct {
	done  uint32
	fuel  int64
	set   int
	usage [2]uint32
}

func (w *wetRace) best() (float64, bool) {
	memo := map[wetKey]float64{}
	best := math.Inf(1)
	for set := range 2 {
		best = min(best, w.rest(0, micro(float64(w.capacity)), set, [2]uint32{}, memo))
	}
	return w.formation + best, !math.IsInf(best, 1)
}

func (w *wetRace) rest(done uint32, fuel int64, set int, usage [2]uint32, memo map[wetKey]float64) float64 {
	key := wetKey{done, fuel, set, usage}
	if known, ok := memo[key]; ok {
		return known
	}
	best := math.Inf(1)
	for who := range 2 {
		seconds, left := 0.0, fuel
		for laps := uint32(1); laps <= w.laps-done; laps++ {
			time, used := w.lap(done+laps, who, set, usage[set]+laps)
			seconds, left = seconds+time, left-used
			if left < 0 {
				break
			}
			after := 0.0
			if done+laps != w.laps {
				worn := usage
				worn[set] += laps
				after = math.Inf(1)
				room := micro(float64(w.capacity)) - left
				for load := uint32(0); load <= uint32(room/1_000_000); load++ {
					for next := range 2 {
						pit := pitModel(w.transit, w.tyreSeconds, w.refuelRate, w.parallel, load, next != set)
						after = min(after, pit+w.rest(done+laps, left+int64(load)*1_000_000, next, worn, memo))
					}
				}
			}
			best = min(best, seconds+after)
		}
	}
	memo[key] = best
	return best
}

func TestWeatherDriverIsProvenAndReallyTheFastest(t *testing.T) {
	race := oracleWet
	noStop := 0.0
	for lap := uint32(1); lap <= 5; lap++ {
		if race.sky(lap) != []int{0, 1, 2, 2, 2}[lap-1] {
			t.Fatal("cielo")
		}
		seconds, _ := race.lap(lap, 1, 1, lap)
		noStop += seconds
	}
	if best, ok := race.best(); !ok || !close9(best, 461) || !close9(race.formation+noStop, 461) {
		t.Fatal(best, noStop)
	}
	input := inputOf(t, get(oracleNamed(t, "solver-weather.json", "weather-driver"), "input"))
	o := solved(t, &input)
	plan := o.Result.Best
	if o.Certificate.Status != Proven || !close9(float64(*o.CostSeconds), 461) || len(plan.PitStops) != 0 ||
		plan.Stints[0].Driver != "b" || plan.Stints[0].Compound != "hard" {
		t.Fatal(o.Certificate.Status, plan)
	}
	rebuilt := race.input(t)
	if o := solved(t, &rebuilt); !close9(float64(*o.CostSeconds), 461) {
		t.Fatal(*o.CostSeconds)
	}
}

func TestRacesLikeWeatherDriverAreOnlyProvenWithTheFastestPlan(t *testing.T) {
	r := &rng{0x2691_0006}
	var proven, stops, swaps int
	for index := range 12 {
		race := randomWet(r)
		input := race.input(t)
		o := solved(t, &input)
		best, ok := race.best()
		if !ok {
			if o.Result.Feasible {
				t.Fatal(index, race, "no hay plan")
			}
			continue
		}
		if o.CostSeconds == nil {
			if o.Certificate.Status == NoSolution {
				t.Fatal(index, race, "hay plan", best)
			}
			continue
		}
		cost := float64(*o.CostSeconds)
		if cost < best-1e-9*best || (o.Certificate.Status == Proven && !close9(cost, best)) {
			t.Fatal(index, race, o.Certificate.Status, cost, best)
		}
		count(&proven, o.Certificate.Status == Proven)
		plan := o.Result.Best
		count(&stops, len(plan.PitStops) > 0)
		count(&swaps, slices.ContainsFunc(plan.Stints, func(s StintDecision) bool { return s.Driver != plan.Stints[0].Driver }))
	}
	if proven <= 5 || stops <= 3 || swaps == 0 {
		t.Fatal("corpus pobre", proven, stops, swaps)
	}
}
