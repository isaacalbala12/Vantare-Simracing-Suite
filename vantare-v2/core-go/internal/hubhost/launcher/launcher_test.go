package launcher

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"vantare/core/internal/hubhost"
	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/ipc"
	"vantare/core/internal/jsonx"
	engine "vantare/core/internal/launcher"
)

var clock = time.UnixMilli(1_700_000_000_123)

func marshal(t *testing.T, v any) string {
	t.Helper()
	data, err := jsonx.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func is(t *testing.T, got, want error) {
	t.Helper()
	if !errors.Is(got, want) {
		t.Errorf("error %v, quiero %v", got, want)
	}
}

func write(t *testing.T, path string, data []byte) {
	t.Helper()
	must(t, os.WriteFile(path, data, 0o600))
}

func content(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	must(t, err)
	return data
}

func untouched(t *testing.T, path string, want []byte) {
	t.Helper()
	if got := content(t, path); string(got) != string(want) {
		t.Error("el documento cambió")
	}
}

func absent(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); err == nil {
		t.Errorf("existe %s", path)
	}
}

// fixture escribe el documento de primera apertura con los cambios de change.
func fixture(t *testing.T, change func(*engine.Document)) (string, engine.Document, []byte) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "launcher.json")
	document := engine.FreshInstall()
	if change != nil {
		change(&document)
	}
	data := []byte(marshal(t, document))
	write(t, path, data)
	parsed, err := engine.DocumentFromBytes(data)
	must(t, err)
	return path, parsed, data
}

func saved(t *testing.T, path string) engine.Document {
	t.Helper()
	document, err := engine.DocumentFromBytes(content(t, path))
	must(t, err)
	return document
}

func available(apps []engine.App) engine.Discovery {
	var found engine.Discovery
	for _, app := range apps {
		found.Apps = append(found.Apps, engine.Detected{ID: app.ID,
			Availability: engine.Availability{Found: true, Installed: true, Launchable: true}})
	}
	return found
}

// ready es un lector con el discovery de la revisión actual ya hecho.
func ready(t *testing.T, path string) *reader {
	t.Helper()
	r := &reader{path: path, now: time.Now, discover: available}
	if data, document, err := Open(path); err == nil && data != nil {
		r.opened, r.scanned, r.found = true, Revision(data), available(document.Apps)
	}
	return r
}

func status(t *testing.T, path string, s ipc.LauncherStatus) {
	t.Helper()
	s.Version = ipc.LauncherVersion
	if s.UpdatedMs == 0 {
		s.UpdatedMs = uint64(time.Now().UnixMilli())
	}
	if s.Profiles == nil {
		s.Profiles = []ipc.Registration{}
	}
	write(t, ipc.LauncherStatusPath(path), []byte(marshal(t, s)))
}

func queuedRequest(t *testing.T, path string) ipc.LauncherRequest {
	t.Helper()
	var request ipc.LauncherRequest
	must(t, json.Unmarshal(content(t, ipc.LauncherRequestPath(path)), &request))
	return request
}

var verified = module.CoreStatus{Rights: module.Connected, Access: module.AccessView{Verified: true}}

func TestProjectionHidesPathsAndArguments(t *testing.T) {
	_, document, _ := fixture(t, func(d *engine.Document) {
		executable := `C:\Users\x\a.exe`
		d.Apps = append(d.Apps, engine.App{ID: "custom:1", Name: "QA", Executable: &executable,
			Args: []string{"--qa-private-argument", "C:/Users/x/private.json"}})
		d.Profiles[0].Steps = append(d.Profiles[0].Steps, engine.Step{AppID: "custom:1"})
		d.Profiles[0].Imported = true
		d.Profiles = append(d.Profiles, d.Profiles[0].Duplicate("qa-copy"))
	})
	view := project([]byte("revision"), &document, &engine.Discovery{}, nil, false)
	text := marshal(t, view)
	for _, forbidden := range []string{"executable", "args", "wails", "source", "path", "Users", `\\`, ":/", "--qa-private"} {
		if strings.Contains(text, forbidden) {
			t.Errorf("la vista lleva %q", forbidden)
		}
	}
	got := []bool{view.Profiles[0].Imported, view.Profiles[1].Imported, view.Profiles[2].Imported}
	if !slices.Equal(got, []bool{true, false, true}) || slices.ContainsFunc(view.Profiles, func(p Profile) bool { return p.Launchable }) {
		t.Errorf("vista %s", text)
	}
}

