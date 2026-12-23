package strategy

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"vantare/core/internal/jsonx"
)

const testdata = "../../../native/strategy/testdata"

func readJSON(t testing.TB, name string) any {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(testdata, name))
	if err != nil {
		t.Fatal(err)
	}
	v, err := ParseValue(data)
	if err != nil {
		t.Fatal(name, err)
	}
	return v
}

func cases(t testing.TB, name string) []any { return arr(readJSON(t, "oracle/"+name)) }

func inputOf(t testing.TB, v any) Input {
	t.Helper()
	input, err := InputFromValue(v)
	if err != nil {
		t.Fatal(err)
	}
	return input
}

func decisionOfValue(t testing.TB, v any) DecisionVector {
	t.Helper()
	var d DecisionVector
	if err := decodeStrict(normalize(semanticDecision(v)), &d); err != nil {
		t.Fatal(err)
	}
	return d
}

// diff compara con la tolerancia de las pruebas de Rust (1e-10 relativa): los
// campos de want tienen que estar en got.
func diff(t testing.TB, got, want any, path string) {
	t.Helper()
	switch w := want.(type) {
	case map[string]any:
		for _, k := range sortedKeys(w) {
			diff(t, get(got, k), w[k], path+"/"+k)
		}
	case []any:
		g, ok := got.([]any)
		if !ok || len(g) != len(w) {
			t.Errorf("%s: %v != %v", path, got, want)
			return
		}
		for i := range w {
			diff(t, g[i], w[i], path)
		}
	default:
		if wf, ok := asF64(want); ok {
			gf, ok := asF64(got)
			if !ok || math.Abs(gf-wf) > max(math.Abs(gf), math.Abs(wf), 1)*1e-10 {
				t.Errorf("%s: %v != %v", path, got, want)
			}
		} else if got != want {
			t.Errorf("%s: %v != %v", path, got, want)
		}
	}
}

func semanticDecision(v any) any {
	out, ok := deepCopy(v).(map[string]any)
	if !ok {
		return v
	}
	for _, key := range []string{"pitStops", "stints"} {
		if out[key] == nil {
			out[key] = []any{}
		}
	}
	return out
}

func orEmpty(v any) any {
	if v == nil {
		return []any{}
	}
	return v
}

// solveWithoutDeadline es solve_v2_without_deadline.
func solveWithoutDeadline(input *Input) (SolverOutcome, error) {
	return solveInternal(context.Background(), input, nil, true, -1)
}

func replayCase(t *testing.T, input *Input, decision *DecisionVector, c any) (ReplayResult, error) {
	if initial := arr(get(c, "initial")); initial != nil {
		return ReplayDecisionV2WithResources(input, decision, f64Or(initial[0]), f64Or(initial[1]))
	}
	return ReplayDecisionV2(input, decision)
}

func deviations(t *testing.T) map[string]any {
	out := map[string]any{}
	for _, d := range arr(get(readJSON(t, "oracle-deviations/2691-tyre-wear.json"), "cases")) {
		out[str(get(d, "name"))] = d
	}
	return out
}

