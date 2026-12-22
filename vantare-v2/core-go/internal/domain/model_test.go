package domain

import (
	"encoding/json"
	"reflect"
	"testing"

	"vantare/core/internal/jsonx"
)

// fill deja cada Quality en Reliable y cada Capability en Fresh, con una
// entrada en cada lista y puntero.
func fill(v reflect.Value) { walk(v, QualityReliable, CapabilityFresh) }

// walk pone ese nivel en todo el estado, creando lo que falte.
func walk(v reflect.Value, level QualityLevel, capability Capability) {
	if v.Type() == reflect.TypeFor[Capability]() {
		v.Set(reflect.ValueOf(capability))
		return
	}
	switch v.Kind() {
	case reflect.Struct:
		if l := v.FieldByName("Level"); l.IsValid() {
			l.Set(reflect.ValueOf(level))
			return
		}
		for i := range v.NumField() {
			walk(v.Field(i), level, capability)
		}
	case reflect.Slice:
		if v.Len() == 0 {
			v.Set(reflect.MakeSlice(v.Type(), 1, 1))
		}
		for i := range v.Len() {
			walk(v.Index(i), level, capability)
		}
	case reflect.Array:
		for i := range v.Len() {
			walk(v.Index(i), level, capability)
		}
	case reflect.Pointer:
		if v.IsNil() {
			v.Set(reflect.New(v.Type().Elem()))
		}
		walk(v.Elem(), level, capability)
	}
}

// still busca lo que sigue siendo actual.
func still(t *testing.T, path string, v reflect.Value) {
	if v.Type() == reflect.TypeFor[Capability]() && v.Interface() == CapabilityFresh {
		t.Error("sigue fresca:", path)
	}
	switch v.Kind() {
	case reflect.Struct:
		if l := v.FieldByName("Level"); l.IsValid() {
			if l.Interface() != QualityStale {
				t.Error("sin degradar:", path)
			}
			return
		}
		for i := range v.NumField() {
			still(t, path+"."+v.Type().Field(i).Name, v.Field(i))
		}
	case reflect.Slice, reflect.Array:
		for i := range v.Len() {
			still(t, path, v.Index(i))
		}
	case reflect.Pointer:
		if !v.IsNil() {
			still(t, path, v.Elem())
		}
	}
}

// Sustituye a la desestructuración sin `..` de Rust: una señal nueva que no se
// degrade hace fallar esta prueba. Las medidas históricas de Fuel no caducan.
func TestDegradeCoversEverySignalAndCloneProtectsTheOriginal(t *testing.T) {
	var original State
	fill(reflect.ValueOf(&original).Elem())
	original.DrivingSituation = DrivingSituationGarage
	degraded := original.Clone()
	Degrade(&degraded)
	if degraded.DrivingSituation != DrivingSituationUnknown {
		t.Error("situación")
	}
	still(t, "State", reflect.ValueOf(degraded))
	var untouched State
	fill(reflect.ValueOf(&untouched).Elem())
	untouched.DrivingSituation = DrivingSituationGarage
	if !reflect.DeepEqual(original, untouched) {
		t.Fatal("Degrade sobre el clon tocó el original")
	}
}

func TestQualityConstructors(t *testing.T) {
	for _, stale := range []bool{false, true} {
		source, estimate := Reliable(7), Estimated(7)
		if stale {
			source, estimate = Stale(7), Stale(7)
		}
		if FromSource(7, true, stale) != source || FromEstimate(7, true, stale) != estimate {
			t.Fatal("constructores")
		}
		if FromSource(7, false, stale) != (Quality[int]{}) || FromEstimate(7, false, stale) != (Quality[int]{}) {
			t.Fatal("ausente")
		}
	}
	for _, q := range []Quality[int]{Reliable(7), Estimated(7), Stale(7), {}} {
		want := q
		if q == Reliable(7) {
			want = Stale(7)
		}
		if q.StaleIf(false) != q || q.StaleIf(true) != want {
			t.Fatal(q)
		}
	}
	if _, ok := Stale(1).Current(); ok {
		t.Fatal("obsoleto como actual")
	}
	if v, ok := Stale(1).LastKnown(); !ok || v != 1 {
		t.Fatal("último conocido")
	}
}