func TestOversizedViewIsProtectedNotTruncated(t *testing.T) {
	cases := map[string]func(*engine.Document){
		"pasos": func(d *engine.Document) {
			id := "custom:" + strings.Repeat("x", idLimit-len("custom:"))
			executable := `C:\QA\a.exe`
			d.Apps = append(d.Apps, engine.App{ID: id, Name: "QA", Executable: &executable})
			profile := d.Profiles[0]
			profile.Steps = slices.Repeat([]engine.Step{{AppID: id}}, stepsMax)
			d.Profiles = nil
			for i := range profileLimit {
				copied := profile
				copied.ID = "profile:" + string(rune('A'+i))
				d.Profiles = append(d.Profiles, copied)
			}
		},
		"descripción": func(d *engine.Document) { d.Profiles[0].Description = strings.Repeat("x", 2<<20) },
	}
	for name, change := range cases {
		path, _, data := fixture(t, change)
		view := Read(path, clock)
		if !view.Protected || len(view.Profiles) != 0 || len(view.Apps) != 0 || !view.Exists {
			t.Errorf("%s: %+v", name, view.Protected)
		}
		for _, message := range []func() (json.RawMessage, error){
			func() (json.RawMessage, error) {
				return module.Response(^uint32(0), "launcher.get", module.ValueOf(view))
			},
			func() (json.RawMessage, error) { return module.Failure(^uint32(0), Conflict(view)) },
			func() (json.RawMessage, error) { return module.Event("launcher", module.ValueOf(view)) },
		} {
			frame, err := message()
			must(t, err)
			if len(frame) > hubhost.Limit {
				t.Errorf("%s: trama de %d", name, len(frame))
			}
		}
		untouched(t, path, data)
	}
}

func TestReadNeverCreatesOrRepairs(t *testing.T) {
	path := filepath.Join(t.TempDir(), "launcher.json")
	if view := Read(path, clock); view.Exists || view.Revision != Revision(nil) {
		t.Errorf("ausente: %+v", view)
	}
	absent(t, path)
	for _, data := range []string{"{", `{"version":999}`} {
		write(t, path, []byte(data))
		if view := Read(path, clock); !view.Protected || !view.Exists {
			t.Errorf("%s: %+v", data, view)
		}
		untouched(t, path, []byte(data))
	}
	_, _, err := Open(`\\server\share\launcher.json`)
	is(t, err, module.ErrDenied)
	is(t, initialize(`\\server\share\launcher.json`), module.ErrDenied)
}

func TestLaunchRejections(t *testing.T) {
	path, _, data := fixture(t, func(d *engine.Document) { d.Profiles[0].Steps = nil })
	for _, id := range []string{"bad\x00id", strings.Repeat("x", idLimit+1), "creator", ""} {
		is(t, ready(t, path).launch(verified, id, Revision(data)), module.ErrDenied)
	}
	untouched(t, path, data)
	protected := []byte(`{"version":999}`)
	write(t, path, protected)
	is(t, ready(t, path).launch(verified, "creator", Revision(data)), module.ErrProtected)
	absent(t, ipc.LauncherRequestPath(path))

	denied := []module.CoreStatus{{}, {Rights: module.Connected}, verified, verified}
	denied[2].Access.Blocked = true
	denied[3].Live = true
	for _, core := range denied {
		is(t, ready(t, "missing").launch(core, "creator", ""), module.ErrDenied)
	}
}

func TestLaunchChecksRevisionResidentAndExclusiveMailbox(t *testing.T) {
	path, _, data := fixture(t, nil)
	r, revision := ready(t, path), Revision(data)
	is(t, r.launch(verified, "creator", "old"), errConflict)
	is(t, r.launch(verified, "unknown", revision), module.ErrDenied)
	is(t, r.launch(verified, "creator", revision), module.ErrCoreUnavailable)
	status(t, path, ipc.LauncherStatus{Running: true})
	is(t, r.launch(verified, "creator", revision), module.ErrBusy)
	status(t, path, ipc.LauncherStatus{})
	must(t, r.launch(verified, "creator", revision))
	if q := queuedRequest(t, path); q.Launch == nil || q.Launch.Profile != "creator" {
		t.Errorf("orden %+v", q)
	}
	queued := content(t, ipc.LauncherRequestPath(path))
	is(t, r.launch(verified, "pro", revision), module.ErrBusy)
	untouched(t, ipc.LauncherRequestPath(path), queued)
	untouched(t, path, data)
	unscanned := &reader{path: path, now: time.Now}
	is(t, unscanned.launch(verified, "creator", revision), module.ErrBusy)
}

func observation() ipc.AccountObservation {
	return ipc.AccountObservation{Generation: ipc.AccountGeneration(strings.Repeat("a", 64)), Policy: ipc.Policy{
		Version: ipc.ControlVersion, Epoch: 1, Revision: 1, CheckedAtMs: uint64(time.Now().UnixMilli()),
		State: ipc.AccessState{Kind: ipc.AccessStateActive}, Catalog: ipc.CatalogAccessFree,
	}}
}

