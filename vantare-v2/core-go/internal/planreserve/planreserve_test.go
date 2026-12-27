package planreserve

import (
	"encoding/csv"
	"encoding/json"
	"math"
	"os"
	"strings"
	"testing"
)

// Los circuitos y trazados de las sesiones reales: cada uno casa consigo mismo y
// con ningún otro trazado.
func TestRealTracksAreNotConfused(t *testing.T) {
	file, err := os.Open("../../../docs/strategy-planner/evidence/isa-694-spike/inventario-sesiones.csv")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	rows, err := csv.NewReader(file).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	layouts, classes := map[string]bool{}, map[string]bool{}
	for _, row := range rows[1:] {
		layouts[row[3]], classes[row[5]] = true, true
	}
	if len(layouts) != 23 || len(classes) != 5 {
		t.Fatalf("%d trazados y %d clases", len(layouts), len(classes))
	}
	for a := range layouts {
		for b := range layouts {
			if SameTrack(a, b) != (a == b) {
				t.Errorf("%q y %q", a, b)
			}
		}
	}
	for a := range classes {
		for b := range classes {
			if SameClass(a, b) != (a == b) {
				t.Errorf("%q y %q", a, b)
			}
		}
	}
}

const spa = "Circuit de Spa-Francorchamps"

func TestNamesFromTheHub(t *testing.T) {
	for _, tc := range []struct {
		hub, lmu string
		want     bool
	}{
		{"Spa", "Circuit de Spa-Francorchamps", true}, {"spa ", "Circuit de Spa-Francorchamps Endurance", false},
		{"fuji", "Fuji Speedway", true}, {"Fuji", "Fuji Speedway Classic", false}, {"Fuji (Classic)", "Fuji Speedway Classic", true},
		{"Le Mans", "Circuit de la Sarthe", true}, {"Le Mans", "Circuit de la Sarthe Mulsanne", false},
		{"Interlagos", "Autódromo José Carlos Pace", true}, {"autodromo jose carlos pace", "Autódromo José Carlos Pace", true},
		{"COTA (National)", "COTA National Circuit", true}, {"COTA", "COTA National Circuit", false},
		{"Bahrain", "Bahrain Outer Circuit", false}, {"Silverstone", "Silverstone International Circuit", false},
		{"Silverstone International Circuit", "Silverstone International Circuit", true},
		{"Spa Francorchamp", "Circuit de Spa-Francorchamps", false}, {"Silverstone (ELMS)", "Silverstone Grand Prix Circuit - ELMS", true}, {"Daytona International Speedway", "Daytona International Speedway Road Course", true},
		{"", "", false}, {"日本", "鈴鹿", false},
	} {
		if SameTrack(tc.hub, tc.lmu) != tc.want {
			t.Errorf("%q y %q", tc.hub, tc.lmu)
		}
	}
	for _, tc := range []struct {
		hub, lmu string
		want     bool
	}{{"LMGT3", "GT3", true}, {"Hypercar", "Hyper", true}, {"GT3", "GTE", false}, {"LMP2", "LMP2_ELMS", false}, {"LMP2 (ELMS)", "LMP2_ELMS", true}, {"", "GT3", false}} {
		if SameClass(tc.hub, tc.lmu) != tc.want {
			t.Errorf("%q y %q", tc.hub, tc.lmu)
		}
	}
}

func TestFile(t *testing.T) {
	plans := []Plan{{Track: "Spa", Class: "GT3", FuelLaps: 1, RaceLaps: 30, RaceMinutes: 60, AcceptedAt: "2026-12-24T12:00:00Z"}, {Track: "Spa", Class: "LMGT3", FuelLaps: 2, RaceLaps: 150, RaceMinutes: 360}, {Track: "Fuji", Class: "GT3", FuelLaps: 3, RaceLaps: 9}}
	back, err := Parse(Marshal(plans, "ana"))
	if err != nil || len(back) != 3 || back[0] != plans[0] {
		t.Fatal(back, err)
	}
	for name, tc := range map[string]struct {
		race   Race
		laps   float64
		length bool
	}{
		"por vueltas":           {Race{spa, "GT3", 30, 0}, 1, false},
		"un 10 % más":           {Race{spa, "GT3", 33, 0}, 1, false},
		"más del 10 %":          {Race{spa, "GT3", 34, 0}, 0, true},
		"la de seis horas":      {Race{spa, "GT3", 0, 361}, 2, false},
		"una hora y formación":  {Race{spa, "GT3", 0, 62}, 1, false},
		"dos horas":             {Race{spa, "GT3", 0, 120}, 0, true},
		"los dos límites":       {Race{spa, "GT3", 500, 60}, 1, false},
		"corta, una vuelta más": {Race{"Fuji Speedway", "GT3", 10, 0}, 3, false},
		"plan sin minutos":      {Race{"Fuji Speedway", "GT3", 0, 1}, 0, true},
		"otra clase":            {Race{"Fuji Speedway", "Hyper", 9, 0}, 0, false},
		"sin duración":          {Race{spa, "GT3", 0, 0}, 0, true},
	} {
		if p, ok, length := Find(back, tc.race); p.FuelLaps != tc.laps || ok != (tc.laps > 0) || length != tc.length {
			t.Errorf("%s: %+v %v %v", name, p, ok, length)
		}
	}
	if data := Marshal(plans, "ana"); !Foreign(data, "berta") || Foreign(data, "ana") || Foreign(Marshal(plans, ""), "berta") || Foreign([]byte("{"), "berta") {
		t.Error("de quién es")
	}
	if Marshal(nil, "") != nil {
		t.Fatal("sin planes no hay archivo")
	}
	many, _ := json.Marshal(document{version, "", make([]Plan, maxPlans+1)})
	for name, bad := range map[string]string{
		"vacío": "", "cortado": `{"version":1,"plans":[{"track":"Spa"`, "otra versión": `{"version":2,"plans":"x"}`, "sin versión": `{"plans":[]}`,
		"negativa": `{"version":1,"plans":[{"fuelLaps":-1}]}`, "energía imposible": `{"version":1,"plans":[{"energyLaps":1e9}]}`,
		"texto": `{"version":1,"plans":[{"fuelLaps":"1"}]}`, "muchos": string(many),
	} {
		if plans, err := Parse([]byte(bad)); err == nil || plans != nil {
			t.Errorf("%s: %+v", name, plans)
		}
	}
	if _, err := Parse([]byte(`{"version":2}`)); !strings.Contains(err.Error(), "versión 2") {
		t.Error(err)
	}
}

// Un plan que no vale no deja sin reserva a los demás.
func TestR14UnPlanMaloNoLosQuitaTodos(t *testing.T) {
	good := Plan{Track: "Spa", Class: "GT3", FuelLaps: 1, RaceLaps: 30}
	for name, bad := range map[string]Plan{
		"reserva de 1001 vueltas": {Track: "Monza", Class: "GT3", FuelLaps: 1001},
		"nombres larguísimos":     {Track: strings.Repeat("x", Limit), Class: "GT3"},
		"minutos infinitos":       {Track: "Monza", Class: "GT3", RaceMinutes: math.Inf(1)},
	} {
		plans, err := Parse(Marshal([]Plan{bad, good}, ""))
		if len(plans) != 1 || plans[0] != good {
			t.Errorf("%s: %+v %v", name, plans, err)
		}
	}
}
