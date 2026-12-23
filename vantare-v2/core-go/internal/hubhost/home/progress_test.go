package home

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"vantare/core/internal/ipc"
)

func TestProgressOnlyFromARunningCurrentResident(t *testing.T) {
	settings := filepath.Join(t.TempDir(), "launcher.json")
	now := time.UnixMilli(1_000_000)
	read := func(change func(map[string]any)) string {
		base, _ := json.Marshal(ipc.LauncherStatus{Version: ipc.LauncherVersion, UpdatedMs: uint64(now.UnixMilli()), Running: true, Progress: "uno"})
		var m map[string]any
		if err := json.Unmarshal(base, &m); err != nil {
			t.Fatal(err)
		}
		change(m)
		data, _ := json.Marshal(m)
		if err := os.WriteFile(ipc.LauncherStatusPath(settings), data, 0o600); err != nil {
			t.Fatal(err)
		}
		_, text := progress(settings, now)
		return text
	}
	if got := read(func(map[string]any) {}); got != "uno" {
		t.Fatal("running", got)
	}
	for name, change := range map[string]func(map[string]any){
		"version": func(m map[string]any) { m["version"] = 1 },
		"stale":   func(m map[string]any) { m["updated_ms"] = now.UnixMilli() - 3000 },
		"future":  func(m map[string]any) { m["updated_ms"] = now.UnixMilli() + 1 },
		"idle":    func(m map[string]any) { m["running"] = false },
		"huge":    func(m map[string]any) { m["progress"] = strings.Repeat("x", ipc.MaxStatusBytes) },
	} {
		if got := read(change); got != "" {
			t.Error(name, got)
		}
	}
}
