package strategy

// Porta strategy_data_tests.rs y strategy_text_tests.rs: lo que se lee y se
// escribe de cada entrada del formulario.

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"vantare/core/internal/hubhost/module"
	core "vantare/core/internal/strategy"
)

// cleanInputs es un formulario con las 28 entradas distintas y válidas.
func cleanForm() ComputeForm {
	return ComputeForm{
		Fields{"Fuji 6 h", "360", "70", "31", "Fuji Speedway", "Hyper", "Seco", "una nota", "dry",
			"2026-11-18T14:00:00Z", "Equipo", "Otra Persona", "OP"},
		SolverFields{"91.25", "2.5", "12", "90", "3", "40", "0.05", "3.5", "2", "28", "1.5", "2", "3", "1",
			"sequential"},
	}
}

// texts da acceso a las 28 entradas en el orden del cable.
func texts(f *ComputeForm) []*string {
	var out []*string
	for _, part := range []any{&f.Fields, &f.Inputs} {
		v := reflect.ValueOf(part).Elem()
		for i := range v.NumField() {
			out = append(out, v.Field(i).Addr().Interface().(*string))
		}
	}
	return out
}

func create(s *state, fields Fields, inputs *SolverFields) (view, error) {
	return s.create(&createParams{Revision: s.view().Revision, Fields: fields, Inputs: inputs}, now)
}

func confirm(s *state, event, variant string, fields Fields, inputs *SolverFields) (view, error) {
	return s.confirm(&confirmParams{event, variant, s.view().Revision, fields, inputs})
}

func freshCreated(t testing.TB, r root) (*state, view) {
	t.Helper()
	s := r.state()
	must[view](t)(s.open())
	form := cleanForm()
	return s, must[view](t)(create(s, form.Fields, &form.Inputs))
}

func TestEveryEntryGoesToItsPlaceAndBack(t *testing.T) {
	r := newRoot(t)
	s, draft := freshCreated(t, r)
	want := cleanForm()
	got := *draft.Form
	// El depósito y el tránsito los guarda el evento como número con decimales.
	want.Fields.FuelCapacityLiters, want.Fields.PitTransitSeconds = "70.0", "31.0"
	want.Inputs.ReserveLaps = "1.0"
	if got != want {
		t.Fatalf("\n%+v\n%+v", got, want)
	}
	if !draft.Dirty || draft.State != stateReady || activeEvent(draft) != "native-event-1" ||
		*draft.ActiveStrategyID != "variant-1" || !draft.Events[0].HasInputs || draft.Plan.State != planUncalculated ||
		len(r.listing()) != 0 {
		t.Fatalf("%+v", draft)
	}
	saved := must[view](t)(s.save(draft.Revision))
	reopened := must[view](t)(r.state().open())
	if saved.Dirty || !sameJSON(t, reopened, saved) || *reopened.Form != want {
		t.Fatalf("%+v", reopened)
	}
	// Las mismas entradas al confirmar y al calcular no cambian nada.
	again := confirmInputsOf(t, s, got.Fields, &got.Inputs)
	if again.Revision != saved.Revision || again.Dirty {
		t.Fatal("confirm no es idempotente")
	}
	computed := computeForm(t, s, got)
	if computed.Plan.Result == nil || computed.Revision != saved.Revision || *computed.Form != want {
		t.Fatalf("%+v", computed.Plan)
	}
}

