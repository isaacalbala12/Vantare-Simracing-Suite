package launcherresident

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"vantare/core/internal/hubhost/launcher"
	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/ipc"
	"vantare/core/internal/jsonx"
	engine "vantare/core/internal/launcher"
)

const bigID = "9007199254740993"

var (
	instanceID = strings.Repeat("b", 64)
	accountID  = strings.Repeat("a", 64)
	other      = strings.Repeat("e", 64)
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func marshal(t *testing.T, v any) string {
	t.Helper()
	data, err := jsonx.Marshal(v)
	must(t, err)
	return string(data)
}

// is compara fallos con sus datos: "residentControlRejected" solo no basta.
func is(t *testing.T, got, want error) {
	t.Helper()
	var a, b *module.Error
	if errors.As(got, &a) && errors.As(want, &b) {
		if a.Kind != b.Kind || b.Data != nil && marshal(t, a.Data) != marshal(t, b.Data) {
			t.Errorf("error %s, quiero %s", marshal(t, a), marshal(t, b))
		}
		return
	}
	if !errors.Is(got, want) {
		t.Errorf("error %v, quiero %v", got, want)
	}
}

func observation() *ipc.AccountObservation {
	return &ipc.AccountObservation{Generation: ipc.AccountGeneration(accountID), Policy: ipc.Policy{
		Version: ipc.ControlVersion, Epoch: 1, Revision: 1, CheckedAtMs: uint64(time.Now().UnixMilli()),
		State: ipc.AccessState{Kind: ipc.AccessStateActive}, Catalog: ipc.CatalogAccessFree,
	}}
}

func revoked() *ipc.AccountObservation {
	o := observation()
	o.Policy.State.Kind = ipc.AccessStateRevoked
	return o
}

// fixture es un documento con un perfil y el estado que publica su residente.
type fixture struct {
	t      *testing.T
	s      *state
	doc    engine.Document
	status ipc.LauncherStatus
}

func (f *fixture) path() string { return f.s.path }

func (f *fixture) ext() *ipc.ExecutionStatus { return f.status.Extension }

func (f *fixture) revision() string {
	data, err := os.ReadFile(f.path())
	must(f.t, err)
	return launcher.Revision(data)
}

func (f *fixture) writeDocument() {
	f.t.Helper()
	must(f.t, os.WriteFile(f.path(), []byte(marshal(f.t, f.doc)), 0o600))
}

func (f *fixture) publish() {
	f.t.Helper()
	if f.status.UpdatedMs != 1 {
		f.status.UpdatedMs = uint64(time.Now().UnixMilli())
	}
	must(f.t, os.WriteFile(ipc.LauncherStatusPath(f.path()), []byte(marshal(f.t, f.status)), 0o600))
}

func (f *fixture) record(kind ipc.EventKind) {
	e := f.ext()
	e.Events = append(e.Events, ipc.ExecutionEvent{Seq: ipc.RunID(len(e.Events) + 1), Kind: kind})
}

func (f *fixture) order() ipc.LauncherRequest {
	f.t.Helper()
	data, err := os.ReadFile(ipc.LauncherRequestPath(f.path()))
	must(f.t, err)
	var request ipc.LauncherRequest
	must(f.t, json.Unmarshal(data, &request))
	return request
}

func (f *fixture) noOrder() {
	f.t.Helper()
	if _, err := os.Stat(ipc.LauncherRequestPath(f.path())); err == nil {
		f.t.Error("hay una orden en el buzón")
	}
}

// onlyOnce comprueba que la orden que espera no se pisa.
func (f *fixture) onlyOnce(again func() error) {
	f.t.Helper()
	before, err := os.ReadFile(ipc.LauncherRequestPath(f.path()))
	must(f.t, err)
	is(f.t, again(), module.ErrBusy)
	after, err := os.ReadFile(ipc.LauncherRequestPath(f.path()))
	must(f.t, err)
	if string(before) != string(after) {
		f.t.Error("se pisó la orden pendiente")
	}
}

func newFixture(t *testing.T, capabilities ...ipc.Capability) *fixture {
	t.Helper()
	profile := engine.NewProfile("qa", "QA")
	profile.Steps = []engine.Step{{AppID: "lmu"}, {AppID: "obs"}, {AppID: "obs"}}
	f := &fixture{t: t, doc: engine.DefaultDocument(), status: ipc.LauncherStatus{Version: ipc.LauncherVersion,
		Profiles: []ipc.Registration{}, Extension: &ipc.ExecutionStatus{Instance: ipc.ResidentInstance(instanceID),
			Capabilities: capabilities, FirstRetainedSeq: 1, Events: []ipc.ExecutionEvent{}}}}
	f.s = &state{path: filepath.Join(t.TempDir(), "launcher.json"), wall: func() uint64 { return uint64(time.Now().UnixMilli()) }}
	f.doc.Profiles = engine.List[engine.Profile]{profile}
	f.writeDocument()
	return f
}

func reviewMessage(argument, path string) string {
	data, _ := json.Marshal(map[string]any{"name": "QA", "startup": false, "hotkey": "", "firstDelay": 0, "retries": 0,
		"steps": []any{map[string]any{"app": "QA", "path": path, "args": []string{argument}, "steam": false, "delay": 0}}})
	return string(data)
}

// asking es un residente con una cadena parada en una pregunta.
func asking(t *testing.T, actions ...ipc.LauncherAction) *fixture {
	f := newFixture(t, ipc.CapabilityCheckedAnswer)
	f.status.Running = true
	f.record(ipc.EventKind{Kind: ipc.EventKindStarted, Run: 1})
	f.ext().Question = &ipc.QuestionScope{Decision: bigID, Run: 1, Revision: strings.Repeat("c", 64), Account: ipc.AccountGeneration(accountID)}
	f.status.Decision = &ipc.Decision{ID: 9007199254740993, Message: reviewMessage("--private", "QA/private.exe"), Actions: actions}
	f.publish()
	return f
}

func (f *fixture) answerTarget(action ipc.LauncherAction) *AnswerTarget {
	return &AnswerTarget{instanceID, accountID, "1", strings.Repeat("c", 64), bigID, action}
}

func (f *fixture) reviewTarget() ReviewTarget {
	return ReviewTarget{instanceID, accountID, "1", strings.Repeat("c", 64), bigID}
}

var stops = []ipc.LauncherAction{ipc.LauncherActionStop, ipc.LauncherActionContinue}
var trusts = []ipc.LauncherAction{ipc.LauncherActionTrust, ipc.LauncherActionCancel}

func TestAnswerQueuesExactScopeOnce(t *testing.T) {
	f := asking(t, stops...)
	// El documento pudo cambiar tras empezar la cadena: no se relee.
	must(t, os.WriteFile(f.path(), []byte("{edited-after-run-start"), 0o600))
	queued, err := f.s.answer(observation(), f.answerTarget(ipc.LauncherActionStop))
	must(t, err)
	got := f.order().AnswerChecked
	want := ipc.AnswerChecked{Request: queued.Request, Instance: ipc.ResidentInstance(instanceID), Account: ipc.AccountGeneration(accountID),
		Run: 1, Revision: strings.Repeat("c", 64), Decision: bigID, Action: ipc.LauncherActionStop}
	if got == nil || *got != want {
		t.Errorf("%+v", got)
	}
	f.onlyOnce(func() error {
		_, err := f.s.answer(observation(), f.answerTarget(ipc.LauncherActionStop))
		return err
	})
}

func TestAnswerRejections(t *testing.T) {
	for name, c := range map[string]struct {
		change func(*fixture, *AnswerTarget, *ipc.AccountObservation)
		want   error
	}{
		"confiar":    {func(_ *fixture, a *AnswerTarget, _ *ipc.AccountObservation) { a.Action = "trust" }, rejectedAnswer("trust-requires-editor")},
		"instancia":  {func(_ *fixture, a *AnswerTarget, _ *ipc.AccountObservation) { a.Instance = other }, rejectedAnswer("wrong-instance")},
		"inst. mala": {func(_ *fixture, a *AnswerTarget, _ *ipc.AccountObservation) { a.Instance = "x" }, module.ErrDenied},
		"cuenta":     {func(_ *fixture, a *AnswerTarget, _ *ipc.AccountObservation) { a.AccountGeneration = other }, rejectedAnswer("account-changed")},
		"otra cuenta": {func(_ *fixture, _ *AnswerTarget, o *ipc.AccountObservation) {
			o.Generation = ipc.AccountGeneration(other)
		},
			rejectedAnswer("account-changed")},
		"pregunta de otra cuenta": {func(f *fixture, _ *AnswerTarget, _ *ipc.AccountObservation) {
			f.ext().Question.Account = ipc.AccountGeneration(other)
		}, rejectedAnswer("account-changed")},
		"cadena":   {func(_ *fixture, a *AnswerTarget, _ *ipc.AccountObservation) { a.Run = "2" }, rejectedAnswer("wrong-run")},
		"run cero": {func(_ *fixture, a *AnswerTarget, _ *ipc.AccountObservation) { a.Run = "01" }, module.ErrDenied},
		"revisión": {func(_ *fixture, a *AnswerTarget, _ *ipc.AccountObservation) { a.Revision = other }, rejectedAnswer("revision-mismatch")},
		"pregunta": {func(_ *fixture, a *AnswerTarget, _ *ipc.AccountObservation) { a.Decision = "9007199254740994" }, rejectedAnswer("stale-question")},
		"acción":   {func(_ *fixture, a *AnswerTarget, _ *ipc.AccountObservation) { a.Action = "restart" }, rejectedAnswer("invalid-action")},
		"sin capacidad": {func(f *fixture, _ *AnswerTarget, _ *ipc.AccountObservation) {
			f.ext().Capabilities = []ipc.Capability{}
		},
			module.ErrUnsupported},
		"sin extensión": {func(f *fixture, _ *AnswerTarget, _ *ipc.AccountObservation) { f.status.Extension = nil }, module.ErrUnsupported},
		"terminada":     {func(f *fixture, _ *AnswerTarget, _ *ipc.AccountObservation) { f.status.Running = false }, rejectedAnswer("wrong-run")},
		"sin ámbito":    {func(f *fixture, _ *AnswerTarget, _ *ipc.AccountObservation) { f.ext().Question = nil }, rejectedAnswer("unscoped-run")},
		"caducado":      {func(f *fixture, _ *AnswerTarget, _ *ipc.AccountObservation) { f.status.UpdatedMs = 1 }, module.ErrCoreUnavailable},
		"sin permiso": {func(_ *fixture, a *AnswerTarget, o *ipc.AccountObservation) {
			a.Action, o.Policy.State.Kind = "continue", ipc.AccessStateRevoked
		}, rejectedAnswer("denied")},
	} {
		t.Run(name, func(t *testing.T) {
			f := asking(t, stops...)
			target, current := f.answerTarget(ipc.LauncherActionStop), observation()
			c.change(f, target, current)
			f.publish()
			_, err := f.s.answer(current, target)
			is(t, err, c.want)
			f.noOrder()
		})
	}
	f := asking(t, stops...)
	_, err := f.s.answer(nil, f.answerTarget("stop"))
	is(t, err, module.ErrCoreUnavailable)
	// Parar no necesita permiso de lanzamiento; continuar sí.
	_, err = f.s.answer(revoked(), f.answerTarget("stop"))
	must(t, err)
	unc := &state{path: `\\server\share\launcher.json`, wall: f.s.wall}
	_, err = unc.answer(observation(), f.answerTarget("stop"))
	is(t, err, module.ErrDenied)
}

func TestFailedMailboxWriteNeverClaimsQueued(t *testing.T) {
	f := asking(t, stops...)
	mailbox := ipc.LauncherRequestPath(f.path())
	must(t, os.Mkdir(mailbox, 0o700))
	sentinel := filepath.Join(mailbox, "keep")
	must(t, os.WriteFile(sentinel, []byte("unchanged"), 0o600))
	_, err := f.s.answer(observation(), f.answerTarget("stop"))
	is(t, err, module.ErrIO)
	if data, err := os.ReadFile(sentinel); err != nil || string(data) != "unchanged" {
		t.Error("se tocó")
	}
}

// Hub y residente comparten el buzón: de varias órdenes a la vez entra una.
func TestConcurrentOwnersQueueExactlyOne(t *testing.T) {
	f := asking(t, stops...)
	start, results := make(chan struct{}), make(chan error, 8)
	for range cap(results) {
		go func() {
			<-start
			_, err := f.s.answer(observation(), f.answerTarget("stop"))
			results <- err
		}()
	}
	close(start)
	queued := 0
	for range cap(results) {
		if err := <-results; err == nil {
			queued++
		} else {
			is(t, err, module.ErrBusy)
		}
	}
	if queued != 1 || f.order().AnswerChecked == nil {
		t.Errorf("%d órdenes", queued)
	}
}

func controlFixture(t *testing.T) (*fixture, *CancelTarget, *ProfileTarget) {
	f := newFixture(t, ipc.CapabilityCheckedControl)
	f.status.Running = true
	f.record(ipc.EventKind{Kind: ipc.EventKindStarted, Run: 1})
	f.ext().Active = &ipc.RunScope{Run: 1, Revision: f.revision(), Account: ipc.AccountGeneration(accountID)}
	f.publish()
	return f, &CancelTarget{instanceID, accountID, "1", f.revision()}, &ProfileTarget{instanceID, accountID, "qa", f.revision()}
}

func (f *fixture) idle() {
	f.status.Running, f.ext().Active = false, nil
	f.publish()
}

func TestCancelNeedsNoDocumentNorLaunchPermission(t *testing.T) {
	for _, deleted := range []bool{false, true} {
		f, target, _ := controlFixture(t)
		if deleted {
			must(t, os.Remove(f.path()))
		} else {
			must(t, os.WriteFile(f.path(), []byte("{protected-after-start"), 0o600))
		}
		queued, err := f.s.cancel(revoked(), target)
		must(t, err)
		got := f.order().CancelChecked
		want := ipc.CancelChecked{Request: queued.Request, Instance: ipc.ResidentInstance(instanceID), Account: ipc.AccountGeneration(accountID), Run: 1, Revision: target.Revision}
		if got == nil || *got != want {
			t.Errorf("%+v", got)
		}
		f.onlyOnce(func() error { _, err := f.s.cancel(observation(), target); return err })
	}
}

func TestCancelRejections(t *testing.T) {
	for name, c := range map[string]struct {
		change func(*fixture, *CancelTarget, *ipc.AccountObservation)
		want   error
	}{
		"instancia": {func(_ *fixture, c *CancelTarget, _ *ipc.AccountObservation) { c.Instance = other }, rejectedOrder("wrong-instance")},
		"cuenta":    {func(_ *fixture, c *CancelTarget, _ *ipc.AccountObservation) { c.AccountGeneration = other }, rejectedOrder("account-changed")},
		"actual": {func(_ *fixture, _ *CancelTarget, o *ipc.AccountObservation) {
			o.Generation = ipc.AccountGeneration(other)
		},
			rejectedOrder("account-changed")},
		"de otra": {func(f *fixture, _ *CancelTarget, _ *ipc.AccountObservation) {
			f.ext().Active.Account = ipc.AccountGeneration(other)
		}, rejectedOrder("account-changed")},
		"cadena":     {func(_ *fixture, c *CancelTarget, _ *ipc.AccountObservation) { c.Run = "999" }, rejectedOrder("wrong-run")},
		"revisión":   {func(_ *fixture, c *CancelTarget, _ *ipc.AccountObservation) { c.Revision = other }, rejectedOrder("revision-mismatch")},
		"sin ámbito": {func(f *fixture, _ *CancelTarget, _ *ipc.AccountObservation) { f.ext().Active = nil }, rejectedOrder("unscoped-run")},
		"parada": {func(f *fixture, _ *CancelTarget, _ *ipc.AccountObservation) {
			f.status.Running, f.ext().Active = false, nil
		},
			rejectedOrder("wrong-run")},
		"inobservable": {func(_ *fixture, _ *CancelTarget, o *ipc.AccountObservation) { o.Policy.Epoch = 0 }, rejectedOrder("denied")},
	} {
		t.Run(name, func(t *testing.T) {
			f, target, _ := controlFixture(t)
			current := observation()
			c.change(f, target, current)
			f.publish()
			_, err := f.s.cancel(current, target)
			is(t, err, c.want)
			f.noOrder()
		})
	}
}

// Sin capacidad anunciada no se cae a órdenes antiguas, diga lo que diga la cuenta.
func TestUnsupportedResidentsPrecedeAccountAndPermission(t *testing.T) {
	denied, changed := observation(), observation()
	denied.Policy.Epoch = 0
	changed.Generation = ipc.AccountGeneration(other)
	for name, resident := range map[string]func(*fixture){
		"sin estado":    func(f *fixture) { must(t, os.Remove(ipc.LauncherStatusPath(f.path()))) },
		"sin extensión": func(f *fixture) { f.status.Extension = nil; f.publish() },
		"sin capacidad": func(f *fixture) { f.ext().Capabilities, f.ext().Active = []ipc.Capability{}, nil; f.publish() },
		"caducado":      func(f *fixture) { f.status.UpdatedMs = 1; f.publish() },
	} {
		f, cancel, profile := controlFixture(t)
		resident(f)
		retry := &RetryTarget{instanceID, accountID, "1", "qa", profile.Revision, "all"}
		for _, current := range []*ipc.AccountObservation{nil, denied, changed} {
			for _, send := range []func() (launcher.Queued, error){
				func() (launcher.Queued, error) { return f.s.cancel(current, cancel) },
				func() (launcher.Queued, error) { return f.s.rehearse(current, profile) },
				func() (launcher.Queued, error) { return f.s.retry(current, retry) },
				func() (launcher.Queued, error) { return f.s.remove(current, profile) },
			} {
				if _, err := send(); !errors.Is(err, module.ErrUnsupported) {
					t.Errorf("%s: %v", name, err)
				}
			}
		}
		f.noOrder()
	}
	f, cancel, profile := controlFixture(t)
	_, err := f.s.cancel(nil, cancel)
	is(t, err, module.ErrCoreUnavailable)
	_, err = f.s.rehearse(nil, profile)
	is(t, err, module.ErrCoreUnavailable)
}

func TestRehearsalQueuesCapturedValuesOnce(t *testing.T) {
	f, _, target := controlFixture(t)
	f.idle()
	queued, err := f.s.rehearse(observation(), target)
	must(t, err)
	got := f.order().RehearseChecked
	want := ipc.RehearseChecked{Request: queued.Request, Instance: ipc.ResidentInstance(instanceID), Account: ipc.AccountGeneration(accountID),
		Profile: "qa", Revision: target.Revision}
	if got == nil || *got != want {
		t.Errorf("%+v", got)
	}
	f.onlyOnce(func() error { _, err := f.s.rehearse(observation(), target); return err })
}

func TestRehearsalPreflight(t *testing.T) {
	rewrite := func(f *fixture, target *ProfileTarget) { f.writeDocument(); target.Revision = f.revision() }
	for name, c := range map[string]struct {
		change func(*fixture, *ProfileTarget, *ipc.AccountObservation)
		want   error
	}{
		"revisión": {func(_ *fixture, p *ProfileTarget, _ *ipc.AccountObservation) { p.Revision = other }, &module.Error{Kind: "launcherConflict"}},
		"ausente":  {func(_ *fixture, p *ProfileTarget, _ *ipc.AccountObservation) { p.Profile = "missing" }, rejectedOrder("document-unavailable")},
		"ID NUL":   {func(_ *fixture, p *ProfileTarget, _ *ipc.AccountObservation) { p.Profile = "a\x00" }, module.ErrDenied},
		"ID largo": {func(_ *fixture, p *ProfileTarget, _ *ipc.AccountObservation) { p.Profile = strings.Repeat("x", 257) }, module.ErrDenied},
		"sin pasos": {func(f *fixture, p *ProfileTarget, _ *ipc.AccountObservation) {
			f.doc.Profiles[0].Steps = nil
			rewrite(f, p)
		}, rejectedOrder("no-steps")},
		"solo LMU": {func(f *fixture, p *ProfileTarget, _ *ipc.AccountObservation) {
			f.doc.Profiles[0].Steps = f.doc.Profiles[0].Steps[:1]
			rewrite(f, p)
		}, rejectedOrder("no-steps")},
		"futuro": {func(f *fixture, _ *ProfileTarget, _ *ipc.AccountObservation) {
			must(t, os.WriteFile(f.path(), []byte(`{"version":99}`), 0o600))
		}, module.ErrProtected},
		"sin archivo": {func(f *fixture, _ *ProfileTarget, _ *ipc.AccountObservation) { must(t, os.Remove(f.path())) }, module.ErrProtected},
		"en marcha":   {func(f *fixture, _ *ProfileTarget, _ *ipc.AccountObservation) { f.status.Running = true }, rejectedOrder("busy")},
		"en pista":    {func(_ *fixture, _ *ProfileTarget, o *ipc.AccountObservation) { o.Policy.Live = true }, rejectedOrder("denied")},
	} {
		t.Run(name, func(t *testing.T) {
			f, _, target := controlFixture(t)
			f.idle()
			current := observation()
			c.change(f, target, current)
			f.publish()
			before, _ := os.ReadFile(f.path())
			_, err := f.s.rehearse(current, target)
			is(t, err, c.want)
			if after, _ := os.ReadFile(f.path()); string(before) != string(after) {
				t.Error("tocó el documento")
			}
			f.noOrder()
		})
	}
}

func retryFixture(t *testing.T) (*fixture, *RetryTarget) {
	f := newFixture(t, ipc.CapabilityStepResultsRetry)
	outcome := ipc.ChainOutcome{Kind: ipc.ChainOutcomeFailed, Reason: ipc.ChainFailureStepFailed}
	f.record(ipc.EventKind{Kind: ipc.EventKindStarted, Run: 1})
	f.record(ipc.EventKind{Kind: ipc.EventKindFinished, Run: 1, FinishedOutcome: outcome})
	f.ext().Results = &ipc.RunResults{Run: 1, Profile: "qa", Revision: f.revision(), Account: ipc.AccountGeneration(accountID),
		Mode: ipc.RunModeRehearsal, Outcome: &outcome, RetryFailed: true, Steps: []ipc.StepResult{
			{Index: 0, State: ipc.StepStateNotSelected}, {Index: 1, State: ipc.StepStateReady}, {Index: 2, State: ipc.StepStateFailed}}}
	f.publish()
	return f, &RetryTarget{instanceID, accountID, "1", "qa", f.revision(), ipc.RetryScopeFailed}
}

func TestRetryQueuesTheOriginalScopeOnce(t *testing.T) {
	for _, scope := range []ipc.RetryScope{ipc.RetryScopeFailed, ipc.RetryScopeAll} {
		f, target := retryFixture(t)
		target.Scope = scope
		queued, err := f.s.retry(observation(), target)
		must(t, err)
		got := f.order().RetryChecked
		want := ipc.RetryChecked{Request: queued.Request, Instance: ipc.ResidentInstance(instanceID), Account: ipc.AccountGeneration(accountID),
			Run: 1, Profile: "qa", Revision: target.Revision, Scope: scope}
		if got == nil || *got != want {
			t.Errorf("%+v", got)
		}
		f.onlyOnce(func() error { _, err := f.s.retry(observation(), target); return err })
	}
}

func TestRetryRejections(t *testing.T) {
	rewrite := func(f *fixture, r *RetryTarget) {
		f.writeDocument()
		r.Revision, f.ext().Results.Revision = f.revision(), f.revision()
	}
	for name, c := range map[string]struct {
		change func(*fixture, *RetryTarget, *ipc.AccountObservation)
		want   error
	}{
		"instancia": {func(_ *fixture, r *RetryTarget, _ *ipc.AccountObservation) { r.Instance = other }, rejectedOrder("wrong-instance")},
		"cuenta":    {func(_ *fixture, r *RetryTarget, _ *ipc.AccountObservation) { r.AccountGeneration = other }, rejectedOrder("account-changed")},
		"de otra cuenta": {func(f *fixture, _ *RetryTarget, _ *ipc.AccountObservation) {
			f.ext().Results.Account = ipc.AccountGeneration(other)
		}, rejectedOrder("account-changed")},
		"cadena":       {func(_ *fixture, r *RetryTarget, _ *ipc.AccountObservation) { r.Run = "999" }, rejectedOrder("unknown-run")},
		"perfil":       {func(_ *fixture, r *RetryTarget, _ *ipc.AccountObservation) { r.Profile = "x" }, rejectedOrder("unknown-run")},
		"revisión":     {func(_ *fixture, r *RetryTarget, _ *ipc.AccountObservation) { r.Revision = other }, rejectedOrder("revision-mismatch")},
		"en marcha":    {func(f *fixture, _ *RetryTarget, _ *ipc.AccountObservation) { f.status.Running = true }, rejectedOrder("busy")},
		"sin resumen":  {func(f *fixture, _ *RetryTarget, _ *ipc.AccountObservation) { f.ext().Results = nil }, rejectedOrder("unknown-run")},
		"sin terminal": {func(f *fixture, _ *RetryTarget, _ *ipc.AccountObservation) { f.ext().Events = f.ext().Events[:1] }, rejectedOrder("unknown-run")},
		"otra posterior": {func(f *fixture, _ *RetryTarget, _ *ipc.AccountObservation) {
			f.record(ipc.EventKind{Kind: ipc.EventKindStarted, Run: 3})
		}, rejectedOrder("unknown-run")},
		"sin fallidos": {func(f *fixture, _ *RetryTarget, _ *ipc.AccountObservation) {
			f.ext().Results.RetryFailed = false
			f.ext().Results.Steps[2].State = ipc.StepStateCancelled
		}, rejectedOrder("no-failed-steps")},
		"sin permiso": {func(_ *fixture, _ *RetryTarget, o *ipc.AccountObservation) { o.Policy.Live = true }, rejectedOrder("denied")},
		"editado": {func(f *fixture, _ *RetryTarget, _ *ipc.AccountObservation) {
			f.doc.Profiles[0].Name = "Otro"
			f.writeDocument()
		}, &module.Error{Kind: "launcherConflict"}},
		"borrado": {func(f *fixture, r *RetryTarget, _ *ipc.AccountObservation) { f.doc.Profiles = nil; rewrite(f, r) },
			rejectedOrder("document-unavailable")},
		"sin pasos": {func(f *fixture, r *RetryTarget, _ *ipc.AccountObservation) {
			f.doc.Profiles[0].Steps = nil
			rewrite(f, r)
		},
			rejectedOrder("document-unavailable")},
		"futuro": {func(f *fixture, _ *RetryTarget, _ *ipc.AccountObservation) {
			must(t, os.WriteFile(f.path(), []byte(`{"version":99}`), 0o600))
		}, module.ErrProtected},
		"sin archivo": {func(f *fixture, _ *RetryTarget, _ *ipc.AccountObservation) { must(t, os.Remove(f.path())) }, module.ErrProtected},
	} {
		t.Run(name, func(t *testing.T) {
			f, target := retryFixture(t)
			current := observation()
			c.change(f, target, current)
			f.publish()
			_, err := f.s.retry(current, target)
			is(t, err, c.want)
			f.noOrder()
		})
	}
}

func removeFixture(t *testing.T) (*fixture, *ProfileTarget) {
	f := newFixture(t, ipc.CapabilityLiveProfileOwnership)
	f.ext().Ownership = &ipc.Ownership{Kind: ipc.OwnershipKnown, Revision: f.revision(), Profiles: []ipc.ProfileOwnership{{Profile: "qa"}}}
	f.publish()
	return f, &ProfileTarget{instanceID, accountID, "qa", f.revision()}
}

func TestRemoveQueuesAndNeverDeletes(t *testing.T) {
	f, target := removeFixture(t)
	before := f.revision()
	queued, err := f.s.remove(observation(), target)
	must(t, err)
	got := f.order().RemoveProfileChecked
	want := ipc.RemoveProfileChecked{Request: queued.Request, Instance: ipc.ResidentInstance(instanceID), Account: ipc.AccountGeneration(accountID),
		Profile: "qa", Revision: target.Revision}
	if got == nil || *got != want || f.revision() != before {
		t.Errorf("%+v", got)
	}
	f.onlyOnce(func() error { _, err := f.s.remove(observation(), target); return err })
}

func TestRemoveRejections(t *testing.T) {
	for name, c := range map[string]struct {
		change func(*fixture, *ProfileTarget, *ipc.AccountObservation)
		want   error
	}{
		"instancia": {func(_ *fixture, p *ProfileTarget, _ *ipc.AccountObservation) { p.Instance = other }, rejectedRemoval("wrong-instance")},
		"cuenta":    {func(_ *fixture, p *ProfileTarget, _ *ipc.AccountObservation) { p.AccountGeneration = other }, rejectedRemoval("account-changed")},
		"permiso": {func(_ *fixture, _ *ProfileTarget, o *ipc.AccountObservation) {
			o.Policy.State.Kind = ipc.AccessStateRevoked
		},
			rejectedRemoval("denied")},
		"en marcha": {func(f *fixture, _ *ProfileTarget, _ *ipc.AccountObservation) { f.status.Running = true }, rejectedRemoval("busy")},
		"propiedad desconocida": {func(f *fixture, _ *ProfileTarget, _ *ipc.AccountObservation) {
			f.ext().Ownership = &ipc.Ownership{Kind: ipc.OwnershipUnknown}
		}, rejectedRemoval("ownership-unknown")},
		"sin propiedad": {func(f *fixture, _ *ProfileTarget, _ *ipc.AccountObservation) { f.ext().Ownership = nil }, rejectedRemoval("ownership-unknown")},
		"procesos vivos": {func(f *fixture, _ *ProfileTarget, _ *ipc.AccountObservation) {
			f.ext().Ownership.Profiles[0].OwnedLive = true
		},
			rejectedRemoval("owned-live")},
		"revisión":   {func(_ *fixture, p *ProfileTarget, _ *ipc.AccountObservation) { p.Revision = other }, rejectedRemoval("revision-mismatch")},
		"no listado": {func(_ *fixture, p *ProfileTarget, _ *ipc.AccountObservation) { p.Profile = "x" }, rejectedRemoval("document-unavailable")},
		"listado sin existir": {func(f *fixture, p *ProfileTarget, _ *ipc.AccountObservation) {
			p.Profile = "x"
			f.ext().Ownership.Profiles[0].Profile = "x"
		}, rejectedRemoval("document-unavailable")},
		"editado": {func(f *fixture, _ *ProfileTarget, _ *ipc.AccountObservation) {
			f.doc.Profiles[0].Name = "Otro"
			f.writeDocument()
		}, &module.Error{Kind: "launcherConflict"}},
	} {
		t.Run(name, func(t *testing.T) {
			f, target := removeFixture(t)
			current := observation()
			c.change(f, target, current)
			f.publish()
			_, err := f.s.remove(current, target)
			is(t, err, c.want)
			f.noOrder()
		})
	}
}

func TestOwnershipIsScopedByFreshAuthority(t *testing.T) {
	f, _ := removeFixture(t)
	account := observation()
	account.Policy.CheckedAtMs = 10_000
	known := projectOwnership(f.ext(), account, 11_999)
	if known.Kind != "known" || known.AccountGeneration != account.Generation || (*known.Profiles)[0].OwnedLive {
		t.Errorf("%+v", known)
	}
	denied := *account
	denied.Policy.State.Kind = ipc.AccessStateRevoked
	for want, got := range map[string][]ownership{
		"unknown":     {projectOwnership(f.ext(), account, 12_000), projectOwnership(f.ext(), nil, 10_000), projectOwnership(f.ext(), &denied, 10_000)},
		"unsupported": {projectOwnership(nil, account, 10_000)},
	} {
		for _, o := range got {
			if o != (ownership{Kind: want}) {
				t.Errorf("%s: %+v", want, o)
			}
		}
	}
	// El anfitrión lo rebaja si el documento ya no es el que el residente vio.
	view := func() View { return f.s.view(observation(), time.Now()) }
	// Un lanzamiento fallido se avisa sin bloquear los perfiles; un error de estado, sí.
	message := "inicio con LMU: denied"
	for notice, want := range map[bool]string{true: "known", false: "unknown"} {
		f.status.Error, f.status.Notice = &message, notice
		f.publish()
		if got := view(); !got.Error || got.Ownership.Kind != want {
			t.Fatal(notice, got.Error, got.Ownership.Kind)
		}
	}
	f.status.Error, f.status.Notice = nil, false
	f.publish()
	if view().Ownership.Kind != "known" {
		t.Fatal("conocida")
	}
	for _, data := range []string{marshal(t, f.doc) + "\n", "{protected", ""} {
		if data == "" {
			must(t, os.Remove(f.path()))
		} else {
			must(t, os.WriteFile(f.path(), []byte(data), 0o600))
		}
		if got := view(); got.Ownership.Kind != "unknown" || got.Protected != (data == "{protected") {
			t.Errorf("%q: %+v %v", data, got.Ownership, got.Protected)
		}
	}
}
