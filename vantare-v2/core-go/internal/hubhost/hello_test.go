package hubhost

import (
	"encoding/json"
	"os"
	"testing"
)

func TestHelloColorsMatchTokens(t *testing.T) {
	data, err := os.ReadFile("../../../hub-web/design/tokens.json")
	if err != nil {
		t.Fatal(err)
	}
	var tokens struct {
		Themes map[string]map[string]map[string]any `json:"themes"`
	}
	if err := json.Unmarshal(data, &tokens); err != nil {
		t.Fatal(err)
	}
	if len(tokens.Themes) != len(themes) {
		t.Errorf("paletas: %d y %d", len(tokens.Themes), len(themes))
	}
	for palette, variants := range themes {
		for i, scheme := range []string{"light", "dark"} {
			for j, key := range []string{"bg-window", "bg-sidebar", "text-1"} {
				if got := tokens.Themes[palette][scheme][key]; got != variants[i][j] {
					t.Errorf("%s %s %s: %v", palette, scheme, key, got)
				}
			}
		}
	}
}

func TestOnlyAWindowsStartKeepsTheHubMinimized(t *testing.T) {
	for _, c := range []struct{ saved, interactive, background, minimized bool }{
		{true, false, true, true}, {true, true, false, false}, {true, false, false, true}, {true, true, true, true},
		{false, false, true, false}, {false, true, false, false}, {false, false, false, false}, {false, true, true, false},
	} {
		hello, err := NewHello(Boot{Palette: "vantare", Scheme: "dark", Zoom: 100, Minimized: c.saved}, c.interactive, c.background)
		if err != nil || hello.Window.Minimized != c.minimized {
			t.Errorf("%+v: %v %v", c, hello.Window.Minimized, err)
		}
	}
}
