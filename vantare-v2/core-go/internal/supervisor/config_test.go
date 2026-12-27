package supervisor

import (
	"slices"
	"strings"
	"testing"
	"time"
)

func TestParseOptions(t *testing.T) {
	config, err := parse(nil, "bin", "", false)
	if err != nil || config.Grace != 3*time.Second || config.Restarts != 5 || config.Engineer != nil || len(config.Core.Args)+len(config.Overlays.Args) != 0 {
		t.Fatalf("%+v %v", config, err)
	}
	config, err = parse([]string{"--core-bin", "a.exe", "--reinicios", "2", "--instancia", "t", "--plazo", "500", "--", "--replay", "x.jsonl", "--pipe", "p", "--", "4", "--fuente", "pipe:p"}, "bin", "", false)
	if err != nil || config.Core.Path != "a.exe" || config.Restarts != 2 || config.Instance != "t" || config.Grace != 500*time.Millisecond ||
		!slices.Equal(config.Core.Args, []string{"--replay", "x.jsonl", "--pipe", "p"}) || !slices.Equal(config.Overlays.Args, []string{"4", "--fuente", "pipe:p"}) {
		t.Fatalf("%+v %v", config, err)
	}
	if config, err = parse([]string{"--parar"}, "bin", "", false); err != nil || !config.StopOnly {
		t.Fatal(config, err)
	}
}

func TestStartupProfileUsesTheLiveCore(t *testing.T) {
	config, err := parse([]string{"--launcher-file", "local settings.json", "--launch", "rig-1"}, "bin", "", false)
	if err != nil || config.Launch != "rig-1" || config.LauncherFile != "local settings.json" || !slices.Equal(config.Core.Args, []string{"--live"}) {
		t.Fatal(config, err)
	}
	if wails, err := parse([]string{"--launch=rig-1"}, "bin", "", false); err != nil || wails.Launch != "rig-1" {
		t.Fatal(wails, err)
	}
}

func TestBadArgumentsAreRefused(t *testing.T) {
	for _, bad := range [][]string{
		{"--plazo"}, {"--plazo", "x"}, {"--reinicios", "-1"}, {"--nada"}, {"--overlays-engine", "x"},
		{"--launch", ""}, {"--launch", "../otro"}, {"--launch", "rig con espacio"}, {"--launch", `a"b`}, {"--launch", "rig", "--parar"},
		{"--launch", strings.Repeat("a", 129)},
		{"--", "--live", "--pipe", "a", "--pipe", "b"}, {"--engineer", "c.json", "--", "--pipe", "a", "--pipe", "b"},
		{"--", "--live", "--", "4", "--", "--locale", "en"},
	} {
		if _, err := parse(bad, "bin", "", false); err == nil {
			t.Fatalf("aceptado: %q", bad)
		}
	}
	if _, err := parse(nil, "bin", "x", true); err == nil || !strings.HasPrefix(err.Error(), "VANTARE_OVERLAYS_ENGINE") {
		t.Fatal(err)
	}
}