func TestConfirmReplacesInputsAndNilKeepsThem(t *testing.T) {
	r := newRoot(t)
	s := created(t, r)
	file := r.read(primaryName)
	saved := s.view()
	form := cleanForm()
	kept := confirmInputsOf(t, s, form.Fields, nil)
	if kept.Form.Inputs.RaceLaps != "24" || kept.Form.Fields.Name != "Fuji 6 h" || kept.Events[0].Name != "Fuji 6 h" {
		t.Fatalf("%+v", kept.Form)
	}
	replaced := confirmInputsOf(t, s, form.Fields, &form.Inputs)
	if replaced.Form.Inputs.RaceLaps != "12" || replaced.Form.Inputs.ServiceMode != "sequential" ||
		replaced.Revision == saved.Revision || !replaced.Dirty || replaced.Plan.State != planUncalculated ||
		!bytes.Equal(r.read(primaryName), file) {
		t.Fatalf("%+v", replaced.Form)
	}
	if back := must[view](t)(s.discard(replaced.Revision)); !sameJSON(t, back, saved) {
		t.Fatal("discard")
	}
}

func TestInvalidInputsChangeNothing(t *testing.T) {
	r := newRoot(t)
	s := created(t, r)
	saved, data, file := s.view(), s.doc.Bytes(), r.read(primaryName)
	for name, change := range map[string]func(*ComputeForm){
		"ritmo cero":    func(f *ComputeForm) { f.Inputs.BasePaceSeconds = "0" },
		"sin vueltas":   func(f *ComputeForm) { f.Inputs.RaceLaps = "" },
		"modo mojado":   func(f *ComputeForm) { f.Fields.VariantMode = "wet" },
		"modo ajeno":    func(f *ComputeForm) { f.Fields.VariantMode = "x" },
		"entrada larga": func(f *ComputeForm) { f.Inputs.FuelStep = strings.Repeat("1", textLimit+1) },
		"control":       func(f *ComputeForm) { f.Inputs.VEStep = "1\a" },
		"salto":         func(f *ComputeForm) { f.Fields.Team = "a\nb" },
	} {
		form := eventForm(change)
		_, err := confirm(s, *saved.ActiveEventID, *saved.ActiveStrategyID, form.Fields, &form.Inputs)
		if e, ok := err.(*module.Error); !ok || e.Kind != "strategyInvalidInput" && e.Kind != "strategyInvalidText" {
			t.Error(name, err)
		}
		if !sameJSON(t, s.view(), saved) || !bytes.Equal(s.doc.Bytes(), data) || !bytes.Equal(r.read(primaryName), file) {
			t.Fatal(name, "cambió")
		}
	}
	// Y en create no se crea nada.
	empty := newRoot(t)
	e := empty.state()
	start := must[view](t)(e.open())
	for name, change := range map[string]func(*ComputeForm){
		"ritmo cero": func(f *ComputeForm) { f.Inputs.BasePaceSeconds = "0" },
		"sin nombre": func(f *ComputeForm) { f.Fields.Name = " " },
	} {
		form := eventForm(change)
		_, err := create(e, form.Fields, &form.Inputs)
		wantError(t, err, module.ErrRejected)
		if !sameJSON(t, e.view(), start) || len(empty.listing()) != 0 {
			t.Fatal(name)
		}
	}
}

// Fuera de rango en cualquiera de las 28 entradas, o con una marca engañosa: ni
// create, ni confirm, ni compute cambian nada.
func TestBadTextInAnyOfThe28Entries(t *testing.T) {
	r := newRoot(t)
	s := created(t, r)
	base := s.view()
	empty := newRoot(t)
	e := empty.state()
	start := must[view](t)(e.open())
	event, variantID := *base.ActiveEventID, *base.ActiveStrategyID
	bad := []string{strings.Repeat("x", textLimit+1), "a\ab", "a\nb", "a\u0085b"}
	for _, mark := range marks {
		bad = append(bad, "a"+string(mark)+"b")
	}
	for i := range 28 {
		for _, text := range bad {
			form := cleanForm()
			*texts(&form)[i] = text
			_, err := create(e, form.Fields, &form.Inputs)
			wantError(t, err, errInvalidText)
			_, err = confirm(s, event, variantID, form.Fields, &form.Inputs)
			wantError(t, err, errInvalidText)
			_, err = s.compute(&computeParams{event, variantID, s.view().Revision, form})
			wantError(t, err, errInvalidText)
			if i < 13 {
				_, err = confirm(s, event, variantID, form.Fields, nil)
				wantError(t, err, errInvalidText)
			}
		}
	}
	for _, text := range []string{"a\u202eb", "1\u2028"} {
		for _, p := range []createParams{{BasePaceSeconds: &text}, {FuelPerLapLiters: &text}} {
			p.Revision, p.Fields = start.Revision, eventFields()
			_, err := e.create(&p, now)
			wantError(t, err, errInvalidText)
		}
	}
	if !sameJSON(t, s.view(), base) || !sameJSON(t, e.view(), start) || len(empty.listing()) != 0 {
		t.Fatal("algo cambió")
	}
}

