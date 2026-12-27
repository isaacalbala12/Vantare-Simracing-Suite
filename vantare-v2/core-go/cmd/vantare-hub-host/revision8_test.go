//go:build windows

package main

// Revisión 8 de #3049: pruebas que HOY FALLAN en la junta entre el Hub y el
// puente. Cada una exige lo que la persona espera.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"vantare/core/internal/hubhost"
	"vantare/core/internal/hubhost/module"
	engine "vantare/core/internal/launcher"
)

type revision8Reply struct {
	Kind   string
	Error  struct{ Kind string }
	Result struct{ Value json.RawMessage }
}

func (d *desk) ask8(id int, request string) revision8Reply {
	d.t.Helper()
	raw := d.send(fmt.Sprintf(`{"kind":"request","id":%d,"request":%s}`, id, request))
	var out revision8Reply
	if err := json.NewDecoder(strings.NewReader(raw)).Decode(&out); err != nil {
		d.t.Fatal(raw, err)
	}
	return out
}

// La persona está editando una copia de un perfil del Lanzador y el supervisor
// relanza el núcleo. La generación cambia; la persona, no (Status.Person). El
// Lanzador aún mira la generación, tira la copia preparada y el guardado se
// rechaza; la interfaz no deja repetirlo (ProfileEditor.tsx, readInvalid).
func TestRevision8CoreRestartKeepsThePreparedProfileCopy(t *testing.T) {
	for _, restart := range []bool{false, true} { // false es el control
		dir := t.TempDir()
		for _, name := range []string{"VANTARE_NATIVE_DATA_ROOT", "LOCALAPPDATA", "APPDATA"} {
			t.Setenv(name, dir)
		}
		program, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		document := engine.DefaultDocument()
		app, err := document.AddApp("Mi programa", program)
		if err != nil {
			t.Fatal(err)
		}
		profile := engine.NewProfile("qa", "Carrera")
		profile.Steps = []engine.Step{{AppID: app}}
		document.Profiles = engine.List[engine.Profile]{profile}
		data, err := document.Bytes()
		if err != nil {
			t.Fatal(err)
		}
		env := module.Env{DataDir: dir, Layout: filepath.Join(dir, "layout.json"), Launcher: filepath.Join(dir, "launcher.json"),
			Engineer: filepath.Join(dir, "engineer.json"), Recordings: filepath.Join(dir, "recordings")}
		if err := os.WriteFile(env.Launcher, data, 0o600); err != nil {
			t.Fatal(err)
		}
		a, err := assemble(hubhost.Args{Pipe: "vantare-test-" + filepath.Base(dir), Env: env}, dir, "development", nil)
		if err != nil {
			t.Fatal(err)
		}
		generation := qaAccount
		core := &movableCore{generation: &generation, person: "persona-a"}
		out := &bytes.Buffer{}
		session, err := hubhost.NewSession(hubhost.Options{Core: core, Out: out, Modules: a.Modules})
		if err != nil {
			t.Fatal(err)
		}
		d := &desk{t, session, core, out}
		d.send(`{"kind":"hello","version":74}`)

		var view struct {
			Revision string
			Scanning bool
		}
		for i := 0; ; i++ {
			if err := json.Unmarshal(d.ask8(10+i, `{"method":"launcher.catalog"}`).Result.Value, &view); err != nil {
				t.Fatal(err)
			}
			if !view.Scanning {
				break
			}
			if i > 1500 {
				t.Fatal("no acaba la búsqueda de programas")
			}
			time.Sleep(20 * time.Millisecond)
		}
		var prepared struct {
			BaseRevision string
			Draft        json.RawMessage
		}
		got := d.ask8(5001, fmt.Sprintf(`{"method":"launcher.profile.prepareDuplicate","id":"qa","baseRevision":%q}`, view.Revision))
		if err := json.Unmarshal(got.Result.Value, &prepared); err != nil {
			t.Fatal(got, err)
		}
		if restart {
			core.generation = nil
			d.tick()
			again := strings.Repeat("b", 64)
			core.generation = &again
			d.tick()
		}
		got = d.ask8(5002, fmt.Sprintf(`{"method":"launcher.profile.save","draft":%s,"baseRevision":%q}`, prepared.Draft, prepared.BaseRevision))
		if got.Kind != "response" {
			t.Errorf("núcleo relanzado=%v: la copia ya no se puede guardar: %s", restart, got.Error.Kind)
		}
		session.Close()
		a.Core.Close()
	}
}

// Un coche sin energía virtual: la persona deja «Energía virtual por vuelta» en
// 0, como viene, y pone 100 % de capacidad. El formulario lo acepta y el cálculo
// dice solo «Algo falló», sin señalar el dato.
func TestRevision8ZeroEnergyUseNamesTheField(t *testing.T) {
	d := newDesk(t)
	d.draft()
	var view struct {
		Revision, ActiveEventID, ActiveStrategyID string
		Form                                      struct{ Fields json.RawMessage }
		Plan                                      struct {
			State, Error string
			ErrorField   *string
		}
	}
	read := func(id int, request string) {
		t.Helper()
		got := d.ask8(id, request)
		if err := json.Unmarshal(got.Result.Value, &view); err != nil {
			t.Fatal(got, err)
		}
	}
	read(10, `{"method":"strategy.view"}`)
	read(11, fmt.Sprintf(`{"method":"strategy.compute","eventId":%q,"strategyId":%q,"revision":%q,"form":{"fields":%s,"inputs":{`+
		`"basePaceSeconds":"90.472","fuelPerLapLiters":"1.83","raceLaps":"20","veCapacityPercent":"100","vePerLapPercent":"0",`+
		`"tyreLifeLaps":"0","degradationSeconds":"0","refuelRate":"4","veRate":"2.5","tyreServiceSeconds":"0","formationSeconds":"0",`+
		`"fuelStep":"1","veStep":"1","reserveLaps":"0","serviceMode":"parallel"}}}`,
		view.ActiveEventID, view.ActiveStrategyID, view.Revision, view.Form.Fields))
	for i := 0; i < 1000 && view.Plan.State == "calculating"; i++ {
		time.Sleep(10 * time.Millisecond)
		read(12+i, `{"method":"strategy.view"}`)
	}
	if view.Plan.State == "error" && view.Plan.ErrorField == nil {
		t.Errorf("el cálculo no dice qué dato está mal: error %q sin campo", view.Plan.Error)
	}
}