func parityCase(t *testing.T, c any, deviated map[string]any) {
	name := str(get(c, "name"))
	input := inputOf(t, get(c, "input"))
	failing := isString(get(c, "error"))
	if isObject(get(c, "decision")) {
		var decision DecisionVector
		if err := decodeStrict(get(c, "decision"), &decision); err != nil {
			t.Fatal(err)
		}
		actual, err := replayCase(t, &input, &decision, c)
		if failing {
			if err == nil {
				t.Error("expected error")
			}
			return
		}
		if err != nil {
			t.Fatal(err)
		}
		a, e := tree(actual), get(c, "replay")
		diff(t, get(a, "feasible"), get(e, "feasible"), name+"/feasible")
		diff(t, get(a, "evaluation"), get(e, "evaluation"), name)
		diff(t, get(a, "stints"), orEmpty(get(e, "stints")), name)
		if get(e, "feasible") == true {
			diff(t, get(a, "reserve"), get(e, "reserve"), name)
			diff(t, get(a, "finalLapStartSeconds"), get(e, "finalLapStartSeconds"), name)
			diff(t, semanticDecision(get(a, "decision")), semanticDecision(get(e, "decision")), name)
		} else {
			diff(t, get(item(get(a, "reasons"), 0), "code"), get(item(get(e, "reasons"), 0), "code"), name)
		}
		return
	}
	a, err := solveWithoutDeadline(&input)
	if failing {
		if err == nil {
			t.Error("expected error")
		}
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	if a.Certificate.Status == NotProven {
		p := a.Certificate.Proof
		if a.Certificate.Reason == nil || *a.Certificate.Reason != "automatic_initial_load_optimality_not_proven" ||
			p == nil || !p.SearchCompleted || p.LowerBoundSeconds != nil {
			t.Fatalf("exhausted: %v", a.Certificate)
		}
	}
	e := get(c, "result")
	if d, ok := deviated[name]; ok {
		diff(t, get(c, "result", "expected"), get(d, "go", "expected"), name)
		e = get(d, "result")
	}
	got := tree(a.Result)
	diff(t, a.Result.Feasible, get(e, "feasible"), name+"/feasible")
	if !a.Result.Feasible {
		return
	}
	for _, key := range []string{"expected", "reserve", "worstCase"} {
		diff(t, get(got, key), get(e, key), name+"/"+key)
	}
	if variants := arr(get(e, "variants")); variants != nil {
		semantic := func(v any) any {
			out := arr(deepCopy(v))
			for _, one := range out {
				object(one)["decision"] = semanticDecision(get(one, "decision"))
			}
			return out
		}
		diff(t, semantic(orEmpty(get(got, "variants"))), semantic(any(variants)), name+"/variants")
	}
	if resolved := get(e, "resolvedInputs"); resolved != nil {
		diff(t, get(got, "resolvedInputs"), resolved, name+"/resolvedInputs")
	}
	diff(t, semanticDecision(get(got, "best")), semanticDecision(get(e, "best")), name+"/best")
}

func TestGoOracleParity(t *testing.T) {
	deviated := deviations(t)
	for _, file := range []string{"resources", "tyres", "drivers", "weather", "projection", "extended", "optimality", "boundaries"} {
		list := cases(t, "solver-"+file+".json")
		if len(list) == 0 {
			t.Fatal(file, "vacío")
		}
		t.Run(file, func(t *testing.T) {
			t.Parallel()
			for _, c := range list {
				t.Run(str(get(c, "name")), func(t *testing.T) {
					// Las desviaciones son solo de solver-tyres.
					if file != "tyres" {
						parityCase(t, c, nil)
					} else {
						parityCase(t, c, deviated)
					}
				})
			}
		})
	}
}

// Las cuatro desviaciones #2691: el plan de Go vale ahora lo anotado y lo
// esperado queda entre los dos.
func TestTyreWearDeviations(t *testing.T) {
	deviated := deviations(t)
	want := []string{"tyres-parallel-life0-sets1", "tyres-parallel-life0-sets2", "tyres-sequential-life0-sets1", "tyres-sequential-life0-sets2"}
	if got := sortedKeys(deviated); !slices.Equal(got, want) {
		t.Fatal(got)
	}
	oracle := cases(t, "solver-tyres.json")
	for _, name := range want {
		d := deviated[name]
		i := slices.IndexFunc(oracle, func(c any) bool { return str(get(c, "name")) == name })
		c := oracle[i]
		result := get(c, "result")
		diff(t, get(result, "expected"), get(d, "go", "expected"), name)
		input := inputOf(t, get(c, "input"))
		plan := decisionOfValue(t, get(result, "best"))
		replayed, err := ReplayDecisionV2(&input, &plan)
		if err != nil || !replayed.Feasible {
			t.Fatal(name, err)
		}
		diff(t, tree(replayed.Evaluation), get(d, "goPlanNow", "expected"), name)
		now := f64Or(get(d, "result", "expected", "totalSeconds"))
		if !(f64Or(get(result, "expected", "totalSeconds")) < now && now < float64(replayed.Evaluation.TotalSeconds)) {
			t.Error(name, now)
		}
	}
}

func TestScenarioParity(t *testing.T) {
	for _, c := range cases(t, "solver-scenarios.json") {
		name := str(get(c, "name"))
		input := inputOf(t, get(c, "input"))
		var set WeatherScenarioSet
		if err := decodeStrict(get(c, "set"), &set); err != nil {
			t.Fatal(err)
		}
		actual, err := SolveWeatherScenarios(&input, &set)
		if err != nil {
			t.Fatal(name, err)
		}
		a, e := tree(actual), get(c, "scenarios")
		semantic := func(v any) any {
			out := object(deepCopy(v))
			out["decision"] = semanticDecision(out["decision"])
			return out
		}
		diff(t, semantic(get(a, "robust")), semantic(get(e, "robust")), name)
		diff(t, get(a, "thresholdSensitivity"), get(e, "thresholdSensitivity"), name)
		plans := arr(get(e, "plans"))
		if len(arr(get(a, "plans"))) != len(plans) {
			t.Fatal(name, "plans")
		}
		for i, plan := range plans {
			got := item(get(a, "plans"), i)
			diff(t, get(got, "timeline"), get(plan, "timeline"), name)
			diff(t, get(got, "result", "result", "expected"), get(plan, "result", "expected"), name)
		}
	}
}

// El corpus escalar de Go: búsqueda sin plazo, sin certificado.
func TestScalarOracle(t *testing.T) {
	list := cases(t, "solver.json")
	current := arr(get(readJSON(t, "oracle/solver-v2-results.json"), "cases"))
	if len(list) < 36 || len(current) != len(list) {
		t.Fatal(len(list), len(current))
	}
	for i, c := range list {
		name := str(get(c, "name"))
		input := inputOf(t, get(c, "input"))
		outcome, err := solveWithoutDeadline(&input)
		// Rust compara con el atajo de prueba, que no publica planes parciales.
		if err == nil && outcome.Certificate.Status == NotProven {
			err = context.DeadlineExceeded
		}
		if has(c, "error") {
			if err == nil {
				t.Error(name, "expected error")
			}
		} else if err != nil {
			t.Error(name, err)
		} else {
			diff(t, tree(outcome.Result), get(c, "parity"), name)
		}
		g := current[i]
		if str(get(g, "name")) != name {
			t.Fatal("case order", name)
		}
		if isString(get(g, "error")) {
			if err == nil {
				t.Error(name, "expected Go error")
			}
			continue
		}
		got := tree(outcome.Result)
		diff(t, outcome.Result.Feasible, get(g, "feasible"), name+"/feasible")
		diff(t, get(got, "stints"), orEmpty(get(g, "stints")), name+"/stints")
		diff(t, get(got, "pitStops"), orEmpty(get(g, "pitStops")), name+"/pitStops")
		diff(t, get(got, "expected", "totalSeconds"), get(g, "totalSeconds"), name+"/total")
	}
}

func TestDocumentOracle(t *testing.T) {
	rules := get(readJSON(t, "oracle/document-rules.json"), "cases")
	for _, c := range slices.Concat(cases(t, "documents.json"), arr(rules)) {
		data, err := jsonx.Marshal(get(c, "input"))
		if err != nil {
			t.Fatal(err)
		}
		doc, err := ParseDocument(data)
		if (err == nil) != (get(c, "valid") == true) {
			t.Error(str(get(c, "name")), err)
		}
		if err == nil && (string(doc.Bytes()) != string(data) || doc.SchemaVersion() != str(get(c, "input", "schemaVersion"))) {
			t.Error(str(get(c, "name")), "bytes o versión")
		}
	}
}

func TestRepositoryOracle(t *testing.T) {
	for _, name := range []string{"repository-v1-go.json", "repository-v2-go.golden.json"} {
		data, err := os.ReadFile(filepath.Join(testdata, "oracle", name))
		if err != nil {
			t.Fatal(err)
		}
		root := t.TempDir()
		if err := os.WriteFile(filepath.Join(root, repositoryFile), data, 0o600); err != nil {
			t.Fatal(err)
		}
		draft, err := ImportLastDraft(root)
		if err != nil {
			t.Fatal(name, err)
		}
		v, err := ParseValue(draft)
		if err != nil || str(get(v, "draftId")) != "fixture-draft" {
			t.Fatal(name, err, v)
		}
	}
}
