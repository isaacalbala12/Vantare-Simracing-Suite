package ipc

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"vantare/core/internal/jsonx"
)

// Los tipos con deny_unknown_fields se leen de las fuentes de Rust: uno nuevo
// sin su pareja aquí hace caer la prueba.
func rustStrictTypes(t *testing.T) []string {
	t.Helper()
	root := "../../../native/ipc/src"
	declaration := regexp.MustCompile(`(?m)^\s*(?:pub(?:\([a-z]+\))? )?(?:struct|enum) (\w+)`)
	var out []string
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || filepath.Ext(path) != ".rs" {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		relative, _ := filepath.Rel(root, path)
		parts := strings.Split(string(data), "deny_unknown_fields")
		for _, after := range parts[1:] {
			if name := declaration.FindStringSubmatch(after); name != nil {
				out = append(out, filepath.ToSlash(relative)+":"+name[1])
			}
		}
		return nil
	})
	if err != nil || len(out) == 0 {
		t.Fatal(len(out), err)
	}
	return out
}

func of[T any]() reflect.Type { return reflect.TypeFor[T]() }

var rustPairs = map[string]reflect.Type{
	"account_session.rs:AccountObservation":                  of[AccountObservation](),
	"account_session.rs:ControlResponse":                     of[AccountControlResponse](),
	"control.rs:Policy":                                      of[Policy](),
	"control.rs:AccessState":                                 of[AccessState](),
	"control.rs:CoreLink":                                    of[CoreLink](),
	"control.rs:Bootstrap":                                   of[Bootstrap](),
	"control.rs:Command":                                     of[ControlCommand](),
	"control.rs:Request":                                     of[ControlRequest](),
	"control.rs:Response":                                    of[ControlResponse](),
	"launcher/answer.rs:QuestionScope":                       of[QuestionScope](),
	"launcher/answer.rs:AnswerChecked":                       of[AnswerChecked](),
	"launcher/answer.rs:ReviewProof":                         of[ReviewProof](),
	"launcher/answer.rs:OrderReceipt":                        of[OrderReceipt](),
	"launcher/checked.rs:LaunchChecked":                      of[LaunchChecked](),
	"launcher/checked.rs:LaunchReceipt":                      of[LaunchReceipt](),
	"launcher/control.rs:RunScope":                           of[RunScope](),
	"launcher/control.rs:CancelChecked":                      of[CancelChecked](),
	"launcher/control.rs:RehearseChecked":                    of[RehearseChecked](),
	"launcher/execution.rs:ChainOutcome":                     of[ChainOutcome](),
	"launcher/execution.rs:EventKind":                        of[EventKind](),
	"launcher/execution.rs:ExecutionEvent":                   of[ExecutionEvent](),
	"launcher/execution.rs:ExecutionStatus":                  of[ExecutionStatus](),
	"launcher/ownership.rs:ProfileOwnership":                 of[ProfileOwnership](),
	"launcher/ownership.rs:Ownership":                        of[Ownership](),
	"launcher/ownership.rs:RemoveProfileChecked":             of[RemoveProfileChecked](),
	"launcher/ownership.rs:RemovalReceipt":                   of[RemovalReceipt](),
	"launcher/ownership.rs:RemovalOutcome":                   of[RemovalOutcome](),
	"launcher/results.rs:StepResult":                         of[StepResult](),
	"launcher/results.rs:RunResults":                         of[RunResults](),
	"launcher/results.rs:RetryChecked":                       of[RetryChecked](),
	"launcher/review.rs:Profile":                             of[reviewProfile](),
	"launcher/review.rs:Step":                                of[reviewStep](),
	"layout.rs:CanvasResolution":                             of[CanvasResolution](),
	"layout.rs:Layout":                                       of[Layout](),
	"layout.rs:Stored":                                       of[LayoutPreferences](),
	"layout.rs:Instance":                                     of[Instance](),
	"layout.rs:StrictLayout":                                 of[Layout](),
	"services_protocol/pilot_document.rs:PilotPhoto":         of[PilotPhoto](),
	"services_protocol/pilot_document.rs:PilotState":         of[PilotState](),
	"services_protocol/report_document.rs:ReportV2":          of[ReportV2](),
	"services_protocol/report_document.rs:Fields":            of[ReportFields](),
	"services_protocol/report_document.rs:Draft":             of[ReportDraft](),
	"services_protocol/report_document.rs:ScreenshotPreview": of[ScreenshotPreview](),
	"services_protocol/report_document.rs:Preview":           of[ReportPreview](),
	"services_protocol/report_document.rs:Receipt":           of[ReportReceipt](),
	"services_protocol/roadmap_document.rs:Localized":        of[RoadmapLocalized](),
	"services_protocol/roadmap_document.rs:Item":             of[RoadmapItem](),
	"services_protocol/roadmap_document.rs:Document":         of[RoadmapDocument](),
	"services_protocol/roadmap_document.rs:Publication":      of[RoadmapPublication](),
	"services_protocol/testing_document.rs:Participation":    of[Participation](),
	"services_protocol/testing_document.rs:Questionnaire":    of[Questionnaire](),
	"services_protocol/testing_document.rs:Contribution":     of[Contribution](),
	"services_protocol/triage_document.rs:Selection":         of[TriageSelection](),
	"services_protocol/triage_document.rs:Attachment":        of[TriageAttachment](),
	"services_protocol/triage_document.rs:Packet":            of[TriagePacket](),
	"services_protocol/triage_document.rs:Preview":           of[TriagePreview](),
	"services_protocol.rs:Command":                           of[ServicesCommand](),
	"services_protocol.rs:EmailAction":                       of[EmailAction](),
	"services_protocol.rs:SupervisorHello":                   of[SupervisorHello](),
	"services_protocol.rs:Request":                           of[ServicesRequest](),
	"services_protocol.rs:LicenseNotice":                     of[LicenseNotice](),
	"services_protocol.rs:Reply":                             of[ServicesReply](),
	"services_protocol.rs:AccountProfile":                    of[AccountProfile](),
	"services_protocol.rs:Response":                          of[ServicesResponse](),
	"session_alerts.rs:Feed":                                 of[SessionAlertsFeed](),
	"session_alerts.rs:Event":                                of[SessionAlertsEvent](),
}

