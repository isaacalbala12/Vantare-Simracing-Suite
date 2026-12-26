package ipc

import (
	"encoding/json"
	"strings"
	"testing"

	"vantare/core/internal/jsonx"
)

var (
	hex32 = strings.Repeat("a", 32)
	hex64 = strings.Repeat("b", 64)
)

func TestLauncherIdentifiers(t *testing.T) {
	quoted := func(s string) []byte { return []byte(`"` + s + `"`) }
	for _, c := range []struct {
		name  string
		value any
		text  string
		ok    bool
	}{
		{"residente 64", new(ResidentInstance), hex64, true},
		{"residente 32", new(ResidentInstance), hex32, false},
		{"residente mayúsculas", new(ResidentInstance), strings.Repeat("A", 64), false},
		{"petición 32", new(RequestID), hex32, true},
		{"petición 64", new(RequestID), hex64, false},
		{"cuenta 64", new(AccountGeneration), hex64, true},
		{"cuenta 32", new(AccountGeneration), hex32, false},
		{"run 1", new(RunID), "1", true},
		{"run máximo", new(RunID), "18446744073709551615", true},
		{"run 0", new(RunID), "0", false},
		{"run 01", new(RunID), "01", false},
		{"run +1", new(RunID), "+1", false},
		{"run negativo", new(RunID), "-1", false},
		{"run desbordado", new(RunID), "18446744073709551616", false},
		{"capacidad futura", new(Capability), "algo-nuevo", true},
		{"capacidad vacía", new(Capability), "", true},
	} {
		if err := json.Unmarshal(quoted(c.text), c.value); (err == nil) != c.ok {
			t.Errorf("%s: %v", c.name, err)
		}
	}
}

func TestUnitVariantsIgnoreExtraFields(t *testing.T) {
	for _, c := range []struct {
		name, data string
		value      any
		ok         bool
	}{
		{"completed", `{"kind":"completed","x":1}`, new(ChainOutcome), true},
		{"accepted", `{"kind":"accepted","x":1}`, new(RemovalReceipt), true},
		{"unknown", `{"kind":"unknown","x":1}`, new(Ownership), true},
		{"active", `{"kind":"active","x":1}`, new(AccessState), true},
		{"Read", `{"command":"Read","x":1}`, new(ControlCommand), true},
		{"Invalidate", `{"command":"Invalidate","x":1}`, new(ControlCommand), true},
		{"ReadAccountSession es estructura", `{"command":"ReadAccountSession","x":1}`, new(ControlCommand), false},
		{"clock_behind es estructura", `{"kind":"clock_behind","until_ms":1,"x":1}`, new(AccessState), false},
		{"failed es estructura", `{"kind":"failed","reason":"internal","x":1}`, new(ChainOutcome), false},
		{"orden sin datos", `{"command":"Status","x":1}`, new(ServicesCommand), true},
		{"Resend es estructura", `{"action":"Resend","x":1}`, new(EmailAction), false},
		{"Closed", `{"result":"Closed","x":1}`, new(ServicesReply), true},
	} {
		if err := json.Unmarshal([]byte(c.data), c.value); (err == nil) != c.ok {
			t.Errorf("%s: %v", c.name, err)
		}
	}
}

// statusWith es un estado válido del residente con la extensión dada.
func statusWith(extension string) string {
	base := `{"version":2,"updated_ms":5,"profiles":[],"progress":"","running":false`
	if extension != "" {
		base += `,"extension":` + extension
	}
	return base + "}"
}

