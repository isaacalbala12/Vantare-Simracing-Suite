package strategy

// Fronteras sueltas del cálculo que los oráculos no rozan.

import (
	"context"
	"strings"
	"testing"
)

// Como en fixed_tyres.rs, pero con depósito para diez vueltas para que manden las
// ruedas: su vida se reparte con el tramo que sigue sin cambiarlas; sin
// preverlo, el primero gastaría las ocho y no habría plan.
func TestFallbackSharesTyreLifeAcrossKeptStops(t *testing.T) {
	input := twelveLaps(t)
	input.TyreLifeLaps = ManualScalar(8)
	out, refusal := SolveGreedyFallbackFixed(&input, []FixedStop{{ChangeTyres: boolp(false)}})
	if refusal != nil {
		t.Fatal(refusal)
	}
	s := out.Result.Stints
	if out.Result.PitStops[0].ChangeTyres || s[0]+s[1] != 8 || s[0] >= 8 {
		t.Fatal(s, out.Result.PitStops)
	}
}

// Cada dato que separa dos planes parciales impide que uno descarte al otro.
func TestDominanceKeepsStatesThatCanStillDiffer(t *testing.T) {
	percent := map[string]any{"kind": "percent"}
	base := state{run: run{tank: pair{10, 10}}}
	spent := base
	spent.used = pair{1, 1}
	heavier := base
	heavier.tank = pair{11, 10}
	faster, mounted := base, base
	faster.evaluation.TotalSeconds = -1
	mounted.mounted = 1
	seconds := F64(3600)
	for name, c := range map[string]struct {
		m    model
		l, r state
		want bool
	}{
		"más rápido":                 {model{}, faster, base, true},
		"más rápido, por duración":   {model{dims: dimensions{RaceDurationSeconds: &seconds}}, faster, base, false},
		"más lento":                  {model{}, base, faster, false},
		"compuesto obligatorio":      {model{}, base, mounted, false},
		"iguales":                    {model{}, base, base, true},
		"gasto sin reserva en %":     {model{}, spent, base, true},
		"gasto con % de combustible": {model{input: Input{FuelReserve: percent}}, spent, base, false},
		"gasto con % de energía":     {model{input: Input{VirtualEnergyReserve: percent}}, spent, base, false},
		"más carga sin peso":         {model{}, heavier, base, true},
		"más carga con peso":         {model{fuelWeight: 0.1}, heavier, base, false},
	} {
		rule := newDominance(&c.m, false, 0)
		if got := rule.over(&c.l, &c.r); got != c.want {
			t.Error(name, got)
		}
	}
	// Con una parada fijada por delante el nivel tiene que ser el mismo.
	for fixedStops, want := range []bool{true, false} {
		rule := newDominance(&model{}, false, fixedStops)
		if got := rule.over(&heavier, &base); got != want {
			t.Error("paradas fijadas:", fixedStops, got)
		}
	}
}

func TestTyreSetChoice(t *testing.T) {
	var tyres []PhysicalTyre
	for _, id := range []string{"a", "b", "c", "d", "z"} {
		tyres = append(tyres, PhysicalTyre{ID: id, Compound: "soft", State: "free"})
	}
	tyres[4].LockedCorner = "front_left"
	var chosen []string
	if !assign(tyres, "soft", &chosen, map[string]bool{}) || chosen[0] != "z" {
		t.Error("la rueda ya fijada a la esquina va primero", chosen)
	}
	a, b := choice{"soft", &Fitment{FrontLeft: "a"}}, choice{"soft", &Fitment{FrontLeft: "b"}}
	m := tyreModel{compounds: map[string]*CompoundPace{"soft": {}}, choices: []choice{a, b}}
	if got, ok := m.resolve("soft", nil, &a, true); !ok || !got.equal(b) {
		t.Error("cambiar monta otro juego", got, ok)
	}
	m.choices = m.choices[:1]
	if _, ok := m.resolve("soft", nil, &a, true); ok {
		t.Error("cambiar no puede repetir el montado")
	}
}

// weatherScenario es un escenario seco y válido.
func weatherScenario(id, generatedAt string) map[string]any {
	var nodes []any
	for _, progress := range []string{"START", "25", "50", "75", "FINISH"} {
		nodes = append(nodes, map[string]any{"progress": progress, "rainChance": 0, "sky": "clear", "airTempC": 20, "trackTempC": 30})
	}
	return map[string]any{"contractVersion": "weatherscenario.v1", "scenarioId": id, "combinationId": "c", "generatedAt": generatedAt, "nodes": nodes,
		"provenance": map[string]any{"source": "s", "capturedAt": "2026-01-01T00:00:00Z", "freshUntil": "2026-01-02T00:00:00Z"}}
}