// Las formas que no son un objeto corriente necesitan un ejemplo válido.
var strictSamples = map[reflect.Type]string{
	of[AccessState]():       `{"kind":"clock_behind","until_ms":1}`,
	of[ControlCommand]():    `{"command":"Install","credential":"c"}`,
	of[OrderReceipt]():      `{"kind":"accepted","run":"1"}`,
	of[LaunchReceipt]():     `{"kind":"accepted","run":"1"}`,
	of[ChainOutcome]():      `{"kind":"failed","reason":"internal"}`,
	of[EventKind]():         `{"kind":"started","run":"1"}`,
	of[Ownership]():         `{"kind":"known","revision":"` + strings.Repeat("a", 64) + `","profiles":[]}`,
	of[RemovalReceipt]():    `{"kind":"rejected","reason":"busy"}`,
	of[RemovalOutcome]():    `{"kind":"failed","reason":"busy"}`,
	of[LayoutPreferences](): `{"units":"metric","language":"es"}`,
	of[EmailAction]():       `{"action":"Verify","code":"1"}`,
	of[ServicesCommand]():   `{"command":"TriageSend","preview_id":"p"}`,
	of[LicenseNotice]():     `{"kind":"DeviceLimit","message":"m"}`,
	of[ServicesReply]():     `{"result":"Error","message":"m"}`,
}

// Se lee dentro de un contenedor tolerante: la severidad es del tipo, como en
// serde, y no de quien lo contiene.
func TestEveryRustStrictTypeRejectsUnknownFields(t *testing.T) {
	for _, name := range rustStrictTypes(t) {
		if name == "qa.rs:Tick" { // código solo de QA, sin versión Go
			continue
		}
		target, ok := rustPairs[name]
		if !ok {
			t.Error(name, "sin tipo Go en la prueba")
			continue
		}
		wrapper := reflect.StructOf([]reflect.StructField{{Name: "X", Type: target, Tag: `json:"x"`}})
		sample, sampled := strictSamples[target]
		if !sampled {
			sample = "{}"
		} else if err := decode([]byte(`{"x":`+sample+`}`), reflect.New(wrapper).Interface(), false); err != nil {
			t.Error(name, "ejemplo inválido:", err)
			continue
		}
		extended := strings.TrimSuffix(sample, "}") + `,"futuro":1}`
		if sample == "{}" {
			extended = `{"futuro":1}`
		}
		err := decode([]byte(`{"x":`+extended+`}`), reflect.New(wrapper).Interface(), false)
		if err == nil || !sampled && !strings.Contains(err.Error(), "futuro") {
			t.Error(name, "acepta un campo desconocido:", err)
		}
	}
}

