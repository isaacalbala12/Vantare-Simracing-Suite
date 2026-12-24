package diagnostics

import (
	"encoding/json"
	"strings"
	"testing"

	"vantare/core/internal/hubhost/corpustest"
	"vantare/core/internal/hubhost/module"
)

func TestCorpus(t *testing.T) {
	for _, m := range corpustest.Messages(t, "diagnostics") {
		var target any
		switch {
		case m.Where == "failure":
			continue
		case m.Where == "request":
			target = &struct{}{}
		case m.Name == "diagnostics.copy":
			target = &copyReply{}
		default:
			target = &module.Value[View]{}
		}
		corpustest.Roundtrip(t, m.Where+" "+m.Name, m.Body, target)
	}
}

type host struct {
	module.Host
	status   module.CoreStatus
	observed module.Observed
}

func (h *host) Status() module.CoreStatus  { return h.status }
func (h *host) Observed() *module.Observed { return &h.observed }

func TestReportHasOnlyObservedState(t *testing.T) {
	h := &host{status: module.CoreStatus{Photos: module.Connected, Rights: module.Incompatible, Services: module.Unavailable,
		Access: module.AccessView{Verified: true, Blocked: true, Tester: true, Calendar: true}, Live: true}}
	m := &Module{Protected: func() bool { return true }}
	call := func(method string) (any, error) {
		return m.Request(h, 1, method, []byte(`{"method":"`+method+`"}`))
	}
	if _, err := call("diagnostics.copy"); err != module.ErrUnsupported {
		t.Fatal(err)
	}
	for range module.EventLimit + 1 {
		h.observed.Note("privacy", module.ErrIO)
	}
	prepared, err := call("diagnostics.prepare")
	if err != nil {
		t.Fatal(err)
	}
	view := prepared.(module.Value[View]).Value
	report := *view.Report
	if len(view.Events) != module.EventLimit || !view.SettingsProtected {
		t.Fatal(len(view.Events))
	}
	if !strings.HasPrefix(report, "{\n  \"channel\": \""+Channel()+"\",\n  \"observed\": {\n    \"arch\": \""+Arch+"\",") {
		t.Fatal(report[:120])
	}
	var value map[string]any
	if err := json.Unmarshal([]byte(report), &value); err != nil || len(value) != 4 || value["schemaVersion"] != 1.0 {
		t.Fatal(value)
	}
	if observed := value["observed"].(map[string]any); len(observed) != 7 || observed["report"] != nil {
		t.Fatal(observed)
	}
	for _, forbidden := range []string{"token", "email", "path", "session_id", "username"} {
		if strings.Contains(report, forbidden) {
			t.Error(forbidden)
		}
	}
	copied, err := call("diagnostics.copy")
	if err != nil || copied.(copyReply).Text != report {
		t.Fatal(err)
	}
}
