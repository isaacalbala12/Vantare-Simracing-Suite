package analysis

import (
	"encoding/json"
	"strings"
	"testing"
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
				if decodeSeriesRows([]byte("["+string(raw)+"]"), &laps) == nil {
					t.Fatalf("%s se aceptó con %s", key, wrong)
				}
			}
		})
	}
	for _, counter := range []string{"reliable", "estimated", "stale", "unavailable"} {
		t.Run(counter, func(t *testing.T) {
			raw := "[" + strings.ReplaceAll(lapJSON(0, 1, "null"), `"`+counter+`":`, `"`+strings.ToUpper(counter)+`":`) + "]"
			var laps []Lap
			if decodeSeriesRows([]byte(raw), &laps) == nil {
				t.Fatal("contador ausente aceptado")
			}
		})
	}
	var laps []Lap
	raw := `[{"future":1,` + strings.Replace(lapJSON(0, 1, "null")[1:], `"first_elapsed_s":0,`, "", 1) + "]"
	if err := decodeSeriesRows([]byte(raw), &laps); err != nil || len(laps) != 1 || laps[0].FirstElapsedS != nil {
		t.Fatalf("campo opcional ausente o desconocido rechazado: %v", err)
	}
}