// Lo mismo del lado de Go: toda estructura que se declare estricta lleva la marca.
func TestEveryStrictStructIsMarked(t *testing.T) {
	set := token.NewFileSet()
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	strict, marked, structs := []string{}, map[string]bool{}, map[string]bool{}
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(set, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(file, func(node ast.Node) bool {
			switch n := node.(type) {
			case *ast.TypeSpec:
				_, structs[n.Name.Name] = n.Type.(*ast.StructType)
			case *ast.FuncDecl:
				if n.Recv == nil {
					return false
				}
				receiver := n.Recv.List[0].Type
				if star, ok := receiver.(*ast.StarExpr); ok {
					receiver = star.X
				}
				ident, ok := receiver.(*ast.Ident)
				if !ok {
					return false
				}
				switch n.Name.Name {
				case "DenyUnknown":
					marked[ident.Name] = true
				case "UnmarshalJSON":
					ast.Inspect(n.Body, func(inner ast.Node) bool {
						if call, ok := inner.(*ast.CallExpr); ok {
							if f, ok := call.Fun.(*ast.Ident); ok && f.Name == "strictJSON" {
								strict = append(strict, ident.Name)
							}
						}
						return true
					})
				}
				return false
			}
			return true
		})
	}
	for _, name := range strict {
		if structs[name] && !marked[name] {
			t.Error(name, "usa strictJSON y no lleva DenyUnknown")
		}
	}
}

// El camino real del residente: cada orden comprobada, con un campo de más.
func TestCheckedLauncherOrdersRejectUnknownFields(t *testing.T) {
	revision, id := strings.Repeat("a", 64), RequestID(strings.Repeat("b", 32))
	instance, account := ResidentInstance(revision), AccountGeneration(revision)
	orders := map[string]LauncherRequest{
		"launch-v2":         {LaunchChecked: &LaunchChecked{Request: id, Instance: instance, Account: account, Profile: "p", Revision: revision}},
		"cancel-v1":         {CancelChecked: &CancelChecked{Request: id, Instance: instance, Account: account, Run: 1, Revision: revision}},
		"rehearse-v1":       {RehearseChecked: &RehearseChecked{Request: id, Instance: instance, Account: account, Profile: "p", Revision: revision}},
		"remove-profile-v1": {RemoveProfileChecked: &RemoveProfileChecked{Request: id, Instance: instance, Account: account, Profile: "p", Revision: revision}},
		"retry-v1":          {RetryChecked: &RetryChecked{Request: id, Instance: instance, Account: account, Run: 1, Profile: "p", Revision: revision, Scope: RetryScopeAll}},
		"answer-v3": {AnswerChecked: &AnswerChecked{Request: id, Instance: instance, Account: account, Run: 1, Revision: revision, Decision: "1", Action: LauncherActionCancel,
			Review: &ReviewProof{PagesDigest: revision}}},
	}
	for name, order := range orders {
		data, err := jsonx.Marshal(order)
		if err != nil {
			t.Fatal(name, err)
		}
		var read LauncherRequest
		if err := json.Unmarshal(data, &read); err != nil {
			t.Fatal(name, err, string(data))
		}
		extra := []string{strings.Replace(string(data), `":{`, `":{"futuro":1,`, 1)}
		if name == "answer-v3" {
			extra = append(extra, strings.Replace(string(data), `"review":{`, `"review":{"futuro":1,`, 1))
		}
		for _, text := range extra {
			if text == string(data) {
				t.Fatal(name, "la sonda no cambió nada")
			}
			if err := json.Unmarshal([]byte(text), &read); err == nil {
				t.Error(name, "acepta", text)
			}
		}
	}
}