var marks = []rune{0x061c, 0x200e, 0x200f, 0x202a, 0x202b, 0x202c, 0x202d, 0x202e, 0x2066, 0x2067, 0x2068, 0x2069, 0x2028, 0x2029}

func TestReadAndWriteTextRules(t *testing.T) {
	for _, mark := range marks {
		text := "a" + string(mark) + "b"
		if !validText(text) || writableText(text) || writableText(string(mark)) {
			t.Errorf("%U", mark)
		}
	}
	exact := strings.Repeat("a", textLimit)
	for _, text := range []string{"a\ab", "a\nb", "a\u0085b", exact + "a"} {
		if validText(text) || writableText(text) {
			t.Errorf("%q", text)
		}
	}
	// Acentos, emojis con U+200D, otras escrituras y el no-unión persa se quedan.
	for _, text := range []string{exact, "Ñandú café", "Gran Premio 🏁", "👨‍👩‍👧", "日本 · العربية", "a\u200bb", "",
		"محمد الأحمد", "שלום", "می\u200cروم", "حلبة Fuji ١٢"} {
		if !validText(text) || !writableText(text) {
			t.Errorf("%q", text)
		}
	}
}

// Un archivo anterior a la regla se abre como siempre, no se reescribe y otras
// ediciones siguen funcionando; la marca solo no se vuelve a escribir.
func TestStoredMarksOpenAndAreNeverRewritten(t *testing.T) {
	for _, mark := range []rune{0x202e, 0x2028, 0x200f} {
		r := newRoot(t)
		data := []byte(strings.ReplaceAll(string(document(t, "2.1.0", "event-1", "event-2")), `"Practice"`,
			`"Fu`+string(mark)+`ji"`))
		r.write(primaryName, data)
		s := r.state()
		v := must[view](t)(s.open())
		if v.State != stateReady || len(v.Events) != 2 || v.Dirty || v.Form.Fields.Name != "Fu"+string(mark)+"ji" ||
			!bytes.Equal(r.read(primaryName), data) {
			t.Fatalf("%U %+v", mark, v)
		}
		_, err := confirm(s, "event-1", "variant-1", v.Form.Fields, nil)
		wantError(t, err, errInvalidText)
		clean := eventFields()
		clean.Name = "Limpio"
		draft := must[view](t)(confirm(s, "event-2", "variant-1", clean, nil))
		saved := must[view](t)(s.save(draft.Revision))
		if saved.Dirty || !strings.Contains(string(r.read(primaryName)), "Fu"+string(mark)+"ji") ||
			must[view](t)(r.state().open()).State != stateReady {
			t.Fatal("se perdió la marca ajena")
		}
		must[view](t)(confirm(s, "event-1", "variant-1", clean, nil))
	}
}

