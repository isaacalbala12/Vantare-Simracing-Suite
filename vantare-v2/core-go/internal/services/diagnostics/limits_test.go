package diagnostics

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"vantare/core/internal/jsonx"
	. "vantare/core/internal/services/servicestest"
)

func TestOnlyClosedSmallEventsAreValid(t *testing.T) {
	widgets := func(n int) []string {
		out := make([]string, n)
		for i := range out {
			out[i] = "radar"
		}
		return out
	}
	for _, c := range []struct {
		event Usage
		ok    bool
	}{
		{Usage{Event: PageUsage, Page: "home", DurationSeconds: 60}, true},
		{Usage{Event: PageUsage, Page: "home", DurationSeconds: 61}, false},
		{Usage{Event: WidgetUsage, WidgetType: "radar"}, false},
		{Usage{Event: LayoutWidgets, WidgetTypes: widgets(32)}, true},
		{Usage{Event: LayoutWidgets, WidgetTypes: widgets(33)}, false},
		{Usage{Event: LiveSessionStarted, Simulator: "acc"}, true},
		{Usage{Event: LiveSessionStarted, Simulator: "iracing"}, false},
		{Usage{Event: AppStarted, Version: "1.0.0", Channel: "beta"}, true},
		{Usage{Event: AppStarted, Version: `C:\Users\ada`, Channel: "beta"}, false},
		{Usage{Event: AppStarted, Version: strings.Repeat("1", 65), Channel: "beta"}, false},
		{Usage{Event: AppStarted, Version: "eyJhbGci.payload.signature", Channel: "beta"}, false},
		{Usage{Event: "otro"}, false},
	} {
		if c.event.valid() != c.ok {
			t.Error(c.event)
		}
	}
}

func TestOnlyAStableVersion4IdentifierIsUsed(t *testing.T) {
	for _, bad := range []string{"16100000-0000-1000-8000-000000000010", "16100000-0000-4000-0000-000000000010", "ada"} {
		root := t.TempDir()
		os.WriteFile(filepath.Join(root, "anonymous-id"), []byte(bad), 0o600)
		if id, err := AnonymousID(root); err == nil {
			t.Error(id)
		}
	}
}

func TestCrashReportsHideForeignVersionsAndCutTheStack(t *testing.T) {
	root := t.TempDir()
	choose(t, root, true)
	if err := queue(root, "crashes", crash{Generation: 0, Version: `C:\Users\ada`, Frames: make([]uint64, 200)}); err != nil {
		t.Fatal(err)
	}
	s := Start(t, Reply{200, `{"status":1}`})
	if err := deliver(t, root, s); err != nil {
		t.Fatal(err)
	}
	body := s.Requests()[0].Body
	stack, _ := jsonx.Marshal(make([]uint64, 64))
	if !strings.Contains(body, `"version":"unknown"`) || !strings.Contains(body, `"stack":`+string(stack)) || strings.Contains(body, "ada") {
		t.Fatal(body)
	}
}

func TestAnEventFromARetiredPermissionIsDiscardedUnsent(t *testing.T) {
	root := t.TempDir()
	choose(t, root, true)
	if err := queue(root, "usage", pendingUsage{7, live}); err != nil {
		t.Fatal(err)
	}
	s := Start(t)
	if err := deliver(t, root, s); err != nil || files(root, "usage") != 0 || len(s.Requests()) != 0 {
		t.Fatal(err, files(root, "usage"))
	}
}
