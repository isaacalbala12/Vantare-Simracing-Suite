package favorite

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"vantare/core/internal/hubhost/filestest"
	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/ipc"
	"vantare/core/internal/jsonx"
	"vantare/core/internal/launcher"
)

func TestOnlyAVerifiedIdleSessionLaunchesTheFirstFavorite(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "launcher.json")
	files := &filestest.Files{}
	now := time.Now()
	allowed := module.CoreStatus{Rights: module.Connected, Access: module.AccessView{Verified: true}}
	if _, err := Launch(files, path, module.CoreStatus{}, now); err != module.ErrDenied {
		t.Fatal(err)
	}
	document := launcher.DefaultDocument()
	document.Profiles = nil
	for _, p := range []struct {
		id, name string
		favorite bool
	}{{"other", "A", false}, {"second", "Z", true}, {"first", "B", true}} {
		profile := launcher.NewProfile(p.id, p.name)
		profile.Favorite = p.favorite
		document.Profiles = append(document.Profiles, profile)
	}
	if Selected(document) != "first" {
		t.Fatal(Selected(document))
	}
	data, err := document.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(path, data, 0o644)
	if _, err := Launch(files, path, allowed, now); err != module.ErrCoreUnavailable {
		t.Fatal("no resident", err)
	}
	status, _ := jsonx.Marshal(ipc.LauncherStatus{Version: ipc.LauncherVersion, UpdatedMs: uint64(now.UnixMilli()), Profiles: []ipc.Registration{}})
	os.WriteFile(filepath.Join(dir, "launcher.resident-status.json"), status, 0o644)
	if ok, err := Launch(files, path, allowed, now); !ok || err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(filepath.Join(dir, "launcher.resident-request.json"))
	if string(got) != `{"launch-v1":{"profile":"first"}}` {
		t.Fatal(string(got))
	}
	if _, err := Launch(files, path, allowed, now); err != module.ErrBusy {
		t.Fatal("a pending request is kept", err)
	}
}
