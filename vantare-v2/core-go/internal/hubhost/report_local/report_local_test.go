package report_local

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"vantare/core/internal/hubhost/corpustest"
	"vantare/core/internal/hubhost/diagnostics"
	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/ipc"
	"vantare/core/internal/services"
)

func TestCorpus(t *testing.T) {
	for _, m := range corpustest.Messages(t, "report_local") {
		var target any
		switch {
		case m.Where == "failure":
			continue
		case m.Where == "request" && m.Name == "report.localPrepare":
			target = &struct {
				Fields ipc.ReportFields `json:"fields"`
			}{}
		case m.Where == "request":
			target = &struct {
				PreparedHash string `json:"preparedHash"`
			}{}
		case m.Name == "report.localPrepare":
			target = &module.Value[View]{}
		default:
			target = &struct {
				Status string `json:"status"`
			}{}
		}
		corpustest.Roundtrip(t, m.Where+" "+m.Name, m.Body, target)
	}
}

func TestBinaries(t *testing.T) {
	root := t.TempDir()
	m := &Module{}
	for _, b := range m.collect("") {
		if b.State != "unavailable" {
			t.Fatal(b)
		}
	}
	for _, b := range m.collect(root) {
		if b.State != "missing" {
			t.Fatal(b)
		}
	}
	os.Mkdir(filepath.Join(root, binaries[0]), 0o700)
	big, _ := os.Create(filepath.Join(root, binaries[1]))
	big.Truncate(binaryLimit + 1)
	big.Close()
	os.WriteFile(filepath.Join(root, "private.bin"), []byte("private QA fixture"), 0o600)
	linked := os.Symlink(filepath.Join(root, "private.bin"), filepath.Join(root, binaries[2])) == nil
	found := m.collect(root)
	if len(found) != len(binaries) || found[0].State != "unreadable" || found[1].State != "unreadable" || linked && found[2].State != "unreadable" {
		t.Fatal(found[:3])
	}
	path := filepath.Join(root, binaries[3])
	for _, content := range []string{"a", "bb"} {
		os.WriteFile(path, []byte(content), 0o600)
		if b := m.collect(root)[3]; b.State != "present" || *b.Sha256 != services.ContentHash([]byte(content)) {
			t.Fatal(b)
		}
	}
	// Mismo tamaño, otra fecha: se vuelve a calcular.
	os.WriteFile(path, []byte("cc"), 0o600)
	os.Chtimes(path, time.Unix(100, 0), time.Unix(100, 0))
	if b := m.collect(root)[3]; *b.Sha256 != services.ContentHash([]byte("cc")) {
		t.Fatal(b)
	}
}

func TestExportOmitsPrivateText(t *testing.T) {
	fields := ipc.ReportFields{Module: "hub", ActionText: "private pilot prose", ContextText: "private token-like prose"}
	previous := "previous private message"
	observed := diagnostics.View{Events: []module.DiagnosticEntry{}, Report: &previous}
	out, err := prepare(fields, observed, []Binary{})
	if err != nil || out.PreparedHash != services.ContentHash([]byte(out.Report)) {
		t.Fatal(err)
	}
	for _, private := range []string{fields.ActionText, fields.ContextText, previous, "tester"} {
		if strings.Contains(out.Report, private) {
			t.Error(private)
		}
	}
	var value map[string]any
	_ = json.Unmarshal([]byte(out.Report), &value)
	d := value["diagnostic"].(map[string]any)
	if len(value) != 5 || len(d) != 9 || value["privateText"] != "omitted_for_privacy" {
		t.Fatal(value)
	}
	if got, _ := json.Marshal(value["privateFieldsPresent"]); string(got) != "[true,false,false,true]" {
		t.Fatal(string(got))
	}
	base := len(out.Report) - len(observed.Version)
	observed.Version = strings.Repeat("x", exportLimit-base)
	if out, err := prepare(fields, observed, []Binary{}); err != nil || len(out.Report) != exportLimit {
		t.Fatal(err)
	}
	observed.Version += "x"
	if _, err := prepare(fields, observed, []Binary{}); err != module.ErrRejected {
		t.Fatal(err)
	}
	for _, bad := range []ipc.ReportFields{{Module: "private/path"}, {Module: "hub", ActionText: strings.Repeat("x", 2049)}} {
		if _, err := prepare(bad, observed, nil); err != module.ErrRejected {
			t.Error(err)
		}
	}
}

type deniedHost struct{ module.Host }

func (deniedHost) Status() module.CoreStatus {
	return module.CoreStatus{Access: module.AccessView{Verified: true, Blocked: true}}
}

func TestTheLocalReportNeedsVerifiedAccess(t *testing.T) {
	_, err := (&Module{}).Request(deniedHost{}, 1, "report.localPrepare",
		[]byte(`{"method":"report.localPrepare","fields":{"actionText":"","expectedText":"","observedText":"","contextText":"","module":"hub"}}`))
	if err != module.ErrDenied {
		t.Fatal(err)
	}
}
