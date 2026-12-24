package strategy

// Ediciones que conservan bytes, formulario manual, repositorio y rechazos.

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"vantare/core/internal/jsonx"
)

func marshal(t testing.TB, v any) []byte {
	t.Helper()
	data, err := jsonx.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func emptyDocument(t testing.TB) Document {
	doc, err := EmptyDocument("2026-09-30T00:00:00Z")
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

func parseDocument(t testing.TB, data string) Document {
	t.Helper()
	doc, err := ParseDocument([]byte(data))
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

func TestEditsLeaveOtherBytesIntact(t *testing.T) {
	doc := emptyDocument(t)
	if err := doc.AppendEvent(NewEvent("event", "Original", 60, 90, 30)); err != nil {
		t.Fatal(err)
	}
	text := strings.Replace(string(doc.Bytes()), `"schemaVersion":`, `"opaque": {"decimal": 9007199254740993.0001}, "schemaVersion":`, 1)
	doc = parseDocument(t, text)
	if err := doc.EditSourced("/events/0/name", "Edited"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(doc.Bytes()), `{"decimal": 9007199254740993.0001}`) {
		t.Error("campo opaco")
	}
	if v, _ := doc.Pointer("/events/0/name/evidence/provenance/kind"); v != "manual" {
		t.Error(v)
	}
	before := bytes.Clone(doc.Bytes())
	copied := doc
	for _, err := range []error{
		doc.EditSourced("/events/0/durationMin", 0),
		doc.Set("/events/0/ausente", 1),
		doc.Set("sin-barra", 1),
		doc.Remove("/events/0/id"),
		doc.Remove("/events/0/ausente"),
		doc.Put("/ausente/campo", 1),
		doc.AppendEvent(NewEvent("event", "Repetido", 60, 90, 30)),
	} {
		if err == nil {
			t.Error("aceptado")
		}
	}
	if !bytes.Equal(doc.Bytes(), before) || !bytes.Equal(copied.Bytes(), before) {
		t.Error("un rechazo cambió el documento")
	}
	// Un float64 del llamante no se escribe como entero.
	if err := doc.Set("/events/0/tankLiters/value", 80.0); err != nil || !strings.Contains(string(doc.Bytes()), `"value":80.0}`) {
		t.Error(err)
	}
}

func planDocument(t testing.TB, schema, accepted string) string {
	event := string(marshal(t, NewEvent("event", "Original", 60, 90, 30)))
	event = strings.Replace(event, `"strategies":[{`, `"strategies":[{"acceptedPlan":`+accepted+`,`, 1)
	return `{"contractVersion":"strategy.v2", "schemaVersion":"` + schema + `","generatedAt":"2026-11-19T00:00:00Z","events":[` + event + `],"opaque": {"decimal": 1.2300}}`
}

func TestSchemaVersions(t *testing.T) {
	plain := planDocument(t, "2.2.0", `{"acceptedAt":"2026-11-19T18:42:00Z"}`)
	if doc := parseDocument(t, plain); doc.SchemaVersion() != SchemaVersionV2Plan || string(doc.Bytes()) != plain {
		t.Error("2.2.0")
	}
	var rules any
	for _, c := range arr(get(readJSON(t, "oracle/document-rules.json"), "cases")) {
		if str(get(c, "name")) == "rules_v2_1" {
			rules = get(c, "input")
		}
	}
	for schema, valid := range map[string]bool{"2.0.0": false, "2.1.0": true, "2.2.0": true, "2.3.0": false} {
		input := object(deepCopy(rules))
		input["schemaVersion"] = schema
		if _, err := ParseDocument(marshal(t, input)); (err == nil) != valid {
			t.Error(schema, err)
		}
	}
	if _, err := ParseDocument([]byte(planDocument(t, "2.3.0", "null"))); err == nil {
		t.Error("esquema futuro aceptado")
	}
	for name, data := range map[string][]byte{
		"tamaño": bytes.Repeat([]byte(" "), MaxBytes+1), "utf-8": []byte("\"\xff\""), "cola": []byte("{} {}"),
		"profundidad": []byte(strings.Repeat("[", 200) + strings.Repeat("]", 200)), "número": []byte("1e400"),
	} {
		if _, err := ParseDocument(data); err == nil {
			t.Error(name)
		}
	}
}

// remove deja exactamente los demás bytes.
func TestRemoveLeavesTheOtherBytes(t *testing.T) {
	const before = "{\"contractVersion\":\"strategy.v2\", \"schemaVersion\":\"2.2.0\",\r\n" +
		" \"generatedAt\":\"2026-11-19T00:00:00Z\", \"events\":[],\r\n" +
		" \"x\": { \"a\": 1.2300, \"acceptedPlan\" : {\"n\":1.50,\"k\":[1,2]} , \"b\":\"z\" },\r\n" +
		" \"first\":{\"acceptedPlan\":{\"n\":1}, \"keep\":1},\r\n" +
		" \"last\":{\"keep\":1,\"acceptedPlan\":{\"n\":2}},\r\n" +
		" \"only\":{ \"acceptedPlan\":{\"n\":3} },\r\n" +
		" \"twice\":{\"acceptedPlan\":{\"a\":1},\"acceptedPlan\":{\"a\":2}},\r\n" +
		" \"list\":[1, 2 ,3]}\r\n"
	for _, c := range [][3]string{
		{"/x/acceptedPlan", `"acceptedPlan" : {"n":1.50,"k":[1,2]} , `, ""},
		{"/first/acceptedPlan", `"acceptedPlan":{"n":1}, `, ""},
		{"/last/acceptedPlan", `,"acceptedPlan":{"n":2}}`, "}"},
		{"/only/acceptedPlan", `"acceptedPlan":{"n":3}`, ""},
		{"/twice/acceptedPlan", `{"acceptedPlan":{"a":1},"acceptedPlan":{"a":2}}`, "{}"},
		{"/list/1", "2 ,", ""},
	} {
		doc := parseDocument(t, before)
		if err := doc.Remove(c[0]); err != nil {
			t.Fatal(c[0], err)
		}
		if want := strings.Replace(before, c[1], c[2], 1); string(doc.Bytes()) != want {
			t.Errorf("%s: %q", c[0], doc.Bytes())
		}
	}
}

func form() ManualEvent {
	return ManualEvent{
		Name: "Manual race", DurationMinutes: "120", FuelCapacityLiters: "90", PitTransitSeconds: "30", Track: "Imola",
		Class: "GT3", VariantName: "Base", VariantMode: "dry", RaceLaps: "10", BasePaceSeconds: "100", FuelPerLapLiters: "2",
		VECapacityPercent: "100", VEPerLapPercent: "3", TyreLifeLaps: "20", DegradationSeconds: "0", RefuelRate: "2",
		VERate: "5", TyreServiceSeconds: "15", FormationSeconds: "0", FuelStep: "1", VEStep: "1", ReserveLaps: "0",
		ServiceMode: "parallel",
	}
}

func formDocument(t testing.TB, f ManualEvent) Document {
	doc := emptyDocument(t)
	if _, err := f.Append(&doc); err != nil {
		t.Fatal(err)
	}
	return doc
}

func TestFailedConfirmationIsAtomic(t *testing.T) {
	f := form()
	doc := formDocument(t, f)
	before := bytes.Clone(doc.Bytes())
	f.Name, f.DurationMinutes = "Pending name", "1e"
	if err := f.Confirm(&doc, 0, 0); err == nil || err.Error() != "Duración entera requerida" {
		t.Error(err)
	}
	if _, err := f.Append(&doc); err == nil {
		t.Error("append")
	}
	f.DurationMinutes, f.RaceLaps = "120", "1e"
	if _, err := f.Prepare(&doc, 0, 0); err == nil || err.Error() != "Vueltas enteras requeridas" {
		t.Error(err)
	}
	if !bytes.Equal(doc.Bytes(), before) || f.RaceLaps != "1e" || f.DurationMinutes != "120" {
		t.Error("cambió")
	}
	for _, c := range []struct {
		change func(*ManualEvent)
		want   string
	}{
		{func(f *ManualEvent) { f.Name = " " }, "Nombre del evento requerido"},
		{func(f *ManualEvent) { f.FuelCapacityLiters = "" }, "Entrada numérica explícita requerida"},
		{func(f *ManualEvent) { f.PitTransitSeconds = "inf" }, "Número no finito"},
		{func(f *ManualEvent) { f.StartAt = "mañana" }, "Salida requerida en RFC 3339 con zona horaria"},
	} {
		f := form()
		c.change(&f)
		doc := formDocument(t, form())
		if _, err := f.Append(&doc); err == nil || err.Error() != c.want {
			t.Error(c.want, err)
		}
	}
}

func TestReadingAndConfirmingKeepsBytesAndInputs(t *testing.T) {
	for _, schema := range []string{"2.0.0", "2.1.0"} {
		f := form()
		f.StartAt, f.Team, f.DriverName = "2026-10-01T10:00:00+02:00", "Equipo", "Ana"
		doc := formDocument(t, f)
		if err := doc.Put("/schemaVersion", schema); err != nil {
			t.Fatal(err)
		}
		doc = parseDocument(t, strings.Replace(string(doc.Bytes()), `"events":`, `"future" : {"ratio":1.2300},"events":`, 1))
		input, err := f.Prepare(&doc, 0, 0)
		if err != nil {
			t.Fatal(err)
		}
		read := ReadManualEvent(&doc, 0, 0)
		if read.Name != f.Name || read.Track != f.Track || read.RaceLaps != f.RaceLaps || read.StartAt != f.StartAt || read.DriverName != f.DriverName {
			t.Fatal(read)
		}
		again, err := read.ToInput()
		if err != nil || !reflect.DeepEqual(again.Value(), input.Value()) {
			t.Fatal(err, again.Value(), input.Value())
		}
		before := bytes.Clone(doc.Bytes())
		if err := read.Confirm(&doc, 0, 0); err != nil || !bytes.Equal(before, doc.Bytes()) {
			t.Fatal("confirmar sin cambios", err)
		}
		read.Name, read.StartAt = "Renamed", ""
		if err := read.Confirm(&doc, 0, 0); err != nil {
			t.Fatal(err)
		}
		restarted := parseDocument(t, string(doc.Bytes()))
		name, _ := restarted.Pointer("/events/0/name/value")
		at, ok := restarted.Pointer("/events/0/startAt/value")
		if restarted.SchemaVersion() != schema || name != "Renamed" || !ok || at != nil ||
			!strings.Contains(string(restarted.Bytes()), `"future" : {"ratio":1.2300}`) {
			t.Fatal(schema, name, at)
		}
	}
}

func TestStoredInputsAreNotOverwrittenBlindly(t *testing.T) {
	stored := form()
	stored.VEStep = "-1"
	input, err := stored.buildInput()
	if err != nil || input.Validate() == nil {
		t.Fatal(err)
	}
	store := func(doc *Document, input Input) {
		t.Helper()
		if err := doc.Put("/events/0/strategies/0/overrides", map[string]any{"nativeScalarInput": input.Value()}); err != nil {
			t.Fatal(err)
		}
	}
	// Un paso negativo guardado no bloquea el formulario que lo corrige.
	doc := formDocument(t, form())
	store(&doc, input)
	corrected := form()
	prepared, err := corrected.Prepare(&doc, 0, 0)
	if err != nil || prepared.Discretization.VEPercent != 1 || ReadManualEvent(&doc, 0, 0).VEStep != "1" {
		t.Fatal(err)
	}
	if _, err := stored.Prepare(&doc, 0, 0); err == nil || stored.InputField() != InputVEStep {
		t.Fatal(stored.InputField())
	}
	// Una versión futura o unas reglas guardadas se conservan.
	good := form()
	future, _ := good.ToInput()
	future.ContractVersion = "strategy.solver.v3"
	rules, _ := good.ToInput()
	one := 1
	rules.EventRules.MinPitStops = &one
	for _, input := range []Input{future, rules} {
		doc := formDocument(t, good)
		store(&doc, input)
		before := bytes.Clone(doc.Bytes())
		if _, err := good.Prepare(&doc, 0, 0); err == nil || !bytes.Equal(before, doc.Bytes()) {
			t.Error("sustituida", err)
		}
	}
}

func TestUnsupportedDimensionsAreKept(t *testing.T) {
	f := form()
	original := formDocument(t, f)
	drivers := arr(deepCopy(get(item(get(original.Value(), "events"), 0), "drivers")))
	second := object(deepCopy(drivers[0]))
	second["id"], second["order"] = "driver-2", 1
	for pointer, value := range map[string]any{
		"/events/0/planningInputs":                           map[string]any{"overrides": map[string]any{"ve_per_lap_percent": manualOverride(3)}},
		"/events/0/drivers":                                  append(drivers, second),
		"/events/0/availability":                             map[string]any{"driver-1": []any{}},
		"/events/0/tyreInventory":                            map[string]any{"byCompound": map[string]any{"dry": 1}},
		"/events/0/strategies/0/tyres":                       map[string]any{"front": "medium"},
		"/events/0/strategies/0/overrides":                   map[string]any{"future": map[string]any{}},
		"/events/0/strategies/0/mode/value":                  "wet",
		"/events/0/strategies/0/overrides/nativeScalarInput": "ilegible",
	} {
		doc := original
		if strings.HasSuffix(pointer, "nativeScalarInput") {
			if err := doc.Put("/events/0/strategies/0/overrides", map[string]any{}); err != nil {
				t.Fatal(err)
			}
		}
		if err := doc.Put(pointer, value); err != nil {
			t.Fatal(pointer, err)
		}
		before := bytes.Clone(doc.Bytes())
		if _, err := f.Prepare(&doc, 0, 0); err == nil || !bytes.Equal(before, doc.Bytes()) {
			t.Error(pointer, err)
		}
	}
	doc := original
	if _, err := f.Prepare(&doc, 3, 0); err == nil || err.Error() != "Selecciona un evento con variante" {
		t.Error(err)
	}
	if _, err := f.Prepare(&doc, 0, 3); err == nil || err.Error() != "Variante ausente" {
		t.Error(err)
	}
}

func TestSelectEvent(t *testing.T) {
	f := form()
	doc := formDocument(t, f)
	if _, err := f.Append(&doc); err != nil {
		t.Fatal(err)
	}
	before := bytes.Clone(doc.Bytes())
	if SelectEvent(&doc, 99, 0) == nil || !bytes.Equal(before, doc.Bytes()) {
		t.Error("evento ausente")
	}
	events := get(doc.Value(), "events")
	if err := SelectEvent(&doc, 0, 0); err != nil {
		t.Fatal(err)
	}
	if active, _ := doc.Pointer("/activeEventId"); active != "native-event-1" || !reflect.DeepEqual(get(doc.Value(), "events"), events) {
		t.Error(active)
	}
}

// Cada escalar rechazado nombra su campo con el texto de Validate.
func TestRejectedScalarNamesItsField(t *testing.T) {
	for _, c := range []struct {
		field ManualField
		text  string
		want  InputField
	}{
		{FieldRaceLaps, "0", InputRaceLaps}, {FieldRaceLaps, "100001", InputRaceLaps},
		{FieldBasePaceSeconds, "0", InputBasePace}, {FieldBasePaceSeconds, "-1", InputBasePace},
		{FieldRefuelRate, "0", InputRefuelRate}, {FieldVERate, "0", InputVERate},
		{FieldFuelCapacityLiters, "-1", InputFuelCapacity}, {FieldPitTransitSeconds, "-1", InputPitTransit},
		{FieldFuelPerLapLiters, "-1", InputFuelPerLap}, {FieldVECapacityPercent, "-1", InputVECapacity},
		{FieldVECapacityPercent, "101", InputVECapacity}, {FieldVEPerLapPercent, "-1", InputVEPerLap},
		{FieldTyreLifeLaps, "-1", InputTyreLife}, {FieldTyreLifeLaps, "100001", InputTyreLife},
		{FieldTyreLifeLaps, "10.5", InputTyreLife}, {FieldDegradationSeconds, "-1", InputDegradation},
		{FieldTyreServiceSeconds, "-1", InputTyreService}, {FieldFormationSeconds, "-1", InputFormation},
		{FieldFuelStep, "-1", InputFuelStep}, {FieldVEStep, "-1", InputVEStep}, {FieldServiceMode, "turbo", InputServiceMode},
		{FieldFuelStep, "0", ""}, {FieldVEStep, "0", ""}, {FieldFuelCapacityLiters, "1", ""}, {FieldBasePaceSeconds, "abc", ""},
	} {
		f := form()
		*f.Field(c.field) = c.text
		if got := f.InputField(); got != c.want {
			t.Error(c.field, c.text, got)
		}
		_, err := f.ToInput()
		if (err == nil) != (c.want == "" && c.text != "abc") {
			t.Error(c.field, c.text, err)
		}
	}
	for _, v := range []string{"", "NaN", "inf", "text", "0x10", "1_000"} {
		if _, err := parseNumber(v); err == nil {
			t.Error(v)
		}
	}
	if AllManualFields()[FieldDriverInitials] != FieldDriverInitials || !FieldServiceMode.IsScalar() || FieldStartAt.IsScalar() {
		t.Error("campos")
	}
}

func TestInputRejections(t *testing.T) {
	base := func() Input { f := form(); input, _ := f.ToInput(); return input }
	one, two := 1, 2
	for want, change := range map[string]func(*Input){
		"invalid_input: versión o raceLaps":                         func(i *Input) { i.ContractVersion = "x" },
		"unsupported_native_dimension: eventRules.z":                func(i *Input) { i.Extra, i.EventRules.Extra = nil, map[string]any{"z": []any{}, "y": nil} },
		"invalid_input: budget.p95Millis":                           func(i *Input) { i.Budget.P95Millis = 0 },
		"invalid_input: ventana boxes":                              func(i *Input) { i.EventRules.RequiredWindows = []Window{{0, 1}} },
		"invalid_input: rango de paradas":                           func(i *Input) { i.EventRules.MinPitStops, i.EventRules.MaxPitStops = &two, &one },
		"invalid_input: rol/procedencia escalar":                    func(i *Input) { i.BaseLapSeconds.Role = "derived" },
		"invalid_input: capacidad/consumo/paso, máximo 200 niveles": func(i *Input) { i.FuelPerLapLiters.Value = 0 },
	} {
		input := base()
		change(&input)
		// Las reglas con extras vacíos corren por la escalera; el modelo solo si hay datos.
		if strings.HasPrefix(want, "unsupported") {
			input.EventRules.Extra = map[string]any{"z": "x"}
			if invalid := input.validateScalars(); invalid == nil || invalid.Message != want {
				t.Error(want, invalid)
			}
			continue
		}
		var err error
		if strings.Contains(want, "200 niveles") {
			_, err = SolveV2(&input)
		} else {
			err = input.Validate()
		}
		if err == nil || err.Error() != want {
			t.Error(want, err)
		}
	}
	var input Input
	for name, data := range map[string]string{
		"falta": `{}`, "tipo": `{"raceLaps":1.5}`, "nulo": `null`,
	} {
		if input.UnmarshalJSON([]byte(data)) == nil {
			t.Error(name)
		}
	}
	var fixed FixedStop
	if fixed.UnmarshalJSON([]byte(`{"fuel":1}`)) == nil || fixed.UnmarshalJSON([]byte(`{"fuelLiters":null}`)) != nil {
		t.Error("FixedStop")
	}
	// La entrada se escribe y se lee igual, con sus extras.
	full := fujiInput(t)
	data := marshal(t, full)
	var again Input
	if err := again.UnmarshalJSON(data); err != nil || !bytes.Equal(marshal(t, again), data) {
		t.Error(err)
	}
}

func TestAnalysisRevisions(t *testing.T) {
	digest := strings.Repeat("a", 64)
	ref := AnalysisRevisionRef{"session-1", digest, strings.Repeat("b", 64), strings.Repeat("c", 64)}
	sessions := []string{"session-1"}
	if err := ValidateAnalysisRevisions(sessions, []AnalysisRevisionRef{ref}); err != nil {
		t.Error(err)
	}
	upper := ref
	upper.SnapshotID = strings.ToUpper(digest)
	for _, c := range []struct {
		sessions []string
		refs     []AnalysisRevisionRef
	}{
		{nil, []AnalysisRevisionRef{ref}}, {sessions, nil}, {[]string{"session-1", "session-2"}, []AnalysisRevisionRef{ref}},
		{[]string{"session-1", "session-1"}, []AnalysisRevisionRef{ref, ref}}, {[]string{"session-2"}, []AnalysisRevisionRef{ref}},
		{sessions, []AnalysisRevisionRef{upper}},
		{[]string{strings.Repeat("s", 257)}, []AnalysisRevisionRef{{strings.Repeat("s", 257), digest, digest, digest}}},
	} {
		if err := ValidateAnalysisRevisions(c.sessions, c.refs); err == nil || err.Error() != "invalid_source_revisions" {
			t.Error(c, err)
		}
	}
}

// Solo las pruebas escriben repositorios: el hash que calcula Go.
func repository(t *testing.T, version string, generation uint64, drafts string) []byte {
	signed := fmt.Sprintf(`{"repositoryVersion":%q,"hashAlgorithm":%q,"generation":%d,"drafts":[%s],"revisions":[]}`, version, repositoryHash, generation, drafts)
	compact, err := compactRepository([]byte(signed))
	if err != nil {
		// Con claves repetidas no hay forma compacta: se firma tal cual.
		compact = []byte(signed)
	}
	digest := sha256.Sum256(compact)
	return []byte(strings.TrimSuffix(signed, "}") + `,"contentHash":"` + hex.EncodeToString(digest[:]) + `"}`)
}

func TestRepositoryImport(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, repositoryFile)
	load := func(data []byte) ([]byte, error) {
		t.Helper()
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
		draft, err := ImportLastDraft(root)
		after, _ := os.ReadFile(path)
		entries, _ := os.ReadDir(root)
		if !bytes.Equal(after, data) || len(entries) != 1 {
			t.Fatal("el origen cambió")
		}
		return draft, err
	}
	first := `{"contractVersion":"strategy.v2","schemaVersion":"2.1.0","generatedAt":"2026-11-01T00:00:00Z","events":[]}`
	last := `{"contractVersion":"strategy.v2", "schemaVersion":"2.1.0", "generatedAt":"2026-11-02T00:00:00Z", "events":[], "future":{"gain":1.2300,"t":"<a&b> ñ\u2028"}}`
	for _, version := range []string{repositoryV1, repositoryV2} {
		draft, err := load(repository(t, version, 7, first+","+last))
		if err != nil || string(draft) != last {
			t.Fatal(err, string(draft))
		}
		parseDocument(t, string(draft))
	}
	if draft, err := load(repository(t, repositoryV2, 0, "")); err != nil || draft != nil {
		t.Error("vacío", err)
	}
	valid := repository(t, repositoryV2, 7, `{"draftId":"draft"}`)
	start := bytes.Index(valid, []byte(`"contentHash":"`)) + len(`"contentHash":"`)
	corrupt := bytes.Clone(valid)
	copy(corrupt[start:], strings.Repeat("0", 64))
	for name, data := range map[string][]byte{
		"hash": corrupt, "versión": repository(t, "strategy.repository.v3", 7, "{}"),
		"generación": repository(t, repositoryV1, maxSafeGeneration+1, "{}"),
		"duplicadas": repository(t, repositoryV2, 7, `{"draftId":"a","draftId":"b"}`),
		"lista":      repository(t, repositoryV2, 7, "[]"), "nulo": repository(t, repositoryV2, 7, "null"),
		"booleano": repository(t, repositoryV2, 7, "true"), "basura": []byte("{"),
		"grande": repository(t, repositoryV2, 7, `{"future":"`+strings.Repeat("x", MaxBytes)+`"}`),
	} {
		if draft, err := load(data); err == nil || draft != nil {
			t.Error(name, err)
		}
	}
	// La v1 no llevaba documento.
	signed := `{"repositoryVersion":"` + repositoryV1 + `","hashAlgorithm":"` + repositoryHash + `","generation":1,"drafts":[{}],"revisions":[],"strategyDocument":{}}`
	compact, err := compactRepository([]byte(signed))
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(compact)
	if draft, err := load([]byte(strings.TrimSuffix(signed, "}") + `,"contentHash":"` + hex.EncodeToString(digest[:]) + `"}`)); err == nil || draft != nil {
		t.Error("v1 con documento", err)
	}
	// Por encima de 64 MiB se rechaza sin leerlo.
	if err := os.Truncate(path, maxRepositoryBytes+1); err != nil {
		t.Fatal(err)
	}
	if _, err := ImportLastDraft(root); err == nil || err.Error() != "repository_size_limit" {
		t.Error(err)
	}
	if _, err := readRepository(strings.NewReader(strings.Repeat(" ", maxRepositoryBytes+2))); err == nil {
		t.Error("límite de lectura")
	}
	if draft, err := ImportLastDraft(filepath.Join(root, "ausente")); err != nil || draft != nil {
		t.Error("ausente", err)
	}
}

func TestRepeatedInputFieldIsRejected(t *testing.T) {
	data, err := os.ReadFile(filepath.Join(testdata, "fuji-1450-input.json"))
	if err != nil {
		t.Fatal(err)
	}
	var input Input
	if err := input.UnmarshalJSON(data); err != nil {
		t.Fatal(err)
	}
	text := string(data)
	for _, field := range []string{`"raceLaps"`, `"value"`} {
		twice := strings.Replace(text, field, field+`:1,`+field, 1)
		if err := input.UnmarshalJSON([]byte(twice)); err == nil || !strings.Contains(err.Error(), "duplicate field") {
			t.Fatal(field, err)
		}
	}
	// El rechazo dice la ruta y el campo; con dos fallos sale el primero escrito.
	for _, c := range []struct{ field, change, want string }{
		{`"baseLapSeconds"`, `"otra":1,"baseLapSeconds"`, ""},
		{`"transitSeconds"`, `"otra":1,"transitSeconds"`, "pitCost: unknown field `otra`"},
		{`"transitSeconds"`, `"transitSeconds":{},"x"`, "pitCost: transitSeconds: missing field `value`"},
		{`"p95Millis"`, `"p95Millis":-1,"maxIterations"`, "budget: p95Millis: invalid type: int64, expected uint64"},
		{`"p95Millis"`, `"p95Millis":1.5,"maxIterations"`, "budget: p95Millis: invalid type: jsonx.F64, expected uint64"},
		{`"raceLaps"`, `"raceLaps":4294967296,"x"`, "raceLaps: invalid type: int64, expected uint32"},
		{`"transitSeconds"`, `"serviceMode":"parallel","serviceMode"`, "duplicate field `serviceMode`"},
		{`"raceLaps"`, `"x"`, "missing field `raceLaps`"},
		{`"formation"`, `"formation":null,"x"`, "formation: invalid type: <nil>, expected strategy.Formation"},
	} {
		message := ""
		if err := input.UnmarshalJSON([]byte(strings.Replace(text, c.field, c.change, 1))); err != nil {
			message = err.Error()
		}
		if message != c.want {
			t.Errorf("%s: %q, se esperaba %q", c.change, message, c.want)
		}
	}
	// Un número que JSON no puede escribir no se convierte en un campo ausente.
	for seconds, want := range map[float64]bool{3600: true, math.Inf(1): false} {
		timed := fuji(t, 40, true, 1)
		timed.Extra = map[string]any{"raceDurationSeconds": seconds}
		if _, err := newModel(&timed); (err == nil) != want {
			t.Error("duración", seconds, err)
		}
	}
	// Lo que recoge flatten y el JSON libre admiten repetidos, como en serde.
	free := strings.Replace(text, `"raceLaps"`, `"observed":1,"observed":2,"raceLaps"`, 1)
	if err := input.UnmarshalJSON([]byte(free)); err != nil {
		t.Fatal(err)
	}
}