func TestLauncherStatusExtension(t *testing.T) {
	event := func(seq, kind string) string { return `{"seq":"` + seq + `","kind":` + kind + `}` }
	started := func(seq string) string { return event(seq, `{"kind":"started","run":"`+seq+`"}`) }
	extension := func(capabilities, first, events, rest string) string {
		return `{"instance":"` + hex64 + `","capabilities":[` + capabilities + `],"first_retained_seq":"` +
			first + `","events":[` + events + `]` + rest + `}`
	}
	scope := func(run string) string {
		return `{"run":"` + run + `","revision":"` + hex64 + `","account":"` + hex64 + `"}`
	}
	question := func(run string) string {
		return `{"decision":"1","run":"` + run + `","revision":"` + hex64 + `","account":"` + hex64 + `"}`
	}
	results := func(run, outcome, steps string) string {
		return `{"run":"` + run + `","profile":"p","revision":"` + hex64 + `","account":"` + hex64 +
			`","mode":"profile","outcome":` + outcome + `,"retry_failed":false,"steps":[` + steps + `]}`
	}
	step := func(index, state string) string { return `{"index":` + index + `,"state":"` + state + `"}` }
	owned := func(profiles string) string {
		return `{"kind":"known","revision":"` + hex64 + `","profiles":[` + profiles + `]}`
	}
	profile := `{"profile":"a","owned_live":true}`
	many := make([]string, 33)
	for i := range many {
		many[i] = started(string(rune('1' + i)))
		if i >= 9 {
			many[i] = started(string([]byte{byte('0' + (i+1)/10), byte('0' + (i+1)%10)}))
		}
	}
	all := `"checked-control","checked-answer","step-results-retry","live-profile-ownership"`
	for _, c := range []struct {
		name, extension string
		keep            bool
	}{
		{"mínima", extension(`"typed-terminal"`, "1", "", ""), true},
		{"completa", extension(all, "1", started("1"), `,"active":`+scope("1")+`,"question":`+question("1")+
			`,"results":`+results("1", "null", step("0", "pending"))+`,"ownership":`+owned(profile)), true},
		{"nulos", extension("", "1", "", `,"active":null,"question":null,"results":null,"ownership":null`), true},
		{"clave repetida", extension("", "9", "", `,"first_retained_seq":"1"`), true},
		{"capacidad futura", extension(`"mañana"`, "1", "", ""), true},
		{"nula", "null", false},
		{"texto", `"mañana"`, false},
		{"campo futuro", extension("", "1", "", `,"tomorrow":1`), false},
		{"residente corto", strings.Replace(extension("", "1", "", ""), hex64, hex32, 1), false},
		{"evento futuro", extension("", "1", event("1", `{"kind":"tomorrow"}`), ""), false},
		{"primera sin eventos", extension("", "2", "", ""), false},
		{"primera distinta", extension("", "1", started("2"), ""), false},
		{"hueco", extension("", "1", started("1")+","+started("3"), ""), false},
		{"run futura", extension("", "1", event("1", `{"kind":"started","run":"2"}`), ""), false},
		{"demasiados eventos", extension("", "1", strings.Join(many, ","), ""), false},
		{"demasiadas capacidades", extension(strings.Repeat(`"typed-terminal",`, 32)+`"typed-terminal"`, "1", "", ""), false},
		{"retirada sin capacidad", extension("", "1", event("1", `{"kind":"removal-received","request":"`+hex32+`","receipt":{"kind":"accepted"}}`), ""), false},
		{"orden futura", extension("", "1", event("1", `{"kind":"order-received","request":"`+hex32+`","receipt":{"kind":"accepted","run":"2"}}`), ""), false},
		{"recibo rechazado", extension("", "1", event("1", `{"kind":"received","request":"`+hex32+`","receipt":{"kind":"rejected","reason":"busy"}}`), ""), true},
		{"activa sin capacidad", extension("", "1", started("1"), `,"active":`+scope("1")), false},
		{"activa sin evento", extension(all, "1", "", `,"active":`+scope("1")), false},
		{"pregunta sin capacidad", extension("", "1", started("1"), `,"question":`+question("1")), false},
		{"pregunta de otra run", extension(all, "1", started("1")+","+started("2"), `,"active":`+scope("1")+`,"question":`+question("2")), false},
		{"resultados sin capacidad", extension("", "1", started("1"), `,"results":`+results("1", "null", step("0", "ready"))), false},
		{"resultados sin pasos", extension(all, "1", started("1"), `,"results":`+results("1", "null", "")), false},
		{"resultados desordenados", extension(all, "1", started("1"), `,"results":`+results("1", "null", step("1", "ready"))), false},
		{"terminada con pendiente", extension(all, "1", started("1"), `,"results":`+results("1", `{"kind":"cancelled","reason":"user"}`, step("0", "pending"))), false},
		{"completada con fallo", extension(all, "1", started("1"), `,"results":`+results("1", `{"kind":"completed"}`, step("0", "failed"))), false},
		{"completada", extension(all, "1", started("1"), `,"results":`+results("1", `{"kind":"completed"}`, step("0", "ready")+","+step("1", "not-selected"))), true},
		{"resultados de otra activa", extension(all, "1", started("1")+","+started("2"), `,"active":`+scope("2")+`,"results":`+results("1", "null", step("0", "ready"))), false},
		{"propiedad sin capacidad", extension("", "1", "", `,"ownership":`+owned(profile)), false},
		{"propiedad repetida", extension(all, "1", "", `,"ownership":`+owned(profile+","+profile)), false},
	} {
		var status LauncherStatus
		if err := json.Unmarshal([]byte(statusWith(c.extension)), &status); err != nil {
			t.Errorf("%s: el estado se pierde: %v", c.name, err)
		} else if (status.Extension != nil) != c.keep {
			t.Errorf("%s: extensión %+v", c.name, status.Extension)
		}
	}
}

