package launcher

import (
	"slices"
	"strconv"
	"strings"
	"testing"

	"vantare/core/internal/hubhost"
	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/hubhost/strict"
	engine "vantare/core/internal/launcher"
)

var zero = strings.Repeat("0", 64)

func args(values ...string) *engine.List[string] {
	list := engine.List[string](values)
	return &list
}

// prepared guarda un borrador como lo hace el módulo.
func saveWith(path string, draft Draft, revision, reserved string, keys *stepKeys, document engine.Document) error {
	found := available(document.Apps)
	return save(path, &draft, revision, &found, reserved, keys)
}

// editing aplica el borrador sobre una copia del documento.
func editing(t *testing.T, document engine.Document, draft Draft, reserved string, keys *stepKeys) (engine.Document, error) {
	t.Helper()
	copied, err := engine.DocumentFromBytes([]byte(marshal(t, document)))
	must(t, err)
	found := available(document.Apps)
	err = apply(&copied, &draft, &found, reserved, keys)
	return copied, err
}

func issued(t *testing.T, profile engine.Profile, revision string) (Draft, stepKeys) {
	t.Helper()
	draft := draftOf(&profile)
	keys, err := issue(revision, &draft)
	must(t, err)
	return draft, keys
}

func clone(d Draft) Draft {
	d.Steps = slices.Clone(d.Steps)
	return d
}

func TestWireRejectsPathsArgumentsAndBadKeys(t *testing.T) {
	var draft Draft
	forged := strings.Replace(marshal(t, newDraft()), "{", `{"executable":"D:/QA/x.exe",`, 1)
	if strict.Unmarshal([]byte(forged), &draft) == nil {
		t.Error("admite executable")
	}
	step := `{"key":null,"appId":"lmu","delaySeconds":0,"hasCustomArguments":false}`
	for text, ok := range map[string]bool{
		step: true,
		strings.Replace(step, "null", `"`+strings.Repeat("a", 64)+`"`, 1):                     true,
		strings.Replace(step, "null", `"`+strings.Repeat("A", 64)+`"`, 1):                     false,
		strings.Replace(step, "null", `"`+strings.Repeat("a", 63)+`"`, 1):                     false,
		strings.Replace(step, "null", `"`+strings.Repeat("g", 64)+`"`, 1):                     false,
		strings.Replace(step, "null", `7`, 1):                                                 false,
		strings.Replace(step, `"key":null,`, "", 1):                                           false,
		strings.Replace(step, "{", `{"path":"D:/x.exe",`, 1):                                  false,
		strings.Replace(step, "{", `{"argsOverride":["--renderer-cmd-prefix=untrusted"],`, 1): false,
	} {
		var s Step
		if got := strict.Unmarshal([]byte(text), &s) == nil; got != ok {
			t.Errorf("%s: %v", text, got)
		}
	}
	for _, bad := range []string{`{"option":"retries","value":2,"x":1}`, `{"option":"retries"}`, `{"option":"nope","value":1}`,
		`{"option":"retries","value":256}`, `{"option":"failure","value":"maybe"}`, `{"option":"startup","value":null}`} {
		var option Option
		if strict.Unmarshal([]byte(bad), &option) == nil {
			t.Errorf("admite %s", bad)
		}
	}
	var close closeChoice
	if close.UnmarshalJSON([]byte(`"close-started"`)) == nil {
		t.Error("admite close-started")
	}
}

func TestArgumentsNeverCrossAndOnlyMatchingStepsKeepThem(t *testing.T) {
	_, document, _ := fixture(t, func(d *engine.Document) { d.Profiles[0].Steps[0].ArgsOverride = args("--existing-private-argument") })
	draft, keys := issued(t, document.Profiles[0], zero)
	if text := marshal(t, draft); !draft.Steps[0].HasCustomArguments || strings.Contains(text, "private") || strings.Contains(text, "argsOverride") {
		t.Fatal(text)
	}
	draft.Steps[0].HasCustomArguments = false
	after, err := editing(t, document, draft, "", &keys)
	must(t, err)
	if !slices.Equal(*after.Profiles[0].Steps[0].ArgsOverride, []string{"--existing-private-argument"}) {
		t.Error("perdidos")
	}
	draft.Advanced, draft.Steps[0].AppID = true, "obs"
	draft.Steps = append(draft.Steps, Step{AppID: "lmu", HasCustomArguments: true})
	after, err = editing(t, after, draft, "", &keys)
	must(t, err)
	steps := after.Profiles[0].Steps
	if steps[0].ArgsOverride != nil || steps[len(steps)-1].ArgsOverride != nil {
		t.Error("los argumentos pasaron a otro paso")
	}
}

