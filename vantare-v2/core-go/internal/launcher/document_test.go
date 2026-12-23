package launcher

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"vantare/core/internal/ipc"
	"vantare/core/internal/ipc/files"
	"vantare/core/internal/jsonx"
)

func encode(t *testing.T, document Document) []byte {
	t.Helper()
	data, err := jsonx.Marshal(document)
	check(t, err)
	return data
}

func TestDocumentReader(t *testing.T) {
	_, err := DocumentFromBytes([]byte(`{"version":99,"futureData":true}`))
	var future files.UnsupportedError
	if !errors.As(err, &future) {
		t.Fatal("versión futura no protegida:", err)
	}
	valid := string(encode(t, DefaultDocument()))
	for name, bad := range map[string]string{
		"duplicado":    `{"version":1,` + valid[1:],
		"desconocido":  `{"extra":1,` + valid[1:],
		"null":         strings.Replace(valid, `"favorite":false`, `"favorite":null`, 1),
		"mayúsculas":   strings.Replace(valid, `"profiles"`, `"Profiles"`, 1),
		"versión null": strings.Replace(valid, `"version":1`, `"version":null`, 1),
		"truncado":     "{",
	} {
		if _, err := DocumentFromBytes([]byte(bad)); err == nil {
			t.Error(name, "aceptado")
		}
	}
}

func TestSerdeShape(t *testing.T) {
	document := DefaultDocument()
	profile := NewProfile("p", "P")
	profile.Steps = []Step{{AppID: "obs"}}
	policy := DefaultPolicy()
	profile.Policy = &policy
	document.Profiles = []Profile{profile}
	text := string(encode(t, document))
	for _, want := range []string{
		`{"id":"lmu","name":"Le Mans Ultimate","executable":null,"args":[],"favorite":false}`,
		`{"imported":false,"id":"p","name":"P","favorite":false,"steps":[{"app_id":"obs","delay_seconds":0,"args_override":null}],"first_step_delay":0,"continue_on_error":false,"reuse_running":true,"max_retries":0,"description":"","notes":"","advanced":false,"hotkey":"","launch_on_windows_startup":false,"launch_count":0,"last_launched_at":null,"avg_chain_duration_ms":0,"policy":{"alreadyRunning":"ask","failure":"ask","cancel":"ask","exit":"ask","retry":"ask","maxRetries":0,"firstStepDelay":0}}`,
		`"lmu_trigger_profile":null}`,
	} {
		if !strings.Contains(text, want) {
			t.Error("falta", want, "en", text)
		}
	}
	read, err := DocumentFromBytes([]byte(strings.Replace(text, `"policy":{"alreadyRunning":"ask",`, `"policy":{`, 1)))
	check(t, err)
	if read.Profiles[0].Policy.AlreadyRunning != RunningAsk {
		t.Error("política parcial sin valor por defecto")
	}
}

func TestLegacyImportKeepsOrigin(t *testing.T) {
	root := t.TempDir()
	data := `{"version":1,"apps":` + string(must2(jsonx.Marshal(DefaultDocument().Apps))) + `,"profiles":[` +
		`{"id":"legacy","name":"Importado","favorite":false,"steps":[],"first_step_delay":0,"continue_on_error":false,"reuse_running":false,"max_retries":0},` +
		`{"id":"local","name":"Local","favorite":false,"steps":[],"first_step_delay":0,"continue_on_error":false,"reuse_running":false,"max_retries":0}],` +
		`"lmu_trigger_profile":null,"wails_import":{"source":"C:/qa/app-settings.json","launcher":{"launcherProfiles":[{"id":"legacy"}],"unknown":{"keep":[1,true,"yes"]}}}}`
	path := file(t, root, "launcher.json", data)
	store, err := LoadProduction(path)
	check(t, err)
	profiles := store.Document.Profiles
	if store.Warning != "" || !profiles[0].Imported || !profiles[0].Duplicate("copy").Imported || profiles[1].Imported {
		t.Fatal("procedencia", store.Warning, profiles)
	}
	if on := must2(os.ReadFile(path)); string(on) != data {
		t.Fatal("abrir no reescribe")
	}
	edited := store.Document.clone()
	edited.Profiles[0].Notes = "nota"
	check(t, store.Replace(edited))
	saved := string(must2(os.ReadFile(path)))
	if !strings.Contains(saved, `"unknown": {`) || !strings.Contains(saved, `"source": "C:/qa/app-settings.json"`) {
		t.Fatal("archivo histórico perdido:", saved)
	}
}