// Un plan aceptado antiguo con marcas se abre, se exporta con espacios y no se
// copia en uno nuevo.
func TestOldAcceptedPlanWithMarks(t *testing.T) {
	r := newRoot(t)
	s, _ := planned(t, r)
	must[view](t)(s.save(accept(t, s).Revision))
	hostile := strings.NewReplacer(`"Fuji"`, "\"Fu\u202eji\u2028\"", `"Base"`, "\"Ba\u200fse\"").
		Replace(string(r.read(primaryName)))
	r.write(primaryName, []byte(hostile))
	s = r.state()
	v := must[view](t)(s.open())
	if v.State != stateReady || v.Events[0].AcceptedPlan != markAccepted || v.Plan.Accepted == nil ||
		!strings.ContainsRune(v.Form.Fields.Name, 0x202e) {
		t.Fatalf("%+v", v)
	}
	text := must[string](t)(exported(s, acceptedTarget))
	must[view](t)(s.pickFile(pickID, modeSaveAs, s.revision, now))
	s.ticket = nil
	must[exportFile](t)(choose(s, acceptedTarget, r.file("plan.csv")))
	csv := string(r.read("plan.csv"))
	for _, out := range []string{text, csv} {
		for _, mark := range marks {
			if strings.ContainsRune(out, mark) {
				t.Errorf("%U en %q", mark, out)
			}
		}
	}
	if !strings.Contains(text, "Carrera: Fu ji  · Estrategia: Ba se") || !strings.Contains(csv, "Fu ji ") ||
		string(r.read(primaryName)) != hostile {
		t.Fatal(text)
	}
	// Aceptar ahora copiaría la marca: se rechaza sin cambiar nada.
	computed := computeForm(t, s, eventForm())
	before := s.view()
	_, err := s.accept(before.Revision, *computed.Plan.ComputeID, now)
	if before.Plan.State == planCalculated && err == nil {
		// el cálculo ya escribió textos limpios
		return
	}
	wantError(t, err, errInvalidText)
}

func TestMarkedDraftIsNotAccepted(t *testing.T) {
	for _, mark := range marks {
		s, v := planned(t, newRoot(t))
		next := *s.doc
		if err := next.Put("/events/0/team", core.Manual("a"+string(mark))); err != nil {
			t.Fatal(err)
		}
		s.apply(&next)
		before := s.view()
		_, err := s.accept(before.Revision, *v.Plan.ComputeID, now)
		wantError(t, err, errInvalidText)
		if !sameJSON(t, s.view(), before) {
			t.Fatal("se aceptó algo")
		}
		// Y la diferencia se enseña sin el valor.
		if shownText("a"+string(mark)) != nil {
			t.Fatal("texto enseñado")
		}
	}
}

// storedWith guarda un evento con entradas y cambia el archivo a mano.
func storedWith(t testing.TB, r root, change func(event map[string]any)) []byte {
	t.Helper()
	created(t, r)
	var doc map[string]any
	d := json.NewDecoder(bytes.NewReader(r.read(primaryName)))
	d.UseNumber()
	if err := d.Decode(&doc); err != nil {
		t.Fatal(err)
	}
	change(item(doc["events"], 0).(map[string]any))
	data, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	r.write(primaryName, data)
	return data
}

func storedInput(event map[string]any) map[string]any {
	return get(item(event["strategies"], 0), "overrides", "nativeScalarInput").(map[string]any)
}

func TestStoredTextOutOfRangeHidesTheFormWithoutRewriting(t *testing.T) {
	exact, long := strings.Repeat("é", textLimit/2), strings.Repeat("é", textLimit/2)+"x"
	for place, set := range map[string]func(map[string]any, string){
		"name":   func(e map[string]any, s string) { e["name"].(map[string]any)["value"] = s },
		"team":   func(e map[string]any, s string) { e["team"].(map[string]any)["value"] = s },
		"driver": func(e map[string]any, s string) { get(item(e["drivers"], 0), "name").(map[string]any)["value"] = s },
		"mode":   func(e map[string]any, s string) { storedInput(e)["pitCost"].(map[string]any)["serviceMode"] = s },
	} {
		for text, ok := range map[string]bool{exact: true, long: false, "a\a": false} {
			r := newRoot(t)
			data := storedWith(t, r, func(e map[string]any) { set(e, text) })
			s := r.state()
			v, err := s.open()
			if err != nil {
				// Un nombre de evento que no se puede proyectar protege el archivo.
				if place != "name" || ok {
					t.Error(place, ok, err)
				}
			} else if (v.Form != nil) != ok {
				t.Error(place, ok, v.Form)
			}
			if !bytes.Equal(r.read(primaryName), data) {
				t.Fatal(place, "reescrito")
			}
		}
	}
}