func TestOpaqueKeysFollowTheirStep(t *testing.T) {
	_, document, _ := fixture(t, func(d *engine.Document) {
		first := d.Profiles[0].Steps[0]
		first.ArgsOverride = args("private-first")
		second := first
		second.ArgsOverride = args("private-second")
		d.Profiles[0].Advanced, d.Profiles[0].Steps = true, []engine.Step{first, second}
	})
	draft, keys := issued(t, document.Profiles[0], zero)
	stepArgs := func(change func(*Draft)) []string {
		t.Helper()
		value := clone(draft)
		change(&value)
		after, err := editing(t, document, value, "", &keys)
		must(t, err)
		var out []string
		for _, s := range after.Profiles[0].Steps {
			if s.ArgsOverride == nil {
				out = append(out, "")
			} else {
				out = append(out, strings.Join(*s.ArgsOverride, " "))
			}
		}
		return out
	}
	for name, c := range map[string]struct {
		change func(*Draft)
		want   []string
	}{
		"intercambio": {func(d *Draft) { slices.Reverse(d.Steps) }, []string{"private-second", "private-first"}},
		"inserción":   {func(d *Draft) { d.Steps = slices.Insert(d.Steps, 0, Step{AppID: "lmu"}) }, []string{"", "private-first", "private-second"}},
		"otra app":    {func(d *Draft) { d.Steps[0].AppID = "obs" }, []string{"", "private-second"}},
	} {
		if got := stepArgs(c.change); !slices.Equal(got, c.want) {
			t.Errorf("%s: %q", name, got)
		}
	}
}

func TestInventedRepeatedAndForeignKeysAreRejected(t *testing.T) {
	_, document, _ := fixture(t, nil)
	draft, keys := issued(t, document.Profiles[0], zero)
	reject := func(value Draft, keys *stepKeys) {
		t.Helper()
		after, err := editing(t, document, value, "", keys)
		is(t, err, module.ErrDenied)
		if marshal(t, after) != marshal(t, document) {
			t.Error("cambió")
		}
	}
	forged := clone(draft)
	invented := stepKey(strings.Repeat("f", 64))
	forged.Steps[0].Key = &invented
	reject(forged, &keys)
	repeated := clone(draft)
	repeated.Steps[1].Key = draft.Steps[0].Key
	reject(repeated, &keys)
	reject(draft, nil)
	_, other := issued(t, document.Profiles[0], strings.Repeat("1", 64))
	if other.matches(draft.ID, zero) {
		t.Error("otra revisión")
	}
	reject(draft, &other)
}

func TestKeysFromAnotherReadProfileOrRevisionNeverWrite(t *testing.T) {
	path, document, data := fixture(t, nil)
	var keys stepKeys
	first, err := keys.read(path, &document.Profiles[0].ID)
	must(t, err)
	other, err := (&stepKeys{}).read(path, &document.Profiles[1].ID)
	must(t, err)
	draft := other.Draft
	draft.Steps[0].Key = first.Draft.Steps[0].Key
	is(t, saveWith(path, draft, other.Revision, "", &keys, document), module.ErrDenied)
	missing := "missing"
	_, err = keys.read(path, &missing)
	is(t, err, module.ErrDenied)
	is(t, saveWith(path, first.Draft, first.Revision, "", &keys, document), module.ErrDenied)
	untouched(t, path, data)

	old, err := keys.read(path, &document.Profiles[0].ID)
	must(t, err)
	changedDocument := saved(t, path)
	changedDocument.Profiles[1].Name = "Cambio ajeno"
	changed := []byte(marshal(t, changedDocument))
	write(t, path, changed)
	is(t, saveWith(path, old.Draft, Revision(changed), "", &keys, document), module.ErrDenied)
	fresh, err := keys.read(path, &document.Profiles[0].ID)
	must(t, err)
	is(t, saveWith(path, old.Draft, fresh.Revision, "", &keys, document), module.ErrDenied)
	untouched(t, path, changed)
	must(t, saveWith(path, fresh.Draft, fresh.Revision, "", &keys, document))
}