func must2[T any](value T, err error) T {
	if err != nil {
		panic(err)
	}
	return value
}

func TestFreshInstallSeedsOnce(t *testing.T) {
	path := filepath.Join(t.TempDir(), "launcher.json")
	store, err := LoadProduction(path)
	check(t, err)
	apps := func(p Profile) (ids []string) {
		for _, s := range p.Steps {
			ids = append(ids, s.AppID)
		}
		return
	}
	if len(store.Document.Profiles) != 2 || !slices.Equal(apps(store.Document.Profiles[0]), []string{"lmu", "obs", "spotify"}) ||
		len(store.Document.Profiles[1].Steps) != 4 {
		t.Fatal(store.Document.Profiles)
	}
	empty := store.Document.clone()
	empty.Profiles = nil
	check(t, store.Replace(empty))
	store, err = LoadProduction(path)
	check(t, err)
	if len(store.Document.Profiles) != 0 {
		t.Fatal("resembrado tras borrar todo")
	}
}

func TestStoreIsConflictAwareAndQuarantines(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "launcher.json")
	first, err := LoadStore(path)
	check(t, err)
	if _, err := os.Stat(path); err == nil {
		t.Fatal("abrir no crea")
	}
	document := first.Document.clone()
	id, err := document.AddApp("Manual", file(t, root, "Manual app.exe", "x"))
	check(t, err)
	profile := NewProfile("rig", "Sim rig")
	profile.Steps = []Step{{AppID: id, DelaySeconds: 3, ArgsOverride: &List[string]{"con espacios"}}}
	document.Profiles = []Profile{profile}
	trigger := "rig"
	document.LmuTriggerProfile = &trigger
	if document.RemoveApp(id) == nil {
		t.Fatal("app usada borrada")
	}
	check(t, first.Replace(document))
	stale, err := LoadStore(path)
	check(t, err)
	updated := first.Document.clone()
	updated.Profiles[0].Name = "Nombre nuevo"
	check(t, first.Replace(updated))
	if stale.Replace(stale.Document) == nil || stale.Document.Profiles[0].Name != "Sim rig" {
		t.Fatal("conflicto no detectado")
	}
	check(t, os.WriteFile(path, []byte("{"), 0o600))
	broken, err := LoadStore(path)
	check(t, err)
	if broken.Warning == "" || string(must2(os.ReadFile(path+".invalid"))) != "{" || string(must2(os.ReadFile(path))) != "{" {
		t.Fatal("cuarentena", broken.Warning)
	}
	check(t, broken.Replace(broken.Document))
	future := []byte(`{"version":99,"futureData":"preserve"}`)
	check(t, os.WriteFile(path, future, 0o600))
	protected, err := LoadProduction(path)
	check(t, err)
	if protected.Warning == "" || protected.Replace(protected.Document) == nil || string(must2(os.ReadFile(path))) != string(future) {
		t.Fatal("futuro sobrescrito")
	}
}

func TestInvalidDataIsRejected(t *testing.T) {
	over := NewProfile("bad", "bad")
	over.MaxRetries = 4
	missing := "missing"
	for name, change := range map[string]func(*Document){
		"args NUL":      func(d *Document) { d.Apps[0].Args = []string{"a\x00b"} },
		"reintentos":    func(d *Document) { d.Profiles = []Profile{over} },
		"trigger":       func(d *Document) { d.LmuTriggerProfile = &missing },
		"sin ruta":      func(d *Document) { d.Apps = append(d.Apps, App{ID: "custom:no-path", Name: "x"}) },
		"falta oficial": func(d *Document) { d.Apps = d.Apps[1:] },
	} {
		document := DefaultDocument()
		change(&document)
		if document.Validate() == nil {
			t.Error(name)
		}
	}
}

