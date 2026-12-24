package planreserve

import (
	"encoding/csv"
	"encoding/json"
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
		{"Spa Francorchamp", "Circuit de Spa-Francorchamps", false}, {"", "", false}, {"日本", "鈴鹿", false},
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
	plans := []Plan{{Track: "Spa", Class: "GT3", FuelLaps: 1, AcceptedAt: "2026-12-24T12:00:00Z"}, {Track: "Spa", Class: "LMGT3", FuelLaps: 2}, {Track: "Fuji", Class: "GT3", FuelLaps: 3}}
	back, err := Parse(Marshal(plans))
	if err != nil || len(back) != 3 || back[0] != plans[0] {
		t.Fatal(back, err)
	}
	if p, ok := Find(back, "Circuit de Spa-Francorchamps", "GT3"); !ok || p.FuelLaps != 1 {
		t.Fatalf("manda el primero: %+v", p)
	}
	if p, ok := Find(back, "Fuji Speedway", "Hyper"); ok {
		t.Fatalf("otra clase: %+v", p)
	}
	if Marshal(nil) != nil {
		t.Fatal("sin planes no hay archivo")
	}
	many, _ := json.Marshal(document{version, make([]Plan, maxPlans+1)})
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
