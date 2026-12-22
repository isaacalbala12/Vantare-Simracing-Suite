package studio

// Port de studio_frequency_tests.rs y de las pruebas de studio/frequency.rs.

import (
	"slices"
	"strconv"
	"strings"
	"testing"
)

func seeded(t testing.TB, performance string) (*Module, string, string) {
	t.Helper()
	content := strings.Replace(fixtureBytes, "{", `{"performance":`+performance+`,`, 1)
	m, path := studioAt(t, content)
	return m, path, content
}

func overrideOf(v View) string {
	if hz := v.Instances[0].Frequency.OverrideHz; hz != nil {
		return strconv.Itoa(int(*hz))
	}
	return ""
}

func TestChangingOneRatePreservesTheOthersAndUndoBytes(t *testing.T) {
	m, path, source := seeded(t, `{"widgets":{"z":40,"widget-1":0,"a":5},"level":"minimum"}`)
	before := m.view(pro)
	if overrideOf(before) != "0" || before.Instances[0].Frequency.AppliedHz != 0 {
		t.Fatal(before.Instances[0].Frequency)
	}
	edited := apply(t, m, frequencyEdit(t, "60"), before.Revision, pro)
	same(t, layout(t, path)["performance"], `{"level":"minimum","widgets":{"z":40,"widget-1":60,"a":5}}`)
	if overrideOf(edited) != "60" || edited.Instances[0].Frequency.AppliedHz != 60 {
		t.Fatal(edited.Instances[0].Frequency)
	}
	apply(t, m, undo, edited.Revision, pro)
	unchanged(t, path, source)
	removed := apply(t, m, frequencyEdit(t, "null"), m.view(pro).Revision, pro)
	if overrideOf(removed) != "" || removed.Instances[0].Frequency.AppliedHz != 5 {
		t.Fatal(removed.Instances[0].Frequency)
	}
	same(t, layout(t, path)["performance"], `{"level":"minimum","widgets":{"z":40,"a":5}}`)
}

func TestRemovingAnAbsentOverrideDoesNotSeedAnything(t *testing.T) {
	m, path := fixture(t)
	before := m.view(pro)
	same(t, apply(t, m, frequencyEdit(t, "null"), before.Revision, pro), marshal(t, before))
	if len(m.undo) != 0 {
		t.Fatal("historial")
	}
	unchanged(t, path, fixtureBytes)
}

func TestFlagsNeverAcceptOverridesAndKeepTheLegacyValue(t *testing.T) {
	m, path := fixture(t)
	document := layout(t, path)
	object0(t, at(document, "instances", 0))["settings"] = map[string]any{"kind": "racing-flags"}
	document["performance"] = map[string]any{"widgets": map[string]any{"widget-1": 40}}
	bytes := replace(t, path, document)
	before := m.view(pro)
	if overrideOf(before) != "40" || before.Instances[0].Frequency.AppliedHz != 0 {
		t.Fatal(before.Instances[0].Frequency)
	}
	for _, hz := range []string{"null", "1", "60"} {
		refused(t, m, frequencyEdit(t, hz), before.Revision, pro, "denied")
		unchanged(t, path, bytes)
	}
}

func TestAFullOverrideMapUpdatesButNeverAddsA257th(t *testing.T) {
	for _, existing := range []bool{false, true} {
		m, path := fixture(t)
		document := layout(t, path)
		widgets := map[string]any{}
		for n := range 256 {
			if existing && n == 255 {
				widgets["widget-1"] = 0
				break
			}
			widgets["other-"+strconv.Itoa(n)] = 40
		}
		document["performance"] = map[string]any{"level": "economy", "widgets": widgets}
		bytes := replace(t, path, document)
		before := m.view(pro)
		if before.State != Ready {
			t.Fatal(before.State)
		}
		if !existing {
			refused(t, m, frequencyEdit(t, "20"), before.Revision, pro, "denied")
			unchanged(t, path, bytes)
			continue
		}
		view := apply(t, m, frequencyEdit(t, "20"), before.Revision, pro)
		count := func() int { return len(object0(t, at(layout(t, path), "performance", "widgets"))) }
		if view.Instances[0].Frequency.AppliedHz != 20 || count() != 256 {
			t.Fatal(count())
		}
		removed := apply(t, m, frequencyEdit(t, "null"), view.Revision, pro)
		if overrideOf(removed) != "" || removed.Instances[0].Frequency.AppliedHz != 10 || count() != 255 {
			t.Fatal(removed.Instances[0].Frequency, count())
		}
	}
}