func TestLocalPaths(t *testing.T) {
	for path, want := range map[string]bool{
		`\\server\share\app.exe`: false, `\\?\UNC\server\share\app.exe`: false, `C:app.exe`: false, `app.exe`: false,
		`C:\rig\app.exe`: true, `\\?\C:\rig\app.exe`: true, `c:/rig/app.exe`: true,
	} {
		if IsLocalPath(path) != want {
			t.Error(path)
		}
	}
	if _, err := LoadStore(`\\server\share\launcher.json`); err == nil {
		t.Error("recurso de red aceptado")
	}
	if !underASCII(`C:\Users\Bob\a.exe`, `c:\users\bob`) || underASCII(`C:\Users\Bobby\a.exe`, `C:\Users\Bob`) {
		t.Error("prefijo por componentes")
	}
}

func TestHotkeysAndTriggerPreferences(t *testing.T) {
	key, err := ParseHotkey(" SHIFT + Ctrl + 1 ")
	check(t, err)
	if key.Modifiers != 6 || key.VirtualKey != '1' || key.String() != "ctrl+shift+1" {
		t.Fatal(key)
	}
	if none, err := ParseHotkey(" "); none != nil || err != nil {
		t.Fatal("vacío")
	}
	for _, bad := range []string{"ctrl+c", "win+l", "alt+f4", "alt+tab", "ctrl+ctrl+1", "meta+1", "a", "ctrl+enter", "ctrl+🙂"} {
		if _, err := ParseHotkey(bad); err == nil {
			t.Error(bad)
		}
	}
	document := FreshInstall()
	creator := document.Profiles[0]
	creator.Hotkey, creator.LaunchOnWindowsStartup = "shift+ctrl+1", true
	check(t, document.SaveProfile(creator))
	pro := document.Profiles[1]
	pro.Hotkey, pro.LaunchOnWindowsStartup = "ctrl+shift+1", true
	if document.SaveProfile(pro) == nil || !document.Profiles[0].LaunchOnWindowsStartup || document.Profiles[1].LaunchOnWindowsStartup {
		t.Fatal("atajo duplicado")
	}
	pro.Hotkey = "ctrl+shift+2"
	check(t, document.SaveProfile(pro))
	if document.Profiles[0].LaunchOnWindowsStartup || !document.Profiles[1].LaunchOnWindowsStartup || document.Profiles[0].Hotkey != "ctrl+shift+1" {
		t.Fatal("transferencia")
	}
	pro.Steps = nil
	if document.SaveProfile(pro) == nil || len(document.Profiles[1].Steps) != 4 {
		t.Fatal("inicio sin pasos")
	}
}

func TestLmuTriggerRisingEdges(t *testing.T) {
	for _, sequence := range [][][3]bool{
		{{true, false, false}, {true, true, true}, {true, true, false}, {true, false, false}, {true, true, true}, {false, true, false}, {true, true, true}},
		{{true, true, false}, {true, true, false}, {true, false, false}, {true, true, true}},
	} {
		var trigger LmuTrigger
		for i, s := range sequence {
			if trigger.Observe(s[0], s[1]) != s[2] {
				t.Error("paso", i)
			}
		}
	}
}

