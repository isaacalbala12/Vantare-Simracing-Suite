package launcher

import (
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/ipc"
	engine "vantare/core/internal/launcher"
)

// host es lo que el módulo pide al anfitrión en estas pruebas.
type host struct {
	module.Host
	status     module.CoreStatus
	now        time.Time
	subscribed bool
	events     []View
	replies    []error
}

func (h *host) Status() module.CoreStatus { return h.status }
func (h *host) Now() time.Time            { return h.now }
func (h *host) Subscribed(string) bool    { return h.subscribed }
func (h *host) AccountObservation() any   { return nil }
func (h *host) Emit(_ string, payload any) error {
	h.events = append(h.events, payload.(module.Value[View]).Value)
	return nil
}
func (h *host) Reply(_ uint32, _ string, _ any, err error) error {
	h.replies = append(h.replies, err)
	return nil
}

func request(t *testing.T, m *Module, h *host, method, params string) (any, error) {
	t.Helper()
	return m.Request(h, 7, method, json.RawMessage(params))
}

// scanned monta el módulo sobre path con un discovery falso ya terminado.
func scanned(t *testing.T, path string) (*Module, *host) {
	t.Helper()
	m := New(path, nil)
	m.reader.discover = available
	h := &host{now: time.Now()}
	m.reader.now = func() time.Time { return h.now }
	t.Cleanup(func() { _ = m.Close() })
	m.reader.view()
	for deadline := time.Now().Add(5 * time.Second); m.reader.view().Scanning; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("el discovery no termina")
		}
	}
	return m, h
}

func TestEditsReplyWithTheViewAndConflictsCarryIt(t *testing.T) {
	path, document, data := fixture(t, nil)
	m, h := scanned(t, path)
	body := func(revision, extra string) string {
		return `{"method":"x","id":"` + document.Profiles[0].ID + `","baseRevision":"` + revision + `"` + extra + `}`
	}
	_, err := request(t, m, h, "launcher.profile.favorite", body(zero, `,"favorite":true`))
	var failure *module.Error
	if !errors.As(err, &failure) || failure.Kind != "launcherConflict" || failure.Data == nil {
		t.Fatalf("%v", err)
	}
	untouched(t, path, data)
	reply, err := request(t, m, h, "launcher.profile.favorite", body(Revision(data), `,"favorite":true`))
	must(t, err)
	if !reply.(module.Value[View]).Value.Profiles[0].Favorite {
		t.Error("sin favorito")
	}
	_, err = request(t, m, h, "launcher.profile.delete", body(zero, ""))
	is(t, err, module.ErrUnsupported)
	_, err = request(t, m, h, "launcher.get", `{"method":"launcher.get","extra":1}`)
	if err == nil {
		t.Error("admite campos de más")
	}
}

func TestEveryActionIsBusyWhileTheResidentRuns(t *testing.T) {
	path, document, data := fixture(t, nil)
	m, h := scanned(t, path)
	status(t, path, ipc.LauncherStatus{Running: true, UpdatedMs: uint64(h.now.UnixMilli())})
	body := `{"method":"x","id":"` + document.Profiles[0].ID + `","baseRevision":"` + Revision(data) + `"`
	for method, extra := range map[string]string{
		"launcher.profile.duplicate": "", "launcher.profile.favorite": `,"favorite":false`,
		"launcher.profile.option": `,"patch":{"option":"retries","value":3}`, "launcher.trigger": "",
	} {
		_, err := request(t, m, h, method, body+extra+"}")
		is(t, err, module.ErrBusy)
	}
	untouched(t, path, data)
}