func TestOrderedObjectsRejectDuplicatesAndTheirLimit(t *testing.T) {
	var members []string
	for n := range maxOverrides {
		members = append(members, `"id-`+strconv.Itoa(n)+`":20`)
	}
	accepted := "{" + strings.Join(members, ",") + "}"
	read, err := parseOrdered([]byte(accepted))
	if err != nil || len(read) != maxOverrides {
		t.Fatal(len(read), err)
	}
	if again, err := read.encode(); err != nil || string(again) != accepted {
		t.Fatal(string(again))
	}
	for _, extra := range []string{`"id-256":20`, `"id-0":20`} {
		if _, err := parseOrdered([]byte("{" + strings.Join(members, ",") + "," + extra + "}")); err == nil {
			t.Fatal(extra)
		}
	}
	if _, err := parseOrdered([]byte(`{"a":1,"a":2}`)); err == nil {
		t.Fatal("repetida")
	}
}

func TestUndoCannotChangeALockedRateAfterThePlanIsLost(t *testing.T) {
	m, path := fixture(t)
	document := layout(t, path)
	object0(t, at(document, "instances", 0))["settings"] = map[string]any{"kind": "radar"}
	replace(t, path, document)
	after := apply(t, m, frequencyEdit(t, "20"), m.view(pro).Revision, pro)
	bytes := contents(t, path)
	refused(t, m, undo, after.Revision, free, "denied")
	unchanged(t, path, bytes)
	if len(m.undo) != 1 {
		t.Fatal(len(m.undo))
	}
	apply(t, m, undo, after.Revision, pro)
	if _, ok := layout(t, path)["performance"]; ok {
		t.Fatal("sigue")
	}
}

func TestConflictingOrAmbiguousPerformanceNeverWrites(t *testing.T) {
	m, path := fixture(t)
	old := m.view(pro)
	changed := fixtureBytes + " "
	write(t, path, []byte(changed))
	for range 2 {
		refused(t, m, frequencyEdit(t, "20"), old.Revision, pro, "studioConflict")
		unchanged(t, path, changed)
	}
	for _, performance := range []string{
		`{"widgets":{"widget-1":20,"widget-1":40}}`, `{"level":"future"}`, `{"widgets":{"widget-1":17}}`,
		`{"widgets":{"widget-1":null}}`, `{"future":1}`,
	} {
		m, path, content := seeded(t, performance)
		refused(t, m, frequencyEdit(t, "20"), hash(content), pro, "protected")
		unchanged(t, path, content)
	}
}

func TestSelectingARatePreservesMapOrderAndTheEncodedLevel(t *testing.T) {
	m, path, _ := seeded(t, `{"widgets":{"z":40,"widget-1":10,"a":5},"level":"\u0062alanced"}`)
	apply(t, m, frequencyEdit(t, "20"), m.view(pro).Revision, pro)
	after := contents(t, path)
	for _, want := range []string{`"widgets":{"z":40,"widget-1":20,"a":5}`, `"level":"\u0062alanced"`} {
		if !strings.Contains(after, want) {
			t.Fatal(after)
		}
	}
}

func TestFrequencyUsesTheIDByteLimitAndCurrentAccess(t *testing.T) {
	for _, c := range []struct {
		id      string
		allowed bool
	}{{strings.Repeat("é", 64), true}, {strings.Repeat("é", 65), false}} {
		m, path := fixture(t)
		document := layout(t, path)
		object0(t, at(document, "instances", 0))["id"] = c.id
		bytes := replace(t, path, document)
		before := m.view(pro)
		edit := instance(t, c.id, `{"field":"frequency","value":20}`)
		refused(t, m, edit, before.Revision, nil, "denied")
		unchanged(t, path, bytes)
		if c.allowed {
			apply(t, m, edit, before.Revision, pro)
		} else {
			refused(t, m, edit, before.Revision, pro, "denied")
			unchanged(t, path, bytes)
		}
	}
}

