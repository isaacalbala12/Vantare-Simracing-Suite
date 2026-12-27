package supervisor

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// «Publicar en OBS»: de fábrica apagado; el archivo de ajustes manda en marcha.
func TestOBSFollowsItsSetting(t *testing.T) {
	hub := t.TempDir()
	path := filepath.Join(hub, "hub-settings.json")
	wanted := obsWanted(hub)
	written := time.Now().Add(-time.Hour)
	check := func(text string, want bool) {
		t.Helper()
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		written = written.Add(time.Second)
		if err := os.Chtimes(path, written, written); err != nil {
			t.Fatal(err)
		}
		if got := wanted(); got != want {
			t.Fatalf("%s: %v", text, got)
		}
	}
	if wanted() {
		t.Fatal("sin archivo, encendido")
	}
	for _, off := range []string{"{}", "{", `{"general":{}}`, `{"general":{"obs":"true"}}`, `{"general":{"obs":false}}`} {
		check(off, false)
	}
	check(`{"general":{"obs":true}}`, true)
	check("\xef\xbb\xbf"+`{"general":{"obs":false}}`, false)
	check(`{"general":{"obs":true}}`, true)
	if err := os.Remove(path); err != nil || wanted() {
		t.Fatal("borrado, sigue encendido", err)
	}
}

func TestOBSStartsAndStopsOnItsOwnSwitch(t *testing.T) {
	s := NewSession([]Policy{ConsumerPolicy(2), OptionalPolicy(2), OptionalPolicy(2)}, time.Second, epoch)
	s.want(2, false)
	checkActions(t, pulse(s, epoch, false, false), spawnOf(0), spawnOf(1))
	start(s, 0, epoch)
	start(s, 1, epoch)
	// Apagado no hay proceso ni se despierta por él.
	if d := s.waitFor(epoch); d != 250*time.Millisecond {
		t.Fatal(d)
	}
	s.want(2, true)
	checkActions(t, pulse(s, epoch, false, false), spawnOf(2))
	start(s, 2, epoch)

	// Apagarlo lo cierra a él solo, y encenderlo lo vuelve a abrir.
	s.want(2, false)
	checkActions(t, pulse(s, epoch, false, false), closeOf(2))
	checkActions(t, exit(s, 2, true, epoch))
	checkActions(t, pulse(s, epoch, false, false))
	s.want(2, true)
	checkActions(t, pulse(s, epoch, false, false), spawnOf(2))
	start(s, 2, epoch)

	// Que falle hasta rendirse no toca a los overlays ni al motor.
	now := epoch
	for range 2 {
		exit(s, 2, false, now)
		now = now.Add(time.Second)
		checkActions(t, pulse(s, now, false, false), spawnOf(2))
		start(s, 2, now)
	}
	checkActions(t, exit(s, 2, false, now), action{kind: giveUp, index: 2})
	checkActions(t, pulse(s, now.Add(time.Minute), false, false))
	if s.stopping || s.children[0].state != alive || s.children[1].state != alive {
		t.Fatal("el fallo de OBS ha tocado a otros")
	}
	// Apagar y encender es pedir otro intento.
	s.want(2, false)
	checkActions(t, pulse(s, now, false, false))
	s.want(2, true)
	checkActions(t, pulse(s, now, false, false), spawnOf(2))
}