func TestProfileActions(t *testing.T) {
	path, document, _ := fixture(t, func(d *engine.Document) {
		d.Profiles[0].Steps = []engine.Step{{AppID: "lmu", DelaySeconds: 7, ArgsOverride: args("private QA")}}
		policy := d.Profiles[0].EffectivePolicy()
		policy.FirstStepDelay, policy.Retry = 17, engine.RetryAll
		d.Profiles[0].SetPolicy(policy)
	})
	id := document.Profiles[0].ID
	do := func(change func(*engine.Document) error) error {
		return action(path, Revision(content(t, path)), time.Now(), change)
	}
	option := func(name, value string) error {
		return do(func(d *engine.Document) error { return setOption(d, id, Option{name, json.RawMessage(value)}) })
	}
	data := content(t, path)
	for name, value := range map[string]string{"retries": "4", "firstStepDelay": "18"} {
		is(t, option(name, value), module.ErrDenied)
	}
	for _, bad := range []string{"\x00", "missing", ""} {
		is(t, do(func(d *engine.Document) error { _, err := findProfile(d, bad); return err }), module.ErrDenied)
	}
	untouched(t, path, data)
	must(t, option("firstStepDelay", "17"))
	for _, delay := range firstStepDelays {
		must(t, option("firstStepDelay", strconv.Itoa(int(delay))))
	}
	must(t, option("retries", "3"))
	must(t, option("closeOnExit", "true"))
	must(t, option("alreadyRunning", `"reuse"`))
	must(t, option("failure", `"continue"`))
	after := saved(t, path)
	policy := after.Profiles[0].EffectivePolicy()
	if policy.MaxRetries != 3 || policy.Retry != engine.RetryAll || policy.Exit != engine.CloseStarted ||
		policy.AlreadyRunning != engine.RunningReuse || policy.Failure != engine.FailureContinue ||
		marshal(t, after.Profiles[0].Steps) != marshal(t, document.Profiles[0].Steps) ||
		marshal(t, after.Profiles[1:]) != marshal(t, document.Profiles[1:]) {
		t.Errorf("%s", marshal(t, after.Profiles))
	}
	for _, p := range document.Profiles {
		must(t, do(func(d *engine.Document) error { return setOption(d, p.ID, Option{"startup", json.RawMessage("true")}) }))
	}
	after = saved(t, path)
	if n := len(slices.DeleteFunc(slices.Clone([]engine.Profile(after.Profiles)), func(p engine.Profile) bool { return !p.LaunchOnWindowsStartup })); n != 1 {
		t.Errorf("%d arranques con Windows", n)
	}
	must(t, do(func(d *engine.Document) error { return duplicate(d, id) }))
	after = saved(t, path)
	copied := after.Profiles[len(after.Profiles)-1]
	if copied.ID == id || copied.Favorite || copied.LaunchOnWindowsStartup || copied.Hotkey != "" ||
		marshal(t, copied.Steps) != marshal(t, document.Profiles[0].Steps) {
		t.Errorf("%s", marshal(t, copied))
	}
}

func TestProtectedDocumentsAreNeverRewrittenByActions(t *testing.T) {
	for _, data := range []string{"", "{", `{"version":999}`} {
		path := t.TempDir() + "/launcher.json"
		if data != "" {
			write(t, path, []byte(data))
		}
		is(t, action(path, zero, clock, func(*engine.Document) error { return nil }), module.ErrProtected)
		if data == "" {
			absent(t, path)
		} else {
			untouched(t, path, []byte(data))
		}
	}
}

func TestEditorCapabilitiesDieWithTheAccount(t *testing.T) {
	path, document, _ := fixture(t, nil)
	m, h := scanned(t, path)
	get := func() Draft {
		t.Helper()
		reply, err := request(t, m, h, "launcher.profile.get", `{"method":"x","id":"`+document.Profiles[0].ID+`"}`)
		must(t, err)
		return reply.(module.Value[editorView]).Value.Draft
	}
	save := func(draft Draft) error {
		_, err := request(t, m, h, "launcher.profile.save",
			`{"method":"x","baseRevision":"`+Revision(content(t, path))+`","draft":`+marshal(t, draft)+`}`)
		return err
	}
	draft := get()
	account := "other"
	h.status.AccountGeneration = &account
	is(t, save(draft), module.ErrDenied)
	// Sin saber quién es (el núcleo se relanza) no cambia nada; otra persona, sí.
	draft = get()
	h.status.AccountGeneration = nil
	must(t, m.Tick(h))
	third := "third"
	h.status.AccountGeneration = &third
	must(t, m.Tick(h))
	is(t, save(draft), module.ErrDenied)
	// La misma persona con otra generación conserva su lectura.
	h.status.Person = "ana"
	draft = get()
	h.status.AccountGeneration, h.status.Person = nil, ""
	must(t, m.Tick(h))
	h.status.AccountGeneration, h.status.Person = &account, "ana"
	draft.Name = "Guardado"
	must(t, save(draft))
	// Sin discovery de la revisión nueva, todavía no; con él, la lectura ya se gastó.
	is(t, save(draft), module.ErrBusy)
	for m.reader.view().Scanning {
		time.Sleep(time.Millisecond)
	}
	is(t, save(draft), module.ErrDenied)
}