func TestCheckedLaunchRejectsAccountAndPolicyBeforeTheMailbox(t *testing.T) {
	r := ready(t, filepath.Join(t.TempDir(), "launcher.json"))
	armed := observation().Generation
	_, err := r.launchChecked(nil, armed, "qa", "", "")
	is(t, err, module.ErrCoreUnavailable)
	for _, change := range []func(*ipc.AccountObservation){
		func(o *ipc.AccountObservation) { o.Generation = ipc.AccountGeneration(strings.Repeat("b", 64)) },
		func(o *ipc.AccountObservation) { o.Policy.Live = true },
		func(o *ipc.AccountObservation) { o.Policy.State.Kind = ipc.AccessStateNoCredential },
		func(o *ipc.AccountObservation) { o.Policy.CheckedAtMs -= 2000 },
	} {
		current := observation()
		change(&current)
		_, err := r.launchChecked(&current, armed, "qa", "", "")
		is(t, err, module.ErrDenied)
	}
	absent(t, ipc.LauncherRequestPath(r.path))
	for _, bad := range []string{"", "a", strings.Repeat("A", 64), strings.Repeat("g", 64)} {
		_, err := generation(bad)
		is(t, err, module.ErrDenied)
	}
}

func TestCheckedLaunchQueuesExactArmedValues(t *testing.T) {
	path, _, data := fixture(t, nil)
	r, revision := ready(t, path), Revision(data)
	instance := ipc.ResidentInstance(strings.Repeat("b", 64))
	extension := &ipc.ExecutionStatus{Instance: instance, Capabilities: []ipc.Capability{ipc.CapabilityTypedTerminal},
		FirstRetainedSeq: 1, Events: []ipc.ExecutionEvent{}}
	attempt := func(want error, armedInstance string) {
		t.Helper()
		o := observation()
		_, err := r.launchChecked(&o, o.Generation, "creator", revision, armedInstance)
		is(t, err, want)
		absent(t, ipc.LauncherRequestPath(path))
	}
	attempt(module.ErrCoreUnavailable, "")
	status(t, path, ipc.LauncherStatus{})
	attempt(module.ErrUnsupported, "")
	status(t, path, ipc.LauncherStatus{Extension: extension})
	attempt(module.ErrUnsupported, "")
	extension.Capabilities = append(extension.Capabilities, ipc.CapabilityRevisionCheckedLaunch)
	status(t, path, ipc.LauncherStatus{Extension: extension, UpdatedMs: 1})
	attempt(module.ErrCoreUnavailable, "")
	status(t, path, ipc.LauncherStatus{Extension: extension, Running: true})
	attempt(module.ErrBusy, "")
	status(t, path, ipc.LauncherStatus{Extension: extension})
	attempt(module.ErrCoreUnavailable, strings.Repeat("c", 64))
	o := observation()
	value, err := r.launchChecked(&o, o.Generation, "creator", revision, string(instance))
	must(t, err)
	q := queuedRequest(t, path).LaunchChecked
	want := ipc.LaunchChecked{Request: value.Request, Instance: instance, Profile: "creator", Revision: revision, Account: o.Generation}
	if q == nil || *q != want || len(value.Request) != 32 || value.Kind != "queued" {
		t.Errorf("orden %+v", q)
	}
	_, err = r.launchChecked(&o, o.Generation, "creator", revision, "")
	is(t, err, module.ErrBusy)
}

func TestCheckedLaunchRejectsStaleAndProtectedDocuments(t *testing.T) {
	path, document, original := fixture(t, nil)
	status(t, path, ipc.LauncherStatus{Extension: &ipc.ExecutionStatus{Instance: ipc.ResidentInstance(strings.Repeat("b", 64)),
		Capabilities: []ipc.Capability{ipc.CapabilityRevisionCheckedLaunch}, FirstRetainedSeq: 1, Events: []ipc.ExecutionEvent{}}})
	attempt := func(id, revision string, want error) {
		t.Helper()
		o := observation()
		_, err := ready(t, path).launchChecked(&o, o.Generation, id, revision, "")
		is(t, err, want)
		absent(t, ipc.LauncherRequestPath(path))
	}
	write(t, path, append(slices.Clone(original), '\n'))
	attempt("creator", Revision(original), errConflict)
	write(t, path, original)
	attempt("missing", Revision(original), module.ErrDenied)
	document.Profiles[0].Steps = nil
	empty := []byte(marshal(t, document))
	write(t, path, empty)
	attempt("creator", Revision(empty), module.ErrDenied)
	for _, protected := range []string{"{broken", `{"version":999}`} {
		write(t, path, []byte(protected))
		attempt("creator", Revision([]byte(protected)), module.ErrProtected)
		untouched(t, path, []byte(protected))
	}
}