func TestStoredInputsAsTheyAre(t *testing.T) {
	open := func(change func(map[string]any)) (*state, view, []byte) {
		r := newRoot(t)
		data := storedWith(t, r, change)
		s := r.state()
		return s, must[view](t)(s.open()), data
	}
	_, v, _ := open(func(e map[string]any) { storedInput(e)["raceLaps"] = 0 })
	if v.Events[0].HasInputs || v.Form.Inputs.RaceLaps != "0" || v.Form.Inputs.BasePaceSeconds != "90.5" {
		t.Fatalf("%+v", v.Form)
	}
	_, v, _ = open(func(e map[string]any) { storedInput(e)["futureDimension"] = []any{1} })
	if v.Events[0].HasInputs {
		t.Fatal("dimensión extendida")
	}
	// Un paso negativo guardado no bloquea el formulario corregido.
	s, v, _ := open(func(e map[string]any) {
		storedInput(e)["serviceDiscretization"].(map[string]any)["vePercent"] = -1.0
	})
	fixed := confirmInputsOf(t, s, v.Form.Fields, ptr(eventInputs()))
	if computeForm(t, s, *fixed.Form).Plan.State != planCalculated {
		t.Fatal("no calcula")
	}
	bad := eventInputs()
	bad.VEStep = "-1"
	_, err := confirm(s, "native-event-1", "variant-1", v.Form.Fields, &bad)
	wantError(t, err, errInvalidInput(nil))
	// Una entrada de otra versión, o un segundo piloto, ni se confirma ni se
	// calcula encima.
	for name, change := range map[string]func(map[string]any){
		"otra versión": func(e map[string]any) { storedInput(e)["contractVersion"] = "strategy.solver.v3" },
		"dos pilotos": func(e map[string]any) {
			second := map[string]any{}
			for k, val := range item(e["drivers"], 0).(map[string]any) {
				second[k] = val
			}
			second["id"], second["order"] = "driver-2", 1
			e["drivers"] = append(e["drivers"].([]any), second)
		},
		"reglas": func(e map[string]any) { storedInput(e)["eventRules"].(map[string]any)["minPitStops"] = 1 },
		"ilegible": func(e map[string]any) {
			item(e["strategies"], 0).(map[string]any)["overrides"] = map[string]any{"nativeScalarInput": "x"}
		},
	} {
		s, v, data := open(change)
		form := eventForm()
		_, err := confirm(s, "native-event-1", "variant-1", form.Fields, &form.Inputs)
		if e, ok := err.(*module.Error); !ok || e.Kind != "strategyInvalidInput" {
			t.Error(name, err)
		}
		failed := computeForm(t, s, form)
		if failed.Plan.State != planFailed || *failed.Plan.Error != errorInvalidInput || failed.Plan.ErrorField != nil ||
			failed.Revision != v.Revision || !bytes.Equal(s.doc.Bytes(), data) {
			t.Error(name, failed.Plan)
		}
	}
}

// Calcular un documento no canónico lo normaliza solo en el borrador.
func TestComputeNormalisesOnlyTheDraft(t *testing.T) {
	r := newRoot(t)
	data := storedWith(t, r, func(e map[string]any) {
		e["tankLiters"].(map[string]any)["value"] = 82
		e["team"].(map[string]any)["value"] = " Local team "
	})
	s := r.state()
	v := must[view](t)(s.open())
	if v.Dirty || v.Form.Fields.FuelCapacityLiters != "82" || v.Form.Fields.Team != " Local team " {
		t.Fatalf("%+v", v.Form.Fields)
	}
	computed := computeForm(t, s, *v.Form)
	if computed.Plan.Result == nil || !computed.Dirty || computed.Form.Fields.Team != "Local team" ||
		computed.Form.Fields.FuelCapacityLiters != "82.0" || !bytes.Equal(r.read(primaryName), data) {
		t.Fatalf("%+v", computed.Form.Fields)
	}
	if again := computeForm(t, s, *computed.Form); again.Revision != computed.Revision {
		t.Fatal("cambió otra vez")
	}
}