func TestEveryFrequencyChoiceWritesItAndRepeatingIsANoop(t *testing.T) {
	m, path := fixture(t)
	for _, hz := range frequencyChoices {
		text := strconv.Itoa(int(hz))
		chosen := apply(t, m, frequencyEdit(t, text), m.view(pro).Revision, pro)
		if overrideOf(chosen) != text || chosen.Instances[0].Frequency.AppliedHz != hz ||
			at(layout(t, path), "performance", "widgets", "widget-1") != float64(hz) {
			t.Fatal(hz, chosen.Instances[0].Frequency)
		}
		bytes, history := contents(t, path), len(m.undo)
		same(t, apply(t, m, frequencyEdit(t, text), chosen.Revision, pro), marshal(t, chosen))
		if len(m.undo) != history {
			t.Fatal("historial")
		}
		unchanged(t, path, bytes)
	}
}

func TestFrequencyDoesNotNeedTheSettingsToFitAFrame(t *testing.T) {
	m, path := fixture(t)
	var instances []string
	for n := range InstanceLimit {
		instances = append(instances, `{"id":"widget-`+strconv.Itoa(n+1)+
			`","x":0,"y":0,"settings":{"kind":"standings","columns":[{"id":"`+strings.Repeat("x", 3800)+`","metricId":"driverName"}]}}`)
	}
	source := `{"instances":[` + strings.Join(instances, ",") + `],"version":1}`
	if len(source) >= layoutLimit {
		t.Fatal(len(source))
	}
	write(t, path, []byte(source))
	o, err := m.open()
	if err != nil || m.fitsFrame(o, pro) {
		t.Fatal("cabe", err)
	}
	before := m.view(pro)
	if before.State != Protected {
		t.Fatal(before.State)
	}
	after := apply(t, m, frequencyEdit(t, "20"), before.Revision, pro)
	if after.State != Protected || after.Revision == before.Revision || len(m.undo) != 1 {
		t.Fatal(after.State)
	}
	saved := layout(t, path)
	if at(saved, "performance", "widgets", "widget-1") != 20.0 {
		t.Fatal("frecuencia")
	}
	same(t, saved["instances"], marshal(t, at(tree(t, source), "instances")))
}

func TestHistoryRestoresAnOrphanOverride(t *testing.T) {
	m, path := fixture(t)
	document := layout(t, path)
	document["performance"] = map[string]any{"widgets": map[string]any{"orphan": 20}}
	current := replace(t, path, document)
	before := m.view(pro)
	document["performance"] = map[string]any{"widgets": map[string]any{"orphan": 40}}
	historical := marshal(t, document)
	m.undo = append(m.undo, []byte(historical))
	undone := apply(t, m, undo, before.Revision, pro)
	unchanged(t, path, historical)
	same(t, undone.Instances[0].Frequency, marshal(t, before.Instances[0].Frequency))
	apply(t, m, redo, undone.Revision, pro)
	unchanged(t, path, current)
}

func TestInheritedCadencesMatchTheFrozenPolicy(t *testing.T) {
	for index, level := range levels {
		for _, kind := range AllKinds {
			want := []uint16{0, 60, 40, 30, 20}[index]
			switch kind {
			case RacingFlags:
				want = 0
			case Standings, Relative, MulticlassRelative, BroadcastTower:
				want = []uint16{30, 20, 15, 10, 5}[index]
			}
			inherited := frequencyView(kind, level, nil)
			if inherited.AppliedHz != want || inherited.OverrideHz != nil {
				t.Fatal(kind, level, inherited)
			}
			for _, hz := range storedHz {
				view := frequencyView(kind, level, &hz)
				switch {
				case *view.OverrideHz != hz:
					t.Fatal("override")
				case kind == RacingFlags && (view.AppliedHz != 0 || view.Source != "snapshot"):
					t.Fatal(kind, view)
				case kind != RacingFlags && (view.AppliedHz != hz || view.Source != "override" || inherited.Source != "level"):
					t.Fatal(kind, view)
				}
			}
		}
	}
	if !slices.Equal(frequencyChoices, []uint16{1, 4, 5, 10, 15, 20, 30, 60}) {
		t.Fatal(frequencyChoices)
	}
}