func TestWeatherModelAuthorities(t *testing.T) {
	input := Input{RaceLaps: 3}
	drivers := []driver{{id: "a", base: 90}, {id: "b", base: 90}}
	projection := tree(map[string]any{"fuelConsumption": map[string]any{"presence": "valid", "byClimateBucket": map[string]any{"dry": 2.5}}})
	build := func(bucket WeatherBucket) (weatherModel, error) {
		bucket.Bucket = "dry"
		bucket.Provenance = tree(map[string]any{"kind": "manual", "sourceId": "s"})
		bucket.Confidence = tree(map[string]any{"computationVersion": "v"})
		plan := WeatherPlan{Scenario: tree(weatherScenario("w", "2026-01-01T00:00:00Z")), BucketParameters: List[WeatherBucket]{bucket}}
		return newWeatherModel(&input, &plan, drivers, &tyreModel{}, nil, projection)
	}
	for want, bucket := range map[string]WeatherBucket{
		"weather profiles must cover every driver":            {DriverProfiles: List[WeatherDriver]{{DriverID: "a"}}},
		"weather consumption duplicates projection authority": {FuelPerLapLiters: f64p(3)},
	} {
		if _, err := build(bucket); err == nil || err.Error() != "invalid_input: "+want {
			t.Error(want, err)
		}
	}
	m, err := build(WeatherBucket{})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := m.consumption(true, 1, "a", 7); err != nil || got != 2_500_000 {
		t.Error("el consumo por clima de la proyección manda", got, err)
	}
}

func TestDriverTimeWindowsAreOpenAtTheirEdges(t *testing.T) {
	m := model{dims: dimensions{DriverProfiles: make([]DriverProfile, 1)}, drivers: []driver{{id: "a"}},
		rules: extraRules{DriverLimits: map[string]DriverLimit{"a": {UnavailableTime: []TimeWindow{{100, 200}}}}}}
	for _, c := range []struct {
		from, to F64
		want     string
	}{{0, 100, ""}, {0, 101, "driver_unavailable_time"}, {200, 300, ""}, {199, 300, "driver_unavailable_time"}} {
		if got := m.applyDriver(&driverState{}, 0, 1, 1, &Evaluation{TotalSeconds: c.from}, &Evaluation{TotalSeconds: c.to}); got != c.want {
			t.Error(c.from, c.to, got)
		}
	}
}

// La cota de tres tramos o más: 12 vueltas en tres de 4 (3×6 s de desgaste y
// dos paradas de 10 s).
func TestMultiStopBoundStartsAtThreeStints(t *testing.T) {
	m := model{input: Input{RaceLaps: 12}, levels: []savingLevel{{Level: "none"}}, drivers: []driver{{base: 100}},
		pacePoints: []CurvePoint{{1, 0}, {12, 11}}}
	m.input.PitCost.TransitSeconds = ManualScalar(10)
	m.input.PitCost.RefuelRateLPerS, m.input.PitCost.VERatePPerS = ManualScalar(1), ManualScalar(1)
	got, ok, err := multiPitBound(context.Background().Done(), &m, limit{millis: -1})
	if err != nil || !ok || got != 12*100+3*6+2*10 {
		t.Fatal(got, ok, err)
	}
}

func TestAdverseEnvelopeRaisesEveryUpperRange(t *testing.T) {
	input := Input{Extra: map[string]any{
		"compoundPace": []any{map[string]any{"paceDeltaSeconds": F64(1), "confidence": map[string]any{"rangeUpper": F64(2)}}},
		"projection": map[string]any{"fuelConsumption": map[string]any{"presence": "valid", "meanPerLap": F64(2), "rangeUpper": F64(3),
			"byClimateBucket": map[string]any{"wet": F64(4)}}},
	}}
	changed := envelope(&input, true)
	for name, c := range map[string]struct {
		got  any
		want float64
	}{
		"ritmo del compuesto": {get(arr(changed.Extra["compoundPace"])[0], "paceDeltaSeconds"), 2},
		"consumo medio":       {get(changed.Extra, "projection", "fuelConsumption", "meanPerLap"), 3},
		"consumo por clima":   {get(changed.Extra, "projection", "fuelConsumption", "byClimateBucket", "wet"), 6},
	} {
		if f64Or(c.got) != c.want {
			t.Error(name, c.got)
		}
	}
}

