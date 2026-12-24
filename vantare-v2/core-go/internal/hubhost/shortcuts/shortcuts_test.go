package shortcuts

import (
	"os"
	"path/filepath"
	"testing"
	"time"
	"vantare/core/internal/hubhost/module"

	"vantare/core/internal/hubhost/corpustest"
	"vantare/core/internal/hubhost/filestest"
	"vantare/core/internal/ipc"
	"vantare/core/internal/launcher"
)

func TestCorpus(t *testing.T) {
	for _, m := range corpustest.Messages(t, "shortcuts") {
		switch m.Where {
		case "request":
			corpustest.Roundtrip(t, m.Name, m.Body, &struct{}{})
		case "response":
			corpustest.Roundtrip(t, m.Name, m.Body, &module.Value[View]{})
		default:
			t.Errorf("sin tipo Go: %s %s", m.Where, m.Name)
		}
	}
}

func TestRegistrationNeedsAFreshMatchingProfileAndCombination(t *testing.T) {
	now := time.Now()
	status := &ipc.LauncherStatus{Version: ipc.LauncherVersion, UpdatedMs: uint64(now.UnixMilli()),
		Profiles: []ipc.Registration{{Profile: "qa", Hotkey: "Ctrl Alt F8", Registered: true}}}
	if State("qa", "Ctrl Alt F8", status) != "registered" || State("qa", "Ctrl Alt F9", status) != "unconfirmed" || Fresh(status, now.Add(3*time.Second)) {
		t.Fatal("state")
	}
	message := "denied"
	status.Profiles[0].Error = &message
	if State("qa", "Ctrl Alt F8", status) != "error" {
		t.Fatal("error")
	}
}

func TestMissingMalformedAndOrderedDocumentsAreOnlyRead(t *testing.T) {
	path := filepath.Join(t.TempDir(), "launcher.json")
	files := &filestest.Files{}
	if view := Read(files, path, time.Now()); view.Protected || len(view.Profiles) != 0 {
		t.Fatal("missing", view)
	}
	invalid := []byte(`{"version":999}`)
	os.WriteFile(path, invalid, 0o644)
	if !Read(files, path, time.Now()).Protected {
		t.Fatal("invalid")
	}
	document := launcher.DefaultDocument()
	document.Profiles = nil
	for _, p := range [][3]string{{"qa-z", "Zulu", "Ctrl Alt F9"}, {"qa-a", "Alpha", "Ctrl Alt F8"}} {
		profile := launcher.NewProfile(p[0], p[1])
		profile.Hotkey = p[2]
		document.Profiles = append(document.Profiles, profile)
	}
	data, err := document.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(path, data, 0o644)
	view := Read(files, path, time.Now())
	if view.Protected || len(view.Profiles) != 2 || view.Profiles[0].ID != "qa-a" || view.Profiles[1].State != "unconfirmed" {
		t.Fatalf("%+v", view)
	}
}

func TestAFutureStatusIsNotFresh(t *testing.T) {
	now := time.Now()
	status := &ipc.LauncherStatus{Version: ipc.LauncherVersion, UpdatedMs: uint64(now.UnixMilli()) + 1000}
	if Fresh(status, now) {
		t.Fatal("una fecha futura se dio por reciente")
	}
}