func TestEditorProtectsMissingMalformedAndFutureDocuments(t *testing.T) {
	_, document, _ := fixture(t, nil)
	draft := draftOf(&document.Profiles[0])
	path := t.TempDir() + "/launcher.json"
	check := func() {
		t.Helper()
		_, err := (&stepKeys{}).read(path, &document.Profiles[0].ID)
		is(t, err, module.ErrProtected)
		is(t, saveWith(path, draft, zero, "", nil, document), module.ErrProtected)
		_, err = getApp(path, nil)
		is(t, err, module.ErrProtected)
		_, err = catalog(path, nil)
		is(t, err, module.ErrProtected)
	}
	check()
	absent(t, path)
	for _, data := range []string{"{", `{"version":999}`} {
		write(t, path, []byte(data))
		check()
		untouched(t, path, []byte(data))
	}
}

func TestLargeArgumentsStayPrivateAndOversizedProfilesAreProtected(t *testing.T) {
	path, document, data := fixture(t, func(d *engine.Document) {
		repeated := d.Profiles[0].Steps[0]
		d.Profiles[0].Steps = append(d.Profiles[0].Steps, repeated, repeated)
		for i := range d.Profiles[0].Steps {
			d.Profiles[0].Steps[i].ArgsOverride = args(slices.Repeat([]string{strings.Repeat("x", 8192-128)}, 128)...)
		}
	})
	if len(data) <= 4<<20 {
		t.Fatal("fixture pequeña")
	}
	view, err := (&stepKeys{}).read(path, &document.Profiles[0].ID)
	must(t, err)
	if len(marshal(t, view)) >= hubhost.Limit || slices.ContainsFunc(view.Draft.Steps, func(s Step) bool { return !s.HasCustomArguments }) {
		t.Error("vista")
	}
	untouched(t, path, data)
	path, document, data = fixture(t, func(d *engine.Document) { d.Profiles[0].Description = strings.Repeat("x", 2<<20) })
	_, err = (&stepKeys{}).read(path, &document.Profiles[0].ID)
	is(t, err, module.ErrProtected)
	untouched(t, path, data)
}

func TestSavePreservesStatisticsAndOtherProfiles(t *testing.T) {
	_, document, _ := fixture(t, func(d *engine.Document) {
		d.Profiles[0].LaunchCount, d.Profiles[0].Imported = 9, true
		d.Profiles[1].FirstStepDelay = 23
		d.Profiles[1].Favorite, d.Profiles[1].LaunchOnWindowsStartup = true, true
	})
	draft := draftOf(&document.Profiles[0])
	draft.Name, draft.Favorite, draft.Startup = "Editado", true, true
	after, err := editing(t, document, draft, "", nil)
	must(t, err)
	p, other := after.Profiles[0], after.Profiles[1]
	if p.LaunchCount != 9 || !p.Imported || !p.LaunchOnWindowsStartup || !p.Favorite || !other.Favorite ||
		other.LaunchOnWindowsStartup || other.FirstStepDelay != 23 {
		t.Errorf("%s", marshal(t, after.Profiles))
	}
}

