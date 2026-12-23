package ipc

// Reglas de services_protocol y engineer_control comprobadas contra Rust.

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"vantare/core/internal/jsonx"
)

// Un Vec de Rust vacío se escribe [], nunca null: el lector estricto lo rechaza.
func TestEmptyListsAreNeverNull(t *testing.T) {
	for _, value := range []any{
		ReportDraft{}, ReportPreview{}, RoadmapDocument{}, Participation{}, TriageSelection{},
		TriagePacket{Context: json.RawMessage("null")}, DeliveryStatus{}, VoiceStatus{}, SessionAlertsFeed{},
		LauncherStatus{}, Decision{}, ExecutionStatus{}, RunResults{}, Layout{},
		ServicesReply{Result: ServicesReplyDraft, Draft: &ReportDraft{}},
	} {
		data, err := jsonx.Marshal(value)
		if err != nil {
			t.Errorf("%T: %v", value, err)
		}
		for _, list := range []string{"screenshots", "items", "questionnaires", "contributions", "attachments",
			"history", "cached_voices", "events", "profiles", "actions", "capabilities", "steps", "instances"} {
			if bytes.Contains(data, []byte(`"`+list+`":null`)) {
				t.Errorf("%T escribe null en %s: %s", value, list, data)
			}
		}
	}
}

func servicesFrame(body string) *bytes.Reader {
	return bytes.NewReader(append(binary.LittleEndian.AppendUint32(nil, uint32(len(body))), body...))
}

// Rust lee las tramas de servicios como Value: en una clave repetida gana la
// última, y el anidamiento y el rango de los números tienen tope.
func TestServicesFramesAreReadAsSerdeValue(t *testing.T) {
	read := func(body string) (ServicesRequest, error) { return ServicesRead[ServicesRequest](servicesFrame(body)) }
	got, err := read(`{"version":1,"version":21,"sequence":1,"nonce":"n","command":{"command":"Probe","command":"Status"}}`)
	if err != nil || got.Version != 21 || got.Command.Command != ServicesCommandStatus {
		t.Fatalf("repetidas: %+v %v", got, err)
	}
	deep := strings.Repeat("[", 128) + strings.Repeat("]", 128)
	for _, context := range []string{deep, `{"n":1e400}`} {
		body := `{"version":21,"sequence":1,"reply":{"result":"TriagePreview","preview":{"id":"i","channel":"c","packet":{"id":"i","title":"t","body":"b","context":` + context + `,"attachments":[]}}}}`
		if _, err := ServicesRead[ServicesResponse](servicesFrame(body)); err == nil {
			t.Errorf("aceptado %.20s", context)
		}
	}
}

// Selection es un BTreeSet: sin repetidos y en el orden de sus variantes.
func TestTriageSelectionIsASet(t *testing.T) {
	var command ServicesCommand
	data := `{"command":"TriagePrepare","title":"t","body":"b","consent":true,"selection":{"items":["posthog_session","system","app_log","system"]}}`
	if err := json.Unmarshal([]byte(data), &command); err != nil {
		t.Fatal(err)
	}
	want := []TriageItem{TriageItemSystem, TriageItemAppLog, TriageItemPosthogSession}
	if !slices.Equal(command.Selection.Items, want) {
		t.Fatal(command.Selection.Items)
	}
}

// PilotProfile aplana lo desconocido en un mapa: ahí gana la última copia; un
// campo conocido repetido es un error.
func TestPilotProfileExtensions(t *testing.T) {
	var profile PilotProfile
	if err := json.Unmarshal([]byte(`{"team":1,"team":2,"country":"ES"}`), &profile); err != nil || string(profile.Extensions["team"]) != "2" {
		t.Fatal(profile.Extensions, err)
	}
	if json.Unmarshal([]byte(`{"country":"ES","country":"ES"}`), &profile) == nil {
		t.Fatal("campo conocido repetido")
	}
}

func TestEngineerSettingsAreReadAsSerdeValue(t *testing.T) {
	const families = `"families":{"fuel":true,"flags":true,"pitstops":true,"laps":true}`
	var settings EngineerSettings
	if err := json.Unmarshal([]byte(`{"version":1,"enabled":true,"enabled":false,"locale":"es","voice":false,`+families+`}`), &settings); err != nil || settings.Enabled {
		t.Fatal(settings, err)
	}
	for _, bad := range []string{
		`{"version":1,"enabled":true,"locale":"es",` + families + `}`,
		`{"version":1,"enabled":true,"locale":"es","voice":false,"volume":1,` + families + `}`,
		`{"version":1,"enabled":null,"locale":"es","voice":false,` + families + `}`,
		`{"version":1,"enabled":true,"locale":"es","voice":false,"families":{"fuel":true,"flags":true,"pitstops":true}}`,
		`{"version":1,"enabled":true,"locale":"es","voice":false,"families":{"fuel":true,"flags":true,"pitstops":true,"laps":true,"tyres":true}}`,
	} {
		if json.Unmarshal([]byte(bad), &settings) == nil {
			t.Errorf("aceptado %s", bad)
		}
	}
}