func TestEditorValidation(t *testing.T) {
	root := t.TempDir()
	document := DefaultDocument()
	id, err := document.AddApp("Tool", file(t, root, "tool.exe", "x"))
	check(t, err)
	found := Scan(document.Apps, Sources{})
	profile := NewProfile("source", "Profile")
	if profile.ValidateEditor(&found) == nil {
		t.Fatal("sin pasos")
	}
	profile.Steps = []Step{{AppID: "obs"}, {AppID: "obs"}}
	for _, c := range []struct {
		launchable bool
		want       string
	}{{false, "Paso 1: selecciona una app disponible"}, {true, "Paso 2: las apps repetidas requieren modo avanzado"}} {
		d := Discovery{Apps: []Detected{{ID: "obs", Availability: Availability{Launchable: c.launchable}}}}
		if err := profile.ValidateEditor(&d); err == nil || err.Error() != c.want {
			t.Error(err)
		}
	}
	profile.Steps = []Step{{AppID: id, DelaySeconds: 7200}, {AppID: id, DelaySeconds: 7200}}
	profile.Advanced = true
	check(t, profile.ValidateEditor(&found))
	profile.Hotkey, profile.LaunchOnWindowsStartup, profile.Favorite, profile.LaunchCount, profile.Notes = "ctrl+shift+1", true, true, 5, "Notes"
	copied := profile.Duplicate("copy")
	if copied.Name != "Profile (copia)" || copied.Notes != "Notes" || copied.Hotkey != "" || copied.LaunchOnWindowsStartup || copied.Favorite || copied.LaunchCount != 0 {
		t.Fatal(copied)
	}
	document.Profiles = []Profile{profile}
	trigger := "source"
	document.LmuTriggerProfile = &trigger
	check(t, document.RemoveProfile("source"))
	if document.LmuTriggerProfile != nil || document.RemoveProfile("source") == nil {
		t.Fatal("borrado")
	}
}

func TestReadChecked(t *testing.T) {
	root := t.TempDir()
	document := DefaultDocument()
	profile := NewProfile("qa", "QA")
	profile.Steps = []Step{{AppID: "obs", ArgsOverride: &List[string]{"captured"}}}
	document.Profiles = []Profile{profile}
	original := encode(t, document)
	revision := contentHash(original)
	path := file(t, root, "launcher.json", string(original))
	_, found, rejection := ReadChecked(path, "qa", revision)
	if rejection != "" || (*found.Steps[0].ArgsOverride)[0] != "captured" {
		t.Fatal(rejection)
	}
	file(t, root, "launcher.json", string(original)+"\n")
	if _, _, r := ReadChecked(path, "qa", revision); r != ipc.LaunchRejectionRevisionMismatch {
		t.Fatal(r)
	}
	empty := document.clone()
	empty.Profiles[0].Steps = nil
	for _, bytes := range [][]byte{[]byte(`{"version":99,"future":"preserve"}`), []byte("{broken"), encode(t, empty), encode(t, DefaultDocument())} {
		file(t, root, "launcher.json", string(bytes))
		if _, _, r := ReadChecked(path, "qa", contentHash(bytes)); r != ipc.LaunchRejectionDocumentUnavailable {
			t.Error(r, string(bytes[:10]))
		}
		if _, err := os.Stat(path + ".invalid"); err == nil || string(must2(os.ReadFile(path))) != string(bytes) {
			t.Error("la lectura comprobada no repara")
		}
	}
	check(t, os.Remove(path))
	if _, _, r := ReadChecked(path, "qa", revision); r != ipc.LaunchRejectionDocumentUnavailable {
		t.Fatal(r)
	}
}

// Ante la duda el perfil es importado y no arranca sin revisión.
func TestImportedMarkSurvivesOddHistory(t *testing.T) {
	for history, want := range map[string]bool{
		`[{"id":"legacy"}]`:                          true,
		`[7,{"id":"legacy"}]`:                        true,
		`[null,"x",[1],{"id":5},{},{"id":"legacy"}]`: true,
		`[{"big":1e999,"id":"legacy"}]`:              true,
		`{"legacy":{}}`:                              true,
		`"legacy"`:                                   true,
		`[{"id":"other"},7]`:                         false,
		`[]`:                                         false,
		`null`:                                       false,
	} {
		document := DefaultDocument()
		document.Profiles = []Profile{NewProfile("legacy", "Importado")}
		document.WailsImport = &Import{Source: "C:/qa/app-settings.json",
			Launcher: map[string]json.RawMessage{"launcherProfiles": json.RawMessage(`[]`)}}
		data := strings.Replace(string(encode(t, document)), `"launcherProfiles":[]`, `"launcherProfiles":`+history, 1)
		read, err := DocumentFromBytes([]byte(data))
		if err != nil {
			if history == `[{"big":1e999,"id":"legacy"}]` {
				continue // serde y Go pueden rechazar el documento entero
			}
			t.Fatal(history, err)
		}
		if read.Profiles[0].Imported != want {
			t.Error(history, "imported =", read.Profiles[0].Imported)
		}
	}
}
