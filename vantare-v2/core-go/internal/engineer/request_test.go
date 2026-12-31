package engineer

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"vantare/core/internal/ipc"
)

// countedVoice anota lo que se le pide sonar; no abre ningún dispositivo.
type countedVoice struct {
	fakeVoice
	played []Intent
}

func (v *countedVoice) play(l Locale, intent Intent, variant, volume, noise uint8, now time.Duration) (bool, error) {
	v.played = append(v.played, intent)
	return v.fakeVoice.play(l, intent, variant, volume, noise, now)
}

// Lo pedido suena una vez; viejo, repetido, sin acceso o callado no suena y se
// dice por qué.
func TestRequestsPlayOnceOrSayWhy(t *testing.T) {
	root := t.TempDir()
	r := radio(t, LocaleEs, "fixture")
	voice := &countedVoice{}
	r.voice = voice
	local := NewLocal(filepath.Join(root, "engineer.json"), switchedOn(), "")
	wall := time.Now()
	ask := func(id, intent string, age time.Duration, granted bool) ipc.PreviewResult {
		t.Helper()
		local.answer(r, request{ID: id, Intent: intent, at: wall.Add(-age)}, granted, 0, wall)
		if local.status.Request.ID != id {
			t.Fatal("sin contestar", id)
		}
		return local.status.Request.Result
	}
	silent := func(want ipc.PreviewResult, got ipc.PreviewResult) {
		t.Helper()
		if got != want || len(voice.played) != 1 {
			t.Fatal(want, got, voice.played)
		}
	}
	if got := ask("1", "fuel.low_1l", 0, true); got != ipc.PreviewPlayed || len(voice.played) != 1 {
		t.Fatal(got, voice.played)
	}
	silent(ipc.PreviewPlayed, ask("1", "fuel.low_1l", 0, true))
	silent(ipc.PreviewOld, ask("2", "fuel.low_1l", time.Minute, true))
	silent(ipc.PreviewOld, ask("3", "fuel.low_1l", -time.Minute, true))
	silent(ipc.PreviewNoAccess, ask("4", "fuel.low_1l", 0, false))
	silent(ipc.PreviewUnknown, ask("5", "tyres.cold", 0, true))
	configure(t, r, func(*ipc.EngineerSettings2) {}) // volumen 0
	silent(ipc.PreviewNoVolume, ask("6", "fuel.low_1l", 0, true))
	configure(t, r, func(c *ipc.EngineerSettings2) { c.Volume, c.Enabled = 100, false })
	silent(ipc.PreviewDisabled, ask("7", "fuel.low_1l", 0, true))
	configure(t, r, func(c *ipc.EngineerSettings2) { c.Volume = 100 })
	r.activeDelivery = 9
	silent(ipc.PreviewBusy, ask("8", "fuel.low_1l", 0, true))
	r.activeDelivery = 0
	if len(r.history) != 0 {
		t.Fatal("una prueba no es un aviso", r.history)
	}

	without := radio(t, LocaleEs, "")
	configure(t, without, func(c *ipc.EngineerSettings2) { c.Volume = 100 })
	if got := without.Preview("fuel.low_1l", 0); got != ipc.PreviewMissing {
		t.Fatal(got)
	}
	data, err := reportBytes(local.status, r.Status(0, nil))
	check(t, err)
	if !strings.Contains(string(data), `"result": "busy"`) {
		t.Fatal(string(data))
	}
}

func TestRequestMailboxIsConsumed(t *testing.T) {
	path := filepath.Join(t.TempDir(), "engineer-request.json")
	if _, ok, err := claimRequest(path); ok || err != nil {
		t.Fatal("buzón vacío", err)
	}
	for _, bad := range []string{"{", `{"intent":"fuel.low_1l"}`, `{"id":"` + strings.Repeat("x", 65) + `"}`, strings.Repeat(" ", requestLimit+1)} {
		check(t, os.WriteFile(path, []byte(bad), 0o600))
		if _, ok, err := claimRequest(path); ok || err == nil {
			t.Error("aceptada", len(bad))
		}
	}
	found, stop := watchRequests(path, time.Millisecond)
	defer func() { stop() }()
	check(t, os.WriteFile(path, []byte(`{"id":"a","intent":"fuel.low_1l"}`), 0o600))
	select {
	case r := <-found:
		if r.ID != "a" || r.Intent != "fuel.low_1l" || time.Since(r.at) > time.Minute {
			t.Fatal(r)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no llegó")
	}
	stop()
	stop = func() {}
	if entries, err := os.ReadDir(filepath.Dir(path)); err != nil || len(entries) != 0 {
		t.Fatal("quedan restos", entries, err)
	}
}
