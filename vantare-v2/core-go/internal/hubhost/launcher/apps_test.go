package launcher

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/hubhost/strict"
	engine "vantare/core/internal/launcher"
)

// tempDir es una carpeta temporal con su ruta real, sin nombres cortos.
func tempDir(t *testing.T) string {
	t.Helper()
	dir, err := engine.Canonicalize(t.TempDir())
	must(t, err)
	return strings.TrimPrefix(dir, `\\?\`)
}

func inert(t *testing.T, dir, name string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	write(t, path, []byte("inert QA fixture "+name))
	return path
}

func TestDialogIsSingleUseAndExpires(t *testing.T) {
	exe := inert(t, tempDir(t), "chosen.exe")
	var p picker
	deliver := func(id uint32, path *string, at int) (*PickedApp, error) {
		return p.complete(id, path, clock.Add(pickLifetime*time.Duration(at)))
	}
	_, err := deliver(7, &exe, 0)
	is(t, err, module.ErrDenied)
	must(t, p.request(7, nil, clock))
	is(t, p.request(8, nil, clock), module.ErrBusy)
	_, err = deliver(8, &exe, 0)
	is(t, err, module.ErrDenied)
	chosen, err := deliver(7, &exe, 0)
	must(t, err)
	_, err = deliver(7, &exe, 0)
	is(t, err, module.ErrDenied)
	must(t, p.request(9, nil, clock))
	_, err = deliver(9, &exe, 1)
	is(t, err, module.ErrDenied)
	must(t, p.request(10, nil, clock))
	if value, err := deliver(10, nil, 0); value != nil || err != nil {
		t.Errorf("cancelar: %v %v", value, err)
	}
	if p.pending.token != chosen.Token {
		t.Error("se perdió la elección")
	}
}

func TestPickerRejectsAndExpires(t *testing.T) {
	dir := tempDir(t)
	exe := inert(t, dir, "picked.exe")
	var p picker
	for _, bad := range []string{inert(t, dir, "picked.bat"), `\\server\share\app.exe`, exe + ":stream", exe + ".",
		exe + " ", filepath.Join(dir, "missing.exe"), dir, "relative.exe", strings.Repeat("x", pickPathMax+1), exe + "\x00",
		inert(t, dir, strings.Repeat("n", 200)+".txt")} {
		_, err := p.selected(&bad, nil, clock)
		is(t, err, module.ErrDenied)
	}
	if p.pending != nil {
		t.Fatal("un rechazo dejó elección")
	}
	selected, err := p.selected(&exe, nil, clock)
	must(t, err)
	if selected.Name != "picked" || selected.FileName != "picked.exe" {
		t.Errorf("%+v", selected)
	}
	_, err = p.path("forged", nil, clock)
	is(t, err, module.ErrDenied)
	_, err = p.path(selected.Token, nil, clock.Add(pickLifetime))
	is(t, err, module.ErrDenied)
	_, err = p.path(selected.Token, nil, clock)
	must(t, err)
	replacement, err := p.selected(&exe, nil, clock)
	must(t, err)
	_, err = p.path(selected.Token, nil, clock)
	is(t, err, module.ErrDenied)
	must(t, os.Remove(exe))
	_, err = p.path(replacement.Token, nil, clock)
	is(t, err, module.ErrDenied)
}

func saveNew(t *testing.T, p *picker, token string) string {
	t.Helper()
	path, _, data := fixture(t, nil)
	must(t, p.save(path, &AppDraft{Name: "QA canonical"}, &token, Revision(data), clock))
	apps := saved(t, path).Apps
	return *apps[len(apps)-1].Executable
}

func TestJunctionChoiceIsSavedCanonical(t *testing.T) {
	dir := tempDir(t)
	first, second, alias := filepath.Join(dir, "first"), filepath.Join(dir, "second"), filepath.Join(dir, "alias")
	for _, d := range []string{first, second} {
		must(t, os.Mkdir(d, 0o700))
		inert(t, d, "chosen.exe")
	}
	link := func(target string) {
		t.Helper()
		if out, err := exec.Command("cmd", "/D", "/C", "mklink", "/J", alias, target).CombinedOutput(); err != nil {
			t.Fatalf("mklink: %v %s", err, out)
		}
	}
	// Quita la unión sin seguirla, también si la prueba falla antes.
	t.Cleanup(func() { _ = os.Remove(alias) })
	link(first)
	var p picker
	through := filepath.Join(alias, "chosen.exe")
	selected, err := p.selected(&through, nil, clock)
	must(t, err)
	executable := saveNew(t, &p, selected.Token)
	if executable != filepath.Join(first, "chosen.exe") {
		t.Errorf("guardado %s", executable)
	}
	must(t, os.Remove(alias))
	link(second)
	untouched(t, executable, content(t, filepath.Join(first, "chosen.exe")))
}

func TestDraftCannotCarryArgumentsAndSavedOnesSurvive(t *testing.T) {
	path, document, _ := fixture(t, func(d *engine.Document) {
		d.Apps[0].Args = slices.Repeat([]string{strings.Repeat("private-argument", 500)}, 128)
	})
	value, err := getApp(path, &document.Apps[0].ID)
	must(t, err)
	if text := marshal(t, value); !value.HasCustomArguments || strings.Contains(text, "private-argument") || strings.Contains(text, `"args"`) {
		t.Error("los argumentos cruzan el contrato")
	}
	var draft AppDraft
	forged := strings.Replace(marshal(t, value.Draft), "{", `{"args":["--x"],`, 1)
	if strict.Unmarshal([]byte(forged), &draft) == nil {
		t.Error("admite args")
	}
	value.Draft.Name = "Nombre editado"
	must(t, (&picker{}).save(path, &value.Draft, nil, value.Revision, clock))
	after := saved(t, path)
	if !slices.Equal(after.Apps[0].Args, document.Apps[0].Args) || after.Apps[0].Name != "Nombre editado" {
		t.Error("no se conservó la app")
	}
}

func TestConflictKeepsTheSelectionAndSuccessConsumesIt(t *testing.T) {
	path, document, data := fixture(t, nil)
	exe := inert(t, tempDir(t), "qa.exe")
	var p picker
	selected, err := p.selected(&exe, nil, clock)
	must(t, err)
	draft := &AppDraft{Name: "QA", Favorite: true}
	is(t, p.save(path, draft, &selected.Token, strings.Repeat("0", 64), clock), errConflict)
	untouched(t, path, data)
	must(t, p.save(path, draft, &selected.Token, Revision(data), clock))
	after := content(t, path)
	if len(saved(t, path).Apps) != len(document.Apps)+1 {
		t.Error("falta la app")
	}
	is(t, p.save(path, draft, &selected.Token, Revision(after), clock), module.ErrDenied)
	untouched(t, path, after)
	view, err := catalog(path, &engine.Discovery{})
	must(t, err)
	if text := marshal(t, view); strings.Contains(text, "executable") || strings.Contains(text, "qa.exe") {
		t.Error("el catálogo enseña rutas")
	}
}

func TestSaveRejectsBadDrafts(t *testing.T) {
	path, _, data := fixture(t, nil)
	custom, token := "custom:1", "x"
	lmu := "lmu"
	for _, c := range []struct {
		draft AppDraft
		token *string
	}{
		{AppDraft{Name: " "}, nil}, {AppDraft{Name: strings.Repeat("x", nameMax+1)}, nil}, {AppDraft{Name: "a\x00"}, nil},
		{AppDraft{Name: "QA", UseDiscovery: true}, nil}, {AppDraft{Name: "QA", UseDiscovery: true, ID: &custom}, nil},
		{AppDraft{Name: "QA", UseDiscovery: true, ID: &lmu}, &token}, {AppDraft{Name: "QA"}, nil},
		{AppDraft{Name: "QA", ID: &custom}, nil},
	} {
		is(t, (&picker{}).save(path, &c.draft, c.token, Revision(data), clock), module.ErrDenied)
	}
	untouched(t, path, data)
}

func TestSelectionIsBoundToItsAppAndReplacingClearsOldArguments(t *testing.T) {
	path, document, data := fixture(t, func(d *engine.Document) {
		d.Apps[0].Args = []string{"private-old-argument"}
		args := func(a string) *engine.List[string] { return &engine.List[string]{a} }
		d.Profiles[0].Steps[0] = engine.Step{AppID: d.Apps[0].ID, ArgsOverride: args("private-first-profile")}
		d.Profiles[1].Steps[0] = engine.Step{AppID: d.Apps[0].ID, ArgsOverride: args("private-second-profile")}
		d.Profiles[0].Steps[1] = engine.Step{AppID: d.Apps[1].ID, ArgsOverride: args("private-other-app")}
	})
	exe := inert(t, tempDir(t), "chosen.exe")
	var p picker
	must(t, p.request(7, &document.Apps[0].ID, clock))
	selected, err := p.complete(7, &exe, clock)
	must(t, err)
	revision := Revision(data)
	other, err := getApp(path, &document.Apps[1].ID)
	must(t, err)
	wrong := other.Draft
	is(t, p.save(path, &wrong, &selected.Token, revision, clock), module.ErrDenied)
	wrong.ID = nil
	is(t, p.save(path, &wrong, &selected.Token, revision, clock), module.ErrDenied)
	editor, err := getApp(path, &document.Apps[0].ID)
	must(t, err)
	if !editor.HasCustomArguments || editor.CustomProfiles != 2 || strings.Contains(marshal(t, editor), "private-") {
		t.Errorf("%+v", editor)
	}
	is(t, p.save(path, &editor.Draft, &selected.Token, strings.Repeat("0", 64), clock), errConflict)
	untouched(t, path, data)
	must(t, p.save(path, &editor.Draft, &selected.Token, revision, clock))
	after := saved(t, path)
	if *after.Apps[0].Executable != exe || len(after.Apps[0].Args) != 0 || marshal(t, after.Apps[1]) != marshal(t, document.Apps[1]) {
		t.Errorf("app %s", marshal(t, after.Apps[0]))
	}
	for _, profile := range after.Profiles {
		for _, step := range profile.Steps {
			if step.AppID == document.Apps[0].ID && step.ArgsOverride != nil {
				t.Error("quedan argumentos del programa anterior")
			}
		}
	}
	if marshal(t, after.Profiles[0].Steps[1]) != marshal(t, document.Profiles[0].Steps[1]) {
		t.Error("cambió el paso de otra app")
	}
}

func TestDiscoveryResetClearsOnlyThatApp(t *testing.T) {
	exe := inert(t, tempDir(t), "old.exe")
	path, document, data := fixture(t, func(d *engine.Document) {
		d.Apps[0].Executable = &exe
		d.Profiles[0].Steps[0] = engine.Step{AppID: d.Apps[0].ID, ArgsOverride: &engine.List[string]{"private-step"}}
		d.Profiles[0].Steps[1] = engine.Step{AppID: d.Apps[1].ID, ArgsOverride: &engine.List[string]{"keep-other-app"}}
	})
	editor, err := getApp(path, &document.Apps[0].ID)
	must(t, err)
	if !editor.HasCustomArguments || editor.CustomProfiles != 1 {
		t.Errorf("%+v", editor)
	}
	editor.Draft.UseDiscovery = true
	is(t, (&picker{}).save(path, &editor.Draft, nil, strings.Repeat("0", 64), clock), errConflict)
	untouched(t, path, data)
	must(t, (&picker{}).save(path, &editor.Draft, nil, editor.Revision, clock))
	after := saved(t, path)
	if after.Apps[0].Executable != nil || after.Profiles[0].Steps[0].ArgsOverride != nil ||
		marshal(t, after.Profiles[0].Steps[1]) != marshal(t, document.Profiles[0].Steps[1]) {
		t.Error("reinicio de discovery incorrecto")
	}
}

func TestOfficialAndReferencedAppsCannotBeRemoved(t *testing.T) {
	path, _, data := fixture(t, nil)
	is(t, removeApp(path, "lmu", Revision(data)), module.ErrDenied)
	untouched(t, path, data)
	exe := inert(t, tempDir(t), "referenced.exe")
	path, _, data = fixture(t, func(d *engine.Document) {
		id, err := d.AddApp("QA", exe)
		must(t, err)
		d.Profiles[0].Steps[0].AppID = id
	})
	is(t, removeApp(path, "custom:1", Revision(data)), module.ErrDenied)
	untouched(t, path, data)
	must(t, favoriteApp(path, "custom:1", true, Revision(data)))
	if !saved(t, path).Apps[len(saved(t, path).Apps)-1].Favorite {
		t.Error("sin favorito")
	}
	is(t, favoriteApp(path, "nope", true, Revision(content(t, path))), module.ErrDenied)
}

func TestCatalogMatchesTheHubFixture(t *testing.T) {
	path, document, _ := fixture(t, func(d *engine.Document) {
		executable := `C:/QA/vantare.exe`
		d.Apps = append(d.Apps, engine.App{ID: "custom:vantare", Name: "Vantare Overlay", Executable: &executable})
	})
	found := available(document.Apps)
	observed, err := catalog(path, &found)
	must(t, err)
	var want catalogView
	data, err := os.ReadFile("../../../../hub-web/fixtures/launcher-apps.json")
	must(t, err)
	must(t, strict.Unmarshal(data, &want))
	sorted := func(apps []catalogApp) string {
		apps = slices.Clone(apps)
		slices.SortFunc(apps, func(a, b catalogApp) int { return strings.Compare(a.ID, b.ID) })
		return marshal(t, apps)
	}
	// El fixture lo comparte el anfitrión antiguo en Rust, que no conoce ACC.
	isAcc := func(app catalogApp) bool { return app.ID == "acc" }
	if !slices.ContainsFunc(observed.Apps, isAcc) {
		t.Error("el catálogo no trae ACC")
	}
	observed.Apps = slices.DeleteFunc(observed.Apps, isAcc)
	if sorted(observed.Apps) != sorted(want.Apps) || observed.Scanning {
		t.Errorf("%s\n%s", sorted(observed.Apps), sorted(want.Apps))
	}
}
