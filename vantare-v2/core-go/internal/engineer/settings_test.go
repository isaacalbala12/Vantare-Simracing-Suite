package engineer

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"vantare/core/internal/domain"
	"vantare/core/internal/ipc"
)

// El v1 se traduce sin cambiar de sentido, salvo que queda apagado, y no se toca; el v2 manda en cuanto
// existe y, roto o retirado, deja lo último válido.
func TestSettingsMoveFromV1ToV2(t *testing.T) {
	path := filepath.Join(t.TempDir(), "engineer.json")
	path2 := filepath.Join(filepath.Dir(path), "engineer-2.json")
	v1 := []byte(`{"version":1,"enabled":true,"locale":"en","voice":false,"families":{"fuel":false,"flags":true,"pitstops":false,"laps":true}}`)
	check(t, os.WriteFile(path, v1, 0o600))
	d := settingsDocument{path: path, settings: DefaultSettings()}
	now := time.Now()
	next := func() error { now = now.Add(time.Second); return d.poll(now) }
	check(t, next())
	want := ipc.EngineerSettings2{Version: 2, Locale: "en", Spotter: true, Strategy: true, RadioEffect: 10,
		Families: ipc.EngineerFamilies{Flags: true, Laps: true}}
	if d.settings != want {
		t.Fatal(d.settings)
	}
	v2 := want
	v2.Enabled = true
	v2.Volume, v2.Spotter, v2.Strategy, v2.MuteKey, v2.Restart = 40, false, false, "f9", 3
	good := settingsJSON(t, v2)
	check(t, os.WriteFile(path2, good, 0o600))
	check(t, next())
	if d.settings != v2 {
		t.Fatal(d.settings)
	}
	text := string(good)
	for _, bad := range []string{
		"", text[:len(text)/2], text + text,
		strings.Replace(text, `"version":2`, `"version":3`, 1),
		strings.Replace(text, `"volume":40`, `"volume":101`, 1),
		strings.Replace(text, `"mute_key":"f9"`, `"mute_key":"`+strings.Repeat("x", 65)+`"`, 1),
		strings.Replace(text, `"volume":40`, `"volume":400`, 1),
		strings.Replace(text, `"locale":"en"`, `"locale":"fr"`, 1),
		strings.Replace(text, `"restart":3`, `"restart":3,"future":1`, 1),
		strings.Replace(text, `,"restart":3`, ``, 1),
		text + strings.Repeat(" ", controlLimit),
	} {
		check(t, os.WriteFile(path2, []byte(bad), 0o600))
		if next() == nil || d.settings != v2 {
			t.Error("aceptado", len(bad), bad[:min(len(bad), 80)])
		}
	}
	check(t, os.Remove(path2))
	if next() == nil || d.settings != v2 {
		t.Fatal("un v2 retirado no devuelve al v1", d.settings)
	}
	if data, err := os.ReadFile(path); err != nil || !bytes.Equal(data, v1) {
		t.Fatal("el v1 cambió", err)
	}

	// Un v2 roto al arrancar: los de fábrica, con aviso.
	check(t, os.WriteFile(path2, []byte("{"), 0o600))
	d = settingsDocument{path: path, settings: DefaultSettings()}
	if next() == nil || d.settings != DefaultSettings() || d.settings.Volume != 100 || d.settings.Enabled {
		t.Fatal("sin nada válido", d.settings)
	}
}

// Los coches de al lado se apagan solos, sin llevarse el resto; estrategia no
// tiene frases y apagarla no calla nada.
func TestSpotterAndStrategySwitches(t *testing.T) {
	s := moving()
	s.State.Flags = domain.Reliable([]domain.Flag{yellow(session)})
	said := func(change func(*ipc.EngineerSettings2)) ([]string, ipc.Spotter) {
		t.Helper()
		r := radio(t, LocaleEs, "")
		configure(t, r, change)
		var out bytes.Buffer
		ingest(t, r, s, Applied{}, 0, &out)
		var all []string
		for _, line := range spoken(lines(t, &out)) {
			all = append(all, line["intent"].(string))
		}
		return all, r.Status(0, nil).Spotter
	}
	all, state := said(func(*ipc.EngineerSettings2) {})
	if !slices.Contains(all, "flags.yellow") || !slices.ContainsFunc(all, func(key string) bool { return strings.HasPrefix(key, "spotter.") }) || state != ipc.SpotterReady {
		t.Fatal("la foto de la prueba no da los dos avisos", all, state)
	}
	without, state := said(func(c *ipc.EngineerSettings2) { c.Spotter = false })
	if !slices.Equal(without, []string{"flags.yellow"}) || state != ipc.SpotterDisabled {
		t.Fatal(without, state)
	}
	if still, _ := said(func(c *ipc.EngineerSettings2) { c.Strategy = false }); !slices.Equal(still, all) {
		t.Fatal(still, all)
	}
}
