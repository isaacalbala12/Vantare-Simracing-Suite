package triage

import (
	"strings"
	"testing"

	"vantare/core/internal/ipc"
)

// Por la lectura real de PowerShell: los núcleos son un entero y llegan al
// paquete; un 8.0 no lo es (as_u64 de Rust).
func TestCoresSurviveTheRealRead(t *testing.T) {
	original := script
	t.Cleanup(func() { script = original })
	for cores, want := range map[string]bool{"8": true, "8.0": false} {
		script = []byte(`Write-Output '{"system":{"cpu":{"cores":` + cores + `},"ram_gb":31.9},"game":"none","game_version":null}'`)
		var triage Triage
		preview, err := triage.Prepare("account", "testers", Input{Title: "t", Body: "b", Consent: true,
			Selection: ipc.TriageSelection{Items: []ipc.TriageItem{ipc.TriageItemSystem}}}, 1_800_000_000)
		if err != nil {
			t.Fatal(err)
		}
		context := string(preview.Packet.Context)
		if strings.Contains(context, `"cores":8`) != want || !strings.Contains(context, `"ram_gb":31.9`) {
			t.Error(cores, context)
		}
	}
}
