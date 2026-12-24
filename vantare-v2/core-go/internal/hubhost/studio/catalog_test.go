package studio

import (
	"bytes"
	"encoding/json"
	"os"
	"testing"
)

func TestDefaultsCoverEveryKindAndMatchNative(t *testing.T) {
	for _, k := range AllKinds {
		d, ok := Defaults(k)
		if k == SessionAlerts && !ok {
			continue
		}
		var settings struct{ Kind WidgetKind }
		if !ok || json.Unmarshal(d.Settings, &settings) != nil || settings.Kind != k {
			t.Errorf("%s", k)
		}
	}
	want, err := os.ReadFile("../../../../native/hub-host/data/widget-defaults.json")
	if err != nil {
		t.Skip("native retirado")
	}
	if !bytes.Equal(bytes.ReplaceAll(want, []byte("\r"), nil), bytes.ReplaceAll(defaultsJSON, []byte("\r"), nil)) {
		t.Fatal("widget-defaults.json distinto")
	}
}