func TestPickAnswersOnceThroughTheMainProcess(t *testing.T) {
	path, _, _ := fixture(t, nil)
	m, h := scanned(t, path)
	message := func(body string) error { return m.Message(h, "pickedExecutable", json.RawMessage(body)) }
	if message(`{"kind":"pickedExecutable","id":1,"path":null,"command":"x"}`) == nil {
		t.Error("admite campos de más")
	}
	answer := func(id string, want error) {
		t.Helper()
		must(t, message(`{"kind":"pickedExecutable","id":`+id+`,"path":null}`))
		is(t, h.replies[len(h.replies)-1], want)
		if want == nil && h.replies[len(h.replies)-1] != nil {
			t.Error("fallo")
		}
	}
	answer("7", module.ErrDenied)
	reply, err := request(t, m, h, "launcher.app.pick", `{"method":"launcher.app.pick","id":null}`)
	must(t, err)
	if marshal(t, reply) != `{"value":null}` {
		t.Error(marshal(t, reply))
	}
	answer("8", module.ErrDenied)
	answer("7", nil)
	answer("7", module.ErrDenied)
}

func TestFirstOpenSeedsOnceAndRetriesAfterAFailedWrite(t *testing.T) {
	path := t.TempDir() + "/launcher.json"
	// Una carpeta en el sitio del cerrojo hace fallar la escritura.
	lock := path + ".lock"
	must(t, os.Mkdir(lock, 0o700))
	r := &reader{path: path, now: time.Now, discover: available}
	_, _, err := r.open()
	if err == nil || r.scan != nil {
		t.Fatalf("%v", err)
	}
	absent(t, path)
	must(t, os.Remove(lock))
	data, document, err := r.open()
	must(t, err)
	if len(document.Profiles) != 2 {
		t.Fatal("sin plantillas")
	}
	untouched(t, path, data)
	must(t, initialize(path))
	untouched(t, path, data)
	must(t, os.Remove(path))
	for range 2 {
		data, _, err := r.open()
		if err != nil || data != nil {
			t.Fatal(err)
		}
	}
	absent(t, path)
	future := []byte(`{"version":999}`)
	write(t, path, future)
	is(t, initialize(path), module.ErrProtected)
	untouched(t, path, future)
}

func TestScansAreRateLimitedAndOwned(t *testing.T) {
	path, _, data := fixture(t, nil)
	release := make(chan struct{})
	calls := make(chan struct{}, 8)
	now := time.Now()
	r := &reader{path: path, now: func() time.Time { return now }, discover: func(apps []engine.App) engine.Discovery {
		calls <- struct{}{}
		<-release
		return available(apps)
	}}
	view, err := r.scanNow()
	must(t, err)
	<-calls
	if !view.Scanning || r.discovered(Revision(data)) != nil {
		t.Error("debe estar escaneando")
	}
	_, err = r.scanNow()
	is(t, err, module.ErrBusy)
	r.rescan()
	r.view()
	close(release)
	r.close()
	if r.scan != nil || len(calls) != 0 {
		t.Error("quedó un worker o se lanzó otro")
	}
	now = now.Add(rescanEvery - time.Millisecond)
	_, err = r.scanNow()
	is(t, err, module.ErrBusy)
	now = now.Add(time.Millisecond)
	_, err = r.scanNow()
	must(t, err)
	r.close()
}

func TestSubscriptionWatchesAndReportsNewScanData(t *testing.T) {
	path := t.TempDir() + "/launcher.json"
	write(t, path, []byte("{"))
	m := New(path, nil)
	h := &host{now: time.Now()}
	m.reader.now = func() time.Time { return h.now }
	must(t, m.Tick(h))
	if m.reader.opened || m.reader.scan != nil || len(h.events) != 0 {
		t.Error("sin suscripción no se mira nada")
	}
	h.subscribed = true
	must(t, m.Tick(h))
	m.reader.completed = summarize(&engine.Discovery{Warnings: []string{"private D:/x.exe"}}, time.UnixMilli(1_700_000_000_123))
	must(t, m.Tick(h))
	h.now = h.now.Add(checkEvery)
	must(t, m.Tick(h))
	h.now = h.now.Add(checkEvery)
	must(t, m.Tick(h))
	if len(h.events) != 2 {
		t.Errorf("%d eventos", len(h.events))
	}
	if got := marshal(t, m.reader.completed); got != `{"completedAtMs":1700000000123,"warningCount":1}` {
		t.Error(got)
	}
	if summarize(&engine.Discovery{}, time.UnixMilli(-1)) != nil || summarize(&engine.Discovery{}, time.UnixMilli(maxScanMs+1)) != nil ||
		summarize(&engine.Discovery{}, time.UnixMilli(maxScanMs)) == nil {
		t.Error("límites de la fecha")
	}
}

func TestSimulatorsForTheWelcome(t *testing.T) {
	path, _, _ := fixture(t, nil)
	m, _ := scanned(t, path)
	m.reader.found.OnboardingAccInstalled = true
	installed, scanning := m.Simulators()
	if installed != [2]bool{true, true} || scanning {
		t.Error(installed, scanning)
	}
}