func TestLauncherStatusRejected(t *testing.T) {
	for name, data := range map[string]string{
		"sin versión":        `{"updated_ms":5,"profiles":[],"progress":"","running":false}`,
		"perfiles nulos":     `{"version":2,"updated_ms":5,"profiles":null,"progress":"","running":false}`,
		"registro a medias":  `{"version":2,"updated_ms":5,"profiles":[{"profile":"a"}],"progress":"","running":false}`,
		"decisión a medias":  `{"version":2,"updated_ms":5,"profiles":[],"progress":"","running":false,"decision":{"id":1}}`,
		"campo repetido":     `{"version":2,"version":2,"updated_ms":5,"profiles":[],"progress":"","running":false}`,
		"extensión repetida": statusWith(`null,"extension":null`),
		"número imposible":   statusWith(`{"x":1e400}`),
		"anidada sin fin":    statusWith(strings.Repeat("[", 200) + strings.Repeat("]", 200)),
	} {
		var status LauncherStatus
		if json.Unmarshal([]byte(data), &status) == nil {
			t.Errorf("%s: aceptado", name)
		}
	}
}

func TestLauncherStatusBytes(t *testing.T) {
	status := LauncherStatus{Version: LauncherVersion, Extension: &ExecutionStatus{
		Instance: ResidentInstance(hex64), FirstRetainedSeq: 1}}
	data, err := LauncherStatusBytes(&status)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"version":2,"updated_ms":0,"profiles":[],"startup_profile":null,"error":null,"progress":"","running":false,"decision":null,"extension":{"instance":"` +
		hex64 + `","capabilities":[],"first_retained_seq":"1","events":[]}}`
	if string(data) != want {
		t.Fatalf("estado: %s", data)
	}
	status.Progress = strings.Repeat("x", MaxStatusBytes-200)
	data, err = LauncherStatusBytes(&status)
	if err != nil || strings.Contains(string(data), "extension") || status.Extension == nil {
		t.Fatalf("la extensión que no cabe se omite sin tocar el original: %v", err)
	}
	status.Extension = nil
	again, err := jsonx.Marshal(status)
	if err != nil || string(again) != string(data) {
		t.Fatalf("recorte: %v", err)
	}
}

// serde rechaza lo que encoding/json deja pasar sin decir nada.
func TestSerdeStrictness(t *testing.T) {
	var reject RejectMessage
	for name, data := range map[string]string{"alto suelto": `{"reason":"\ud800"}`, "bajo suelto": `{"reason":"\udc00"}`, "par roto": `{"reason":"\ud800\u0041"}`} {
		if unmarshalWire([]byte(data), &reject) == nil {
			t.Errorf("%s: aceptado", name)
		}
	}
	for _, data := range []string{`{"reason":"\ud83d\ude00"}`, `{"reason":"\\ud800"}`} {
		if err := unmarshalWire([]byte(data), &reject); err != nil {
			t.Errorf("%s: %v", data, err)
		}
	}
	var feed SessionAlertsFeed
	if unmarshalWire([]byte(`{"version":1,"updatedAtMs":1,"events":[null]}`), &feed) == nil {
		t.Error("elemento nulo de una lista: aceptado")
	}
	var list struct {
		Names []string `json:"names"`
	}
	if decodeObject([]byte(`{"names":["a",null]}`), &list, true) == nil {
		t.Error("texto nulo en una lista: aceptado")
	}
}