func TestHasInputsAndFormWithoutSelection(t *testing.T) {
	doc, err := core.EmptyDocument(nowText)
	if err != nil {
		t.Fatal(err)
	}
	valid := eventForm()
	manual, err := manualWith(&valid.Fields, &valid.Inputs, writableText)
	if err != nil {
		t.Fatal(err)
	}
	input, err := manual.ToInput()
	if err != nil {
		t.Fatal(err)
	}
	good := input.Value()
	input.RaceLaps = 0
	wrong := input.Value()
	names := []string{"none", "valid", "invalid", "unreadable", "second", "both-bad"}
	for i, stored := range [][]any{{nil}, {good}, {wrong}, {map[string]any{"junk": 1}}, {nil, good}, {wrong, "text"}} {
		event := core.NewEvent(names[i], "Practice", 90, 90, 18)
		template := event["strategies"].([]any)[0].(map[string]any)
		var variants []any
		for j, in := range stored {
			v := map[string]any{}
			for k, val := range template {
				v[k] = val
			}
			v["id"] = "variant-" + strconv.Itoa(j+1)
			if in != nil {
				v["overrides"] = map[string]any{"nativeScalarInput": in}
			}
			variants = append(variants, v)
		}
		event["strategies"] = variants
		if err := doc.AppendEvent(event); err != nil {
			t.Fatal(err)
		}
	}
	r := newRoot(t)
	r.write(primaryName, doc.Bytes())
	v := must[view](t)(r.state().open())
	for i, want := range []bool{false, true, false, false, true, false} {
		if v.Events[i].HasInputs != want {
			t.Error(names[i], want)
		}
	}
	// Sin evento o variante activos no hay formulario.
	if v.ActiveEventID != nil || v.Form != nil {
		t.Fatalf("%+v", v)
	}
	if err := doc.Put("/activeEventId", "none"); err != nil {
		t.Fatal(err)
	}
	if _, ok := doc.Pointer("/events/0/activeStrategyId"); ok {
		if err := doc.Remove("/events/0/activeStrategyId"); err != nil {
			t.Fatal(err)
		}
	}
	r.write(primaryName, doc.Bytes())
	v = must[view](t)(r.state().open())
	if activeEvent(v) != "none" || v.ActiveStrategyID != nil || v.Form != nil {
		t.Fatalf("%+v", v)
	}
}

