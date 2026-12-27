package reportv2

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"

	"vantare/core/internal/jsonx"
)

func TestWireFixturesMatch(t *testing.T) {
	const simple, triage = "18960000-0000-4000-8000-000000000091", "18960000-0000-4000-8000-000000000092"
	const removed = "[contenido retirado por privacidad]"
	for name, build := range map[string]func() (any, error){
		"native-report-v2-simple.json": func() (any, error) {
			return Build(simple, "master", "Informe simple", "Descripción de prueba", KeyFromID(simple), nil, nil, nil)
		},
		"native-report-v2-triage.json": func() (any, error) {
			context := map[string]any{"app_version": "1.2.3", "app_channel": "testers", "game": "none", "system": map[string]any{},
				"consent": map[string]any{"version": "triage-v2", "items": []any{}, "accepted_at": "2026-10-13T00:00:00Z"}}
			return Build(triage, "testers", removed, removed, KeyFromID(triage), context, []any{}, nil)
		},
	} {
		dto, err := build()
		if err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile("../../../../../supabase/tests/fixtures/" + name)
		if err != nil {
			t.Fatal(err)
		}
		wire, _ := jsonx.Marshal(dto)
		var got, want any
		json.Unmarshal(wire, &got)
		json.Unmarshal(data, &want)
		if !reflect.DeepEqual(got, want) {
			t.Error(name, string(wire))
		}
	}
}

func TestDiagnosticIDIsStable(t *testing.T) {
	key := "draft_" + "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	id, err := IDFromKey(key)
	if err != nil || !ValidID(id) || id != "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa" {
		t.Fatal(id, err)
	}
	if _, err := IDFromKey("draft_invalid"); err == nil {
		t.Fatal("clave")
	}
}