func TestScopeIsSourceSessionAndPlayer(t *testing.T) {
	source := DefaultSource()
	state := State{Player: &Player{}}
	state.Session.TrackName = Reliable("same track")
	scope := ScopeOf(source, &state)
	metadata := state.Clone()
	metadata.SourceState = SourceStatePaused
	metadata.Session.TrackName = Quality[string]{}
	metadata.Session.Kind = Stale(SessionKind{Tag: SessionKindRace})
	if ScopeOf(source, &metadata) != scope {
		t.Fatal("los metadatos no cambian el ámbito")
	}
	for _, change := range []func(*State){
		func(s *State) { s.Session.ID++ },
		func(s *State) { s.Player.Car++ },
		func(s *State) { s.Player = nil },
	} {
		next := state.Clone()
		change(&next)
		if ScopeOf(source, &next) == scope {
			t.Fatal("el ámbito debía cambiar")
		}
	}
	for _, next := range []Source{{"acc", SourceKindLive}, {UnknownSimulator, SourceKindReplay}} {
		if ScopeOf(next, &state) == scope {
			t.Fatal(next)
		}
	}
}

func TestSmallRules(t *testing.T) {
	for _, kind := range []SourceKind{SourceKindLive, SourceKindReplay} {
		for state := SourceStateWaiting; state <= SourceStateLost; state++ {
			s := DefaultSnapshot()
			s.Origin.Source.Kind, s.State.SourceState = kind, state
			if IsLive(&s) != (kind == SourceKindLive && state == SourceStateLive) {
				t.Fatal(kind, state)
			}
		}
	}
	if KnownSimulator("lmu") != "lmu" || KnownSimulator("ac") != "unknown" || KnownSimulator("") != "unknown" {
		t.Fatal("simulador")
	}
	for in, want := range map[string]string{
		"José María López": "José María López", "a\u202ebc": "abc", "a\u2066b\u2069c": "abc",
		"\ufeffNombre": "Nombre", "No\u200bmbre": "Nombre", "Juan\tPerez": "Juan Perez",
		"Linea\u007fUno": "Linea Uno", "\x00Nombre\x1f": "Nombre", "a\u2028b": "a b",
		"   ": "", "\u202e": "", "a\u061cbc": "abc", "a\u2062b\u2063c": "abc",
	} {
		if got := SanitizeDisplay(in); got != want {
			t.Errorf("%q → %q", in, got)
		}
	}
	if (WidgetKindPedals.Name() != "pedals") || ReasonOfSource(SourceStateLost).Text() != "pipe sin actividad >=5000ms" {
		t.Fatal("textos")
	}
}

func TestSerializedPreferences(t *testing.T) {
	for _, c := range []struct {
		value any
		want  string
	}{
		{PerformancePreferences{}, `{"level":"balanced","widgets":{}}`},
		{DefaultShowIn(), `{"practice":true,"qualifying":true,"race":true}`},
		{DefaultGeometry(), `{"aspectLocked":true}`},
		{Geometry{&Size{338, 364}, false}, `{"size":{"width":338.0,"height":364.0},"aspectLocked":false}`},
	} {
		got, err := jsonx.Marshal(c.value)
		if err != nil || string(got) != c.want {
			t.Errorf("%s %v", got, err)
		}
	}
	var g Geometry
	if err := json.Unmarshal([]byte(`{}`), &g); err != nil || g != DefaultGeometry() {
		t.Fatal(g, err)
	}
	var show ShowIn
	if err := json.Unmarshal([]byte(`{"race":false}`), &show); err != nil || show != (ShowIn{true, true, false}) {
		t.Fatal(show, err)
	}
	for _, in := range []string{`{"otro":1}`, `{"size":{"width":1}}`, `{"size":{"width":1,"height":2,"x":0}}`} {
		if json.Unmarshal([]byte(in), &g) == nil {
			t.Error("aceptado", in)
		}
	}
	var p PerformancePreferences
	for _, in := range []string{`{"level":"turbo"}`, `{"widgets":{"a":null}}`, `{"otro":1}`} {
		if json.Unmarshal([]byte(in), &p) == nil {
			t.Error("aceptado", in)
		}
	}
	if err := json.Unmarshal([]byte(`{"widgets":{"a":4}}`), &p); err != nil || !p.Valid() || p.IsDefault() {
		t.Fatal(p, err)
	}
	p.Widgets["a"] = 7
	if p.Valid() {
		t.Fatal("7 Hz no es una cadencia")
	}
	if (Size{338, 364}).Valid() != true || (Size{0, 1}).Valid() || (Size{9999, 1}).Bounded() != (Size{3840, 32}) {
		t.Fatal("tamaño")
	}
}