func TestScheduledLaunchFromTheCalendar(t *testing.T) {
	path, _, data := fixture(t, func(d *engine.Document) {
		asking, policy := engine.DefaultPolicy(), engine.DefaultPolicy()
		d.Profiles[0].Policy = &asking
		policy.AlreadyRunning, policy.Failure, policy.Cancel, policy.Exit, policy.Retry = "reuse", "stop", "leave", "leave", "failed"
		silent := engine.NewProfile("silent", "Sin preguntas")
		silent.Policy = &policy
		d.Profiles = append(d.Profiles, silent)
	})
	m, h := scanned(t, path)
	name, empty, ask, err := m.Scheduled("creator", Revision(data))
	must(t, err)
	if name != "Creator" || empty || !ask {
		t.Error(name, empty, ask)
	}
	name, empty, ask, err = m.Scheduled("silent", Revision(data))
	must(t, err)
	if name != "Sin preguntas" || !empty || ask {
		t.Error(name, empty, ask)
	}
	conflict := func(err error) {
		t.Helper()
		var failure *module.Error
		if !errors.As(err, &failure) || failure.Kind != "launcherConflict" || failure.Data == nil {
			t.Errorf("%v", err)
		}
	}
	_, _, _, err = m.Scheduled("creator", zero)
	conflict(err)
	_, _, _, err = m.Scheduled("missing", Revision(data))
	is(t, err, module.ErrDenied)

	o := observation()
	account := string(o.Generation)
	o.Policy.CheckedAtMs = uint64(h.now.UnixMilli())
	_, err = m.LaunchForInstance(&o, "bad", "creator", Revision(data), "")
	is(t, err, module.ErrDenied)
	_, err = m.LaunchForInstance(&o, account, "creator", zero, "")
	conflict(err)
	status(t, path, ipc.LauncherStatus{UpdatedMs: uint64(h.now.UnixMilli()), Extension: &ipc.ExecutionStatus{
		Instance: ipc.ResidentInstance(strings.Repeat("b", 64)), Capabilities: []ipc.Capability{ipc.CapabilityRevisionCheckedLaunch},
		FirstRetainedSeq: 1}})
	_, err = m.LaunchForInstance(&o, account, "creator", Revision(data), strings.Repeat("c", 64))
	is(t, err, module.ErrCoreUnavailable)
	request, err := m.LaunchForInstance(&o, account, "creator", Revision(data), strings.Repeat("b", 64))
	must(t, err)
	if queuedRequest(t, path).LaunchChecked.Request != request {
		t.Error("orden")
	}
}

// Un discovery que siempre entra en pánico se relanza una vez y queda como aviso.
func TestPanickingScanIsRetriedOnceThenReported(t *testing.T) {
	path, _, _ := fixture(t, nil)
	var calls atomic.Int32
	r := &reader{path: path, now: time.Now, discover: func([]engine.App) engine.Discovery {
		calls.Add(1)
		panic("discovery")
	}}
	defer r.close()
	for deadline := time.Now().Add(5 * time.Second); r.view().Scanning; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("sigue escaneando tras", calls.Load())
		}
	}
	r.view()
	if calls.Load() != 2 || r.completed == nil || r.completed.WarningCount != 1 {
		t.Fatal(calls.Load(), r.completed)
	}
}

// Un conflicto de una app enseña el documento sin discovery; el de un perfil, la
// vista completa.
func TestAppConflictsCarryTheViewWithoutDiscovery(t *testing.T) {
	path, document, data := fixture(t, nil)
	m, h := scanned(t, path)
	for method, body := range map[string]string{
		"launcher.app.remove":       `{"method":"x","id":"` + document.Apps[0].ID + `","baseRevision":"` + zero + `"}`,
		"launcher.profile.favorite": `{"method":"x","id":"` + document.Profiles[0].ID + `","favorite":true,"baseRevision":"` + zero + `"}`,
	} {
		want := m.reader.view()
		if method == "launcher.app.remove" {
			want = Read(path, h.now)
		}
		_, err := request(t, m, h, method, body)
		if failure, ok := err.(*module.Error); !ok || marshal(t, failure.Data) != marshal(t, Conflict(want).Data) {
			t.Errorf("%s: %v", method, err)
		}
	}
	if marshal(t, m.reader.view()) == marshal(t, Read(path, h.now)) {
		t.Fatal("las dos vistas son iguales: la prueba no distingue nada")
	}
	untouched(t, path, data)
}
