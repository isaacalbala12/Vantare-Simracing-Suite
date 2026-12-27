package analysis

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"vantare/core/internal/jsonx"
)

func TestRequiredSeriesFields(t *testing.T) {
	for _, key := range []string{"epoch", "session", "car", "lap", "first_chunk", "sealed", "gap", "samples", "speed", "throttle", "brake"} {
		t.Run(key, func(t *testing.T) {
			var lap map[string]json.RawMessage
			if err := json.Unmarshal([]byte(lapJSON(0, 1, "null")), &lap); err != nil {
				t.Fatal(err)
			}
			for _, wrong := range []json.RawMessage{nil, json.RawMessage("null")} {
				if wrong == nil {
					delete(lap, key)
				} else {
					lap[key] = wrong
				}
				raw, err := json.Marshal(lap)
				if err != nil {
					t.Fatal(err)
				}
				var laps []Lap
				if jsonx.Unmarshal([]byte("["+string(raw)+"]"), &laps) == nil {
					t.Fatalf("%s se aceptó con %s", key, wrong)
				}
			}
		})
	}
	for _, counter := range []string{"reliable", "estimated", "stale", "unavailable"} {
		t.Run(counter, func(t *testing.T) {
			raw := "[" + strings.ReplaceAll(lapJSON(0, 1, "null"), `"`+counter+`":`, `"`+strings.ToUpper(counter)+`":`) + "]"
			var laps []Lap
			if jsonx.Unmarshal([]byte(raw), &laps) == nil {
				t.Fatal("contador ausente aceptado")
			}
		})
	}
	var laps []Lap
	raw := `[{"future":1,` + strings.Replace(lapJSON(0, 1, "null")[1:], `"first_elapsed_s":0,`, "", 1) + "]"
	if err := jsonx.Unmarshal([]byte(raw), &laps); err != nil || len(laps) != 1 || laps[0].FirstElapsedS != nil {
		t.Fatalf("campo opcional ausente o desconocido rechazado: %v", err)
	}
}

// serde exige todo lo que no es Option: aquí lo dice una etiqueta por campo.
func TestEverythingThatIsNotOptionalIsRequired(t *testing.T) {
	for _, v := range []any{Signal{}, Lap{}, chunk{}, coreStatus{}, RecordingLimits{}, LastPrune{}, PruneItem{}} {
		for _, f := range reflect.VisibleFields(reflect.TypeOf(v)) {
			if f.Type.Kind() != reflect.Pointer && f.Tag.Get("required") != "true" {
				t.Errorf("%T.%s", v, f.Name)
			}
		}
	}
}