func TestCombinedCurveTailShrinksWithTheSample(t *testing.T) {
	value := oracleInput(t, "solver-projection.json", "projection-curve-tail")
	const confidence = "projection/combinedStintPaceCurve/confidence/"
	put(t, value, confidence+"sampleSize", 4)
	put(t, value, confidence+"rangeLower", 0)
	put(t, value, confidence+"rangeUpper", 2)
	input := inputOf(t, value)
	m, err := newModel(&input)
	if err != nil || m.paceTail != 1 {
		t.Fatal(err, m)
	}
}

// lateCancel se cancela entre la búsqueda y la publicación.
type lateCancel struct {
	context.Context
	asked int
}

func (c *lateCancel) Done() <-chan struct{} {
	done := make(chan struct{})
	if c.asked++; c.asked > 2 {
		close(done)
	}
	return done
}

func TestCancelledSearchIsNotPublished(t *testing.T) {
	input := manual(t, 20, false)
	ctx := &lateCancel{Context: context.Background()}
	if _, err := SolveV2Cancellable(ctx, &input); err != errCancelled {
		t.Fatal(err, ctx.asked)
	}
}

func TestWeatherScenariosNeedProvenPlans(t *testing.T) {
	c := cases(t, "solver-scenarios.json")[0]
	var set WeatherScenarioSet
	if err := decodeStrict(get(c, "set"), &set); err != nil {
		t.Fatal(err)
	}
	input := inputOf(t, get(c, "input"))
	input.Budget.MaxCandidates = 1
	if _, err := SolveWeatherScenarios(&input, &set); err == nil || !strings.Contains(err.Error(), "weather scenario optimum not proven") {
		t.Error(err)
	}
	// Un umbral de mojado que cae bajo el de húmedo no se prueba.
	got, err := sensitivity(&input, &WeatherScenarioSet{}, RainThresholds{58, 60}, &DecisionVector{}, nil)
	if err != nil || len(got) != 1 || got[0].DeltaPercentPoints != 5 {
		t.Error(got, err)
	}
}

// El tope de historias salta en la 4.096; con un tramo cada una, antes que el
// tope de decisiones.
func TestRetainedStatesStopAtTheirOwnCap(t *testing.T) {
	input := fuji(t, 40, true, 100_000_000)
	input.Extra = map[string]any{"baseLapClimateBucket": "dry"}
	input.Discretization = Discretization{1, 1}
	input.FuelCapacityLiters, input.VECapacityPercent = ManualScalar(100), ManualScalar(100)
	input.FuelPerLapLiters, input.VEPerLapPercent = ManualScalar(3), ManualScalar(3)
	input.Budget = Budget{P95Millis: 20_000, MaxCandidates: 100_000_000, MaxIterations: 1_000_000_000}
	o, err := SolveV2(&input)
	if err != nil || reasonOf(o) != "frontier_memory_budget_exhausted" || o.Certificate.ExploredWorkItems != 4_097 {
		t.Fatal(err, reasonOf(o), o.Certificate.ExploredWorkItems)
	}
}

// Fijar «cambiar ruedas» obliga a montar otro juego, aunque conservar salga mejor.
func TestFixedTyreChangeMountsAnotherSet(t *testing.T) {
	for _, c := range cases(t, "solver-tyres.json") {
		input := inputOf(t, get(c, "input"))
		out, err := SolveV2Fixed(context.Background(), &input, []FixedStop{{ChangeTyres: boolp(true)}})
		if err == nil && out.Result.Feasible && !out.Result.PitStops[0].ChangeTyres {
			t.Error(str(get(c, "name")), out.Result.PitStops)
		}
	}
}

// Los atajos también miran la cancelación.
func TestShortcutsStopWhenCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	input := twelveLaps(t)
	res, err := scalarResources(&input)
	if err != nil {
		t.Fatal(err)
	}
	input.DegradationPerLapSeconds, input.PitCost.TyreSeconds = ManualScalar(0), ManualScalar(0)
	if _, ok, err := singleFuelDecision(context.Background().Done(), &input, &res, -1); !ok || err != nil {
		t.Fatal("la entrada no usa el atajo", err)
	}
	if _, _, err := singleFuelDecision(ctx.Done(), &input, &res, -1); err != errCancelled {
		t.Error("una sola decisión:", err)
	}
	m, err := newModel(&input)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := trimLastPit(ctx.Done(), m, DecisionVector{}, limit{millis: -1}); err != errCancelled {
		t.Error("recorte de la última parada:", err)
	}
}

// El replay no engorda el paso: 200 niveles caben y 201 no.
func TestServiceGridStopsAt200Levels(t *testing.T) {
	for capacity, want := range map[float64]bool{100: true, 100.5: false} {
		if _, err := newResource(capacity, 1, 0.5, nil, 10); (err == nil) != want {
			t.Error(capacity, err)
		}
	}
}