func TestInvalidDraftsNeverChangeTheDocument(t *testing.T) {
	_, document, _ := fixture(t, func(d *engine.Document) { d.Profiles[1].Hotkey = "ctrl+shift+1" })
	changes := map[string]func(*Draft){
		"sin nombre": func(d *Draft) { d.Name = "" }, "NUL": func(d *Draft) { d.Name = "bad\x00name" },
		"descripción": func(d *Draft) { d.Description = "a\x00" }, "notas": func(d *Draft) { d.Notes = "a\x00" },
		"app repetida": func(d *Draft) { d.Steps = append(d.Steps, d.Steps[0]) },
		"app ajena":    func(d *Draft) { d.Steps[0].AppID = "untrusted" },
		"pasos":        func(d *Draft) { d.Advanced, d.Steps = true, slices.Repeat(d.Steps[:1], stepsMax+1) },
		"sin pasos":    func(d *Draft) { d.Steps = []Step{} },
		"atajo usado":  func(d *Draft) { d.Hotkey = "ctrl+shift+1" },
		"reservado":    func(d *Draft) { d.Hotkey = "ctrl+c" },
		"atajo largo":  func(d *Draft) { d.Hotkey = "ctrl+shift+2" + strings.Repeat(" ", hotkeyMax) },
		"reintentos":   func(d *Draft) { d.Policy.Retries = retriesMax + 1 },
		"nombre largo": func(d *Draft) { d.Name = strings.Repeat("x", nameMax+1) },
		"descr. larga": func(d *Draft) { d.Description = strings.Repeat("x", descriptionMax+1) },
		"notas largas": func(d *Draft) { d.Notes = strings.Repeat("x", notesMax+1) },
		"sin id":       func(d *Draft) { d.ID = nil },
	}
	for name, change := range changes {
		draft := draftOf(&document.Profiles[0])
		change(&draft)
		after, err := editing(t, document, draft, "", nil)
		if err != module.ErrDenied || marshal(t, after) != marshal(t, document) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// El límite exacto sí entra.
	draft := draftOf(&document.Profiles[0])
	draft.Name, draft.Description, draft.Notes = strings.Repeat("x", nameMax), strings.Repeat("x", descriptionMax), strings.Repeat("x", notesMax)
	draft.Policy.FirstStepDelay, draft.Policy.Retries = ^uint32(0), retriesMax
	after, err := editing(t, document, draft, "", nil)
	must(t, err)
	if after.Profiles[0].EffectivePolicy().FirstStepDelay != ^uint32(0) {
		t.Error("espera")
	}
}

func TestOnlyTheReservedIDCreatesAProfile(t *testing.T) {
	_, document, _ := fixture(t, nil)
	draft := draftOf(&document.Profiles[0])
	reserved := "profile-reserved"
	draft.ID, draft.Name = &reserved, "Mi perfil"
	_, err := editing(t, document, draft, "", nil)
	is(t, err, module.ErrDenied)
	after, err := editing(t, document, draft, reserved, nil)
	must(t, err)
	draft.Name = "Reintento"
	after, err = editing(t, after, draft, reserved, nil)
	must(t, err)
	if len(after.Profiles) != len(document.Profiles)+1 || after.Profiles[len(after.Profiles)-1].Name != "Reintento" {
		t.Error("el reintento duplicó")
	}
}

func TestConflictHasNoEffectAndRetryUsesTheCurrentRevision(t *testing.T) {
	path, document, _ := fixture(t, nil)
	draft := draftOf(&document.Profiles[0])
	draft.Name = "Cambio propio"
	stale := Revision(content(t, path))
	concurrent := saved(t, path)
	concurrent.Profiles[1].Name = "Cambio ajeno"
	changed := []byte(marshal(t, concurrent))
	write(t, path, changed)
	is(t, saveWith(path, draft, stale, "", nil, document), errConflict)
	untouched(t, path, changed)
	must(t, saveWith(path, draft, Revision(changed), "", nil, document))
	after := saved(t, path)
	if after.Profiles[0].Name != "Cambio propio" || after.Profiles[1].Name != "Cambio ajeno" {
		t.Error("se perdió un cambio")
	}
}

func duplicateFixture(t *testing.T) (string, engine.Document, []byte) {
	return fixture(t, func(d *engine.Document) {
		p := &d.Profiles[0]
		p.Advanced, p.Imported, p.Favorite, p.Hotkey, p.LaunchOnWindowsStartup = true, true, true, "ctrl+shift+1", true
		last := "QA-only"
		p.LaunchCount, p.LastLaunchedAt, p.AvgChainDurationMs = 77, &last, 99
		p.Steps[0].ArgsOverride = args("--qa-private-first")
		repeated, empty := p.Steps[0], p.Steps[0]
		repeated.ArgsOverride, empty.ArgsOverride = args("--qa-private-second"), args()
		p.Steps = append(p.Steps, repeated, empty)
	})
}

func TestPreparingACopyWritesNothing(t *testing.T) {
	path, document, data := duplicateFixture(t)
	var keys stepKeys
	value, err := keys.prepare(path, document.Profiles[0].ID, Revision(data))
	must(t, err)
	d := value.Draft
	if value.BaseRevision != Revision(data) || d.Name != document.Profiles[0].Name+" (copia)" || d.Favorite || d.Startup ||
		d.Hotkey != "" || *d.ID == document.Profiles[0].ID || slices.ContainsFunc(d.Steps, func(s Step) bool { return s.Key == nil }) {
		t.Errorf("%s", marshal(t, value))
	}
	if text := marshal(t, value); strings.Contains(text, "qa-private") || strings.Contains(text, "launchCount") {
		t.Error("fuga")
	}
	untouched(t, path, data)
	_, err = (&stepKeys{}).read(path, d.ID)
	is(t, err, module.ErrDenied)
}

func TestPreparedCopySavesOnceWithPrivateSteps(t *testing.T) {
	path, document, data := duplicateFixture(t)
	var keys stepKeys
	value, err := keys.prepare(path, document.Profiles[0].ID, Revision(data))
	must(t, err)
	draft := value.Draft
	draft.Name, draft.Notes = "Mi copia editada", "Edición local"
	slices.Reverse(draft.Steps)
	save := func() error { return saveWith(path, draft, value.BaseRevision, *draft.ID, &keys, document) }
	must(t, save())
	after := saved(t, path)
	copied := after.Profiles[len(after.Profiles)-1]
	if len(after.Profiles) != len(document.Profiles)+1 || marshal(t, after.Profiles[0]) != marshal(t, document.Profiles[0]) ||
		copied.Name != draft.Name || copied.Notes != draft.Notes || !copied.Imported || copied.Favorite ||
		copied.LaunchOnWindowsStartup || copied.Hotkey != "" || copied.LaunchCount != 0 || copied.LastLaunchedAt != nil || copied.AvgChainDurationMs != 0 {
		t.Errorf("%s", marshal(t, copied))
	}
	for i, step := range copied.Steps {
		if want := document.Profiles[0].Steps[len(copied.Steps)-1-i]; marshal(t, step.ArgsOverride) != marshal(t, want.ArgsOverride) {
			t.Errorf("paso %d", i)
		}
	}
	bytes := content(t, path)
	is(t, save(), module.ErrRejected)
	untouched(t, path, bytes)
}

func TestStaleOrProtectedOriginRejectsTheCopy(t *testing.T) {
	path, document, data := duplicateFixture(t)
	source, revision := document.Profiles[0].ID, Revision(data)
	var keys stepKeys
	value, err := keys.prepare(path, source, revision)
	must(t, err)
	changedDocument := saved(t, path)
	changedDocument.Profiles[0].Name = "Origen cambiado"
	changed := []byte(marshal(t, changedDocument))
	write(t, path, changed)
	is(t, saveWith(path, value.Draft, revision, *value.Draft.ID, &keys, document), module.ErrRejected)
	untouched(t, path, changed)
	_, err = keys.prepare(path, source, revision)
	is(t, err, module.ErrRejected)
	if keys.prepared != nil {
		t.Error("queda la reserva")
	}
	write(t, path, []byte("{broken"))
	_, err = keys.prepare(path, source, revision)
	is(t, err, module.ErrRejected)
	_, err = keys.prepare(path, source, Revision([]byte("{broken")))
	is(t, err, module.ErrProtected)
	untouched(t, path, []byte("{broken"))
}

func TestCopyCapabilitiesAreSingleUse(t *testing.T) {
	path, document, data := duplicateFixture(t)
	source, revision := document.Profiles[0].ID, Revision(data)
	var keys stepKeys
	original, err := keys.read(path, &source)
	must(t, err)
	first, err := keys.prepare(path, source, revision)
	must(t, err)
	reject := func(draft Draft) {
		t.Helper()
		is(t, saveWith(path, draft, revision, *first.Draft.ID, &keys, document), module.ErrDenied)
	}
	borrowed := clone(first.Draft)
	borrowed.Steps[0].Key = original.Draft.Steps[0].Key
	reject(borrowed)
	repeated := clone(first.Draft)
	repeated.Steps[1].Key = first.Draft.Steps[0].Key
	reject(repeated)
	forged := clone(first.Draft)
	forged.ID = &source
	reject(forged)
	second, err := keys.prepare(path, source, revision)
	must(t, err)
	if *first.Draft.ID == *second.Draft.ID {
		t.Error("mismo ID")
	}
	reject(first.Draft)
	_, err = keys.prepare(path, "missing", revision)
	is(t, err, module.ErrDenied)
	is(t, saveWith(path, second.Draft, revision, *second.Draft.ID, &keys, document), module.ErrDenied)
	untouched(t, path, data)
}

func TestCopyLimitsAndDeletedOriginFailClosed(t *testing.T) {
	for name, change := range map[string]func(*engine.Document){
		"nombre": func(d *engine.Document) { d.Profiles[0].Name = strings.Repeat("x", nameMax) },
		"lleno": func(d *engine.Document) {
			for i := len(d.Profiles); i < profileLimit; i++ {
				d.Profiles = append(d.Profiles, d.Profiles[0].Duplicate("qa-"+strconv.Itoa(i)))
			}
		},
	} {
		path, document, data := fixture(t, change)
		_, err := (&stepKeys{}).prepare(path, document.Profiles[0].ID, Revision(data))
		is(t, err, module.ErrDenied)
		if err := duplicate(&document, document.Profiles[0].ID); err != module.ErrDenied {
			t.Errorf("%s: %v", name, err)
		}
		untouched(t, path, data)
	}
	path := t.TempDir() + "/launcher.json"
	_, err := (&stepKeys{}).prepare(path, "creator", zero)
	is(t, err, module.ErrRejected)
	_, err = (&stepKeys{}).prepare(path, "creator", Revision(nil))
	is(t, err, module.ErrProtected)
	_, err = (&stepKeys{}).prepare(`\\server\share\launcher.json`, "creator", zero)
	is(t, err, module.ErrDenied)
	absent(t, path)
}

func TestUnprojectableCopyRevokesThePreviousOne(t *testing.T) {
	path, document, data := duplicateFixture(t)
	source := document.Profiles[0].ID
	var keys stepKeys
	value, err := keys.prepare(path, source, Revision(data))
	must(t, err)
	big := saved(t, path)
	big.Profiles[0].Notes = strings.Repeat("x", hubhost.Limit)
	bytes := []byte(marshal(t, big))
	write(t, path, bytes)
	_, err = keys.prepare(path, source, Revision(bytes))
	is(t, err, module.ErrProtected)
	write(t, path, data)
	is(t, saveWith(path, value.Draft, value.BaseRevision, *value.Draft.ID, &keys, document), module.ErrDenied)
	untouched(t, path, data)
}

func TestPreparedReplyRefusesMissingOrReusedCapabilities(t *testing.T) {
	value := prepared{zero, newDraft()}
	is(t, checkPrepared(value), module.ErrProtected)
	id := "copy-qa"
	value.Draft.ID, value.Draft.Steps = &id, []Step{{AppID: "lmu"}}
	is(t, checkPrepared(value), module.ErrProtected)
	key := stepKey(strings.Repeat("b", 64))
	value.Draft.Steps = []Step{{Key: &key, AppID: "lmu"}, {Key: &key, AppID: "lmu"}}
	is(t, checkPrepared(value), module.ErrProtected)
	value.Draft.Steps = value.Draft.Steps[:1]
	must(t, checkPrepared(value))
	value.Draft.Notes = strings.Repeat("x", notesMax+1)
	is(t, checkPrepared(value), module.ErrProtected)
	value.Draft.Notes, value.Draft.Description = "", "a\x00"
	is(t, checkPrepared(value), module.ErrProtected)
}