func TestGuardOrderOfCreateAndConfirm(t *testing.T) {
	r := newRoot(t)
	s := r.state()
	_, err := s.create(&createParams{Revision: hash(nil), Fields: eventFields()}, now)
	wantError(t, err, module.ErrDenied)
	_, err = s.confirm(&confirmParams{Revision: hash(nil), Fields: eventFields()})
	wantError(t, err, module.ErrDenied)
	empty := must[view](t)(s.open())
	stale, long := strings.Repeat("0", 64), eventFields()
	long.Name = strings.Repeat("x", textLimit+1)
	pace := "0"
	inputs := eventInputs()
	for _, c := range []struct {
		p    createParams
		want *module.Error
	}{
		{createParams{Revision: "short", Fields: long}, module.ErrRejected},
		{createParams{Revision: stale, Fields: long, Inputs: &inputs, BasePaceSeconds: &pace}, conflictError},
		{createParams{Revision: empty.Revision, Fields: long, Inputs: &inputs, BasePaceSeconds: &pace}, module.ErrRejected},
		{createParams{Revision: empty.Revision, Fields: long, BasePaceSeconds: &pace}, errInvalidText},
		{createParams{Revision: empty.Revision, Fields: eventFields(), BasePaceSeconds: &pace}, module.ErrRejected},
	} {
		_, err = s.create(&c.p, now)
		wantError(t, err, c.want)
	}
	// Sin documento, confirmar es rejected.
	_, err = s.confirm(&confirmParams{"event-1", "variant-1", empty.Revision, long, nil})
	wantError(t, err, module.ErrRejected)
	draft := must[view](t)(create(s, eventFields(), nil))
	_, err = s.create(&createParams{Revision: stale, Fields: long}, now)
	wantError(t, err, errDirty)
	second := must[view](t)(s.save(draft.Revision))
	for _, c := range []struct {
		event, revision string
		want            *module.Error
	}{
		{"native-event-1", "short", module.ErrRejected}, {"native-event-1", stale, conflictError},
		{"event-9", second.Revision, module.ErrRejected}, {"", second.Revision, module.ErrRejected},
		{"native-event-1", second.Revision, errInvalidText},
	} {
		_, err = s.confirm(&confirmParams{c.event, "variant-1", c.revision, long, nil})
		wantError(t, err, c.want)
	}
}

func TestInvalidFieldNamesTheSameForConfirmAndCompute(t *testing.T) {
	r := newRoot(t)
	s := created(t, r)
	base := s.view()
	event, variantID := *base.ActiveEventID, *base.ActiveStrategyID
	input := func(f func(*SolverFields)) func(*ComputeForm) { return func(c *ComputeForm) { f(&c.Inputs) } }
	for _, c := range []struct {
		field  string
		change func(*ComputeForm)
	}{
		{"basePaceSeconds", input(func(v *SolverFields) { v.BasePaceSeconds = "0" })},
		{"basePaceSeconds", input(func(v *SolverFields) { v.BasePaceSeconds = "-3" })},
		{"basePaceSeconds", input(func(v *SolverFields) { v.BasePaceSeconds = "rápido" })},
		{"basePaceSeconds", input(func(v *SolverFields) { v.BasePaceSeconds = "0x1p3" })},
		{"raceLaps", input(func(v *SolverFields) { v.RaceLaps = "0" })},
		{"raceLaps", input(func(v *SolverFields) { v.RaceLaps = "100001" })},
		{"refuelRate", input(func(v *SolverFields) { v.RefuelRate = "0" })},
		{"veRate", input(func(v *SolverFields) { v.VERate = "0" })},
		{"fuelPerLapLiters", input(func(v *SolverFields) { v.FuelPerLapLiters = "-1" })},
		{"veCapacityPercent", input(func(v *SolverFields) { v.VECapacityPercent = "101" })},
		{"vePerLapPercent", input(func(v *SolverFields) { v.VEPerLapPercent = "-1" })},
		{"tyreLifeLaps", input(func(v *SolverFields) { v.TyreLifeLaps = "10.5" })},
		{"degradationSeconds", input(func(v *SolverFields) { v.DegradationSeconds = "-1" })},
		{"tyreServiceSeconds", input(func(v *SolverFields) { v.TyreServiceSeconds = "-1" })},
		{"formationSeconds", input(func(v *SolverFields) { v.FormationSeconds = "-1" })},
		{"fuelStep", input(func(v *SolverFields) { v.FuelStep = "-1" })},
		{"veStep", input(func(v *SolverFields) { v.VEStep = "-1" })},
		{"serviceMode", input(func(v *SolverFields) { v.ServiceMode = "turbo" })},
		{"fuelCapacityLiters", func(f *ComputeForm) { f.Fields.FuelCapacityLiters = "lleno" }},
		{"fuelCapacityLiters", func(f *ComputeForm) { f.Fields.FuelCapacityLiters = "-5" }},
		{"pitTransitSeconds", func(f *ComputeForm) { f.Fields.PitTransitSeconds = "x" }},
		{"pitTransitSeconds", func(f *ComputeForm) { f.Fields.PitTransitSeconds = "-1" }},
		// El primero que no es un número gana, en el orden del formulario.
		{"raceLaps", input(func(v *SolverFields) { v.BasePaceSeconds, v.RaceLaps = "x", "y" })},
		{"reserveLaps", input(func(v *SolverFields) { v.BasePaceSeconds, v.ServiceMode, v.ReserveLaps = "0", "turbo", "z" })},
	} {
		form := eventForm(c.change)
		failed := computeForm(t, s, form)
		if failed.Plan.State != planFailed || *failed.Plan.Error != errorInvalidInput ||
			orEmpty(failed.Plan.ErrorField) != c.field {
			t.Errorf("compute %s: %+v", c.field, orEmpty(failed.Plan.ErrorField))
		}
		_, err := confirm(s, event, variantID, form.Fields, &form.Inputs)
		if e, ok := err.(*module.Error); !ok || orEmpty(e.Data.(invalidInputData).Field) != c.field {
			t.Errorf("confirm %s: %v", c.field, err)
		}
		if s.view().Revision != base.Revision {
			t.Fatal(c.field, "cambió el documento")
		}
	}
	// Sin entradas solo se señalan los campos que se confirman.
	for _, c := range []struct {
		field  string
		change func(*Fields)
	}{
		{"durationMinutes", func(f *Fields) { f.DurationMinutes = "mucho" }},
		{"fuelCapacityLiters", func(f *Fields) { f.FuelCapacityLiters = "lleno" }},
		{"pitTransitSeconds", func(f *Fields) { f.PitTransitSeconds = "x" }},
		{"", func(f *Fields) { f.StartAt = "mañana" }},
	} {
		fields := eventFields()
		c.change(&fields)
		_, err := confirm(s, event, variantID, fields, nil)
		if e, ok := err.(*module.Error); !ok || orEmpty(e.Data.(invalidInputData).Field) != c.field {
			t.Errorf("%q: %v", c.field, err)
		}
	}
	// Un depósito menor que una vuelta no es entrada inválida: es un resultado.
	form := eventForm(func(f *ComputeForm) { f.Inputs.FuelPerLapLiters = "100" })
	none := computeForm(t, s, form)
	if none.Plan.State != planCalculated || none.Plan.Result.Timeline != nil || none.Form.Inputs.FuelPerLapLiters != "100" {
		t.Fatalf("%+v", none.Plan)
	}
}

// Cancelar no guarda nada de lo tecleado, aunque el trabajo termine después.
func TestCancelKeepsNoneOfTheForm(t *testing.T) {
	r := newRoot(t)
	s := created(t, r)
	before := s.view()
	other := eventForm(func(f *ComputeForm) { f.Fields.Name, f.Inputs.RaceLaps = "Tecleado", "12" })
	event, variantID, revision := activeParams(s)
	started := must[view](t)(s.compute(&computeParams{event, variantID, revision, other}))
	_, err := s.cancelCalculation(0)
	wantError(t, err, module.ErrRejected)
	// Un id antiguo no para nada.
	stale := must[view](t)(s.cancelCalculation(*started.Plan.ComputeID + 1))
	if stale.Plan.State != planCalculating {
		t.Fatal(stale.Plan.State)
	}
	_, err = s.compute(&computeParams{event, variantID, revision, other})
	wantError(t, err, module.ErrBusy)
	cancelled := must[view](t)(s.cancelCalculation(*started.Plan.ComputeID))
	if cancelled.Plan.State != planUncalculated {
		t.Fatal(cancelled.Plan.State)
	}
	join(s)
	if !sameJSON(t, s.view(), before) {
		t.Fatal("quedó algo")
	}
	// Otro evento o variante que no sea el activo se rechaza.
	_, err = s.compute(&computeParams{event, "variant-9", revision, other})
	wantError(t, err, module.ErrRejected)
}
