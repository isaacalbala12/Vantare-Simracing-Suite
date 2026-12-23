package supervisor

import (
	"errors"
	"math"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/windows"
	"vantare/core/internal/ipc"
	"vantare/core/internal/ipc/files"
	"vantare/core/internal/launcher"
	"vantare/core/internal/services"
)

func document(t *testing.T) *residentFixture {
	return newFixture(t, testDocument(launcher.FailureContinue, "obs"))
}

func TestLaunchCheckedRejections(t *testing.T) {
	for _, tc := range []struct {
		name    string
		observe func() (*ipc.AccountObservation, error)
		want    ipc.LaunchRejection
	}{
		{"otra cuenta", observation(func(o *ipc.AccountObservation) { o.Generation = other }), ipc.LaunchRejectionAccountChanged},
		{"sin sesión", signedOut, ipc.LaunchRejectionAccountChanged},
		{"sin autoridad", timedOut, ipc.LaunchRejectionAuthorityUnavailable},
		{"en directo", observation(func(o *ipc.AccountObservation) { o.Policy.Live = true }), ipc.LaunchRejectionDenied},
		{"sin credencial", observation(func(o *ipc.AccountObservation) { o.Policy.State.Kind = ipc.AccessStateNoCredential }), ipc.LaunchRejectionDenied},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := document(t)
			f.r.observe, f.r.start = tc.observe, mustNotStart(t)
			req := f.launchRequest()
			f.send(ipc.LauncherRequest{LaunchChecked: &req})
			f.wantLaunch(tc.want)
			if f.r.chain != nil || f.published().Extension == nil {
				t.Fatal("estado")
			}
		})
	}
}

func TestLaunchCheckedInstanceBusyDocumentAndStartErrors(t *testing.T) {
	t.Run("otra instancia", func(t *testing.T) {
		f := document(t)
		f.r.observe, f.r.start = mustNotObserve(t), mustNotStart(t)
		req := f.launchRequest()
		req.Instance = elsewhere
		f.r.launchChecked(req)
		f.wantLaunch(ipc.LaunchRejectionWrongInstance)
	})
	for _, tc := range []struct {
		kind launcher.StartKind
		want ipc.LaunchRejection
	}{{launcher.StartBusy, ipc.LaunchRejectionBusy}, {launcher.StartInvalid, ipc.LaunchRejectionStartFailed}, {launcher.StartIO, ipc.LaunchRejectionStartFailed}} {
		f := document(t)
		f.r.start = func(launcher.Document, launcher.Profile, []int) (*launcher.Chain, error) {
			return nil, &launcher.StartError{Kind: tc.kind, Message: "qa"}
		}
		f.r.launchChecked(f.launchRequest())
		f.wantLaunch(tc.want)
	}
	t.Run("ocupado antes de leer nada", func(t *testing.T) {
		f := document(t)
		release := f.hold()
		f.r.launch("qa")
		req := f.launchRequest()
		if err := os.Remove(f.r.path); err != nil {
			t.Fatal(err)
		}
		f.r.observe, f.r.start = mustNotObserve(t), mustNotStart(t)
		f.r.launchChecked(req)
		f.wantLaunch(ipc.LaunchRejectionBusy)
		release()
	})
	for _, tc := range []struct {
		name   string
		change func(*residentFixture, *ipc.LaunchChecked)
		want   ipc.LaunchRejection
	}{
		{"revisión vieja", func(f *residentFixture, r *ipc.LaunchChecked) { f.write(append(f.document(), '\n')) }, ipc.LaunchRejectionRevisionMismatch},
		{"perfil inexistente", func(f *residentFixture, r *ipc.LaunchChecked) { r.Profile = "no" }, ipc.LaunchRejectionDocumentUnavailable},
		{"perfil sin pasos", func(f *residentFixture, r *ipc.LaunchChecked) {
			f.save(testDocument(launcher.FailureContinue))
			r.Revision = f.revision
		}, ipc.LaunchRejectionDocumentUnavailable},
		{"sin archivo", func(f *residentFixture, r *ipc.LaunchChecked) { os.Remove(f.r.path) }, ipc.LaunchRejectionDocumentUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := document(t)
			f.r.observe, f.r.start = mustNotObserve(t), mustNotStart(t)
			req := f.launchRequest()
			tc.change(f, &req)
			f.r.launchChecked(req)
			f.wantLaunch(tc.want)
		})
	}
}

// The snapshot read before asking the authority is the one launched.
func TestLaunchCheckedOwnsTheSnapshotItRead(t *testing.T) {
	f := document(t)
	f.r.observe = func() (*ipc.AccountObservation, error) {
		f.write([]byte("changed after snapshot"))
		return observation()()
	}
	f.r.start = func(document launcher.Document, profile launcher.Profile, _ []int) (*launcher.Chain, error) {
		if profile.ID != "qa" || len(document.Profiles) != 1 || !slices.Equal(*profile.Steps[0].ArgsOverride, []string{"snapshot"}) {
			t.Fatalf("%+v", profile)
		}
		return nil, &launcher.StartError{Kind: launcher.StartIO, Message: "qa"}
	}
	f.r.launchChecked(f.launchRequest())
	f.wantLaunch(ipc.LaunchRejectionStartFailed)
}

func TestLaunchCheckedRunsOnceAndRefusesAPreviousResident(t *testing.T) {
	f := document(t)
	req := f.launchRequest()
	f.send(ipc.LauncherRequest{LaunchChecked: &req})
	run := f.accepted()
	if extension := f.published().Extension; extension == nil || extension.Active == nil || extension.Active.Run != run || !f.published().Running {
		t.Fatal("la ejecución no se publicó")
	}
	f.finishRun()
	events := f.events()
	failed := ipc.ChainOutcome{Kind: ipc.ChainOutcomeFailed, Reason: ipc.ChainFailureStepFailed}
	if len(events) != 2 || events[1].Kind.Run != run || events[1].Kind.FinishedOutcome != failed {
		t.Fatalf("%+v", events)
	}
	f.send(ipc.LauncherRequest{LaunchChecked: &req})
	if len(f.events()) != 2 {
		t.Fatal("una petición retenida se despachó dos veces")
	}
	restarted := newFixture(t, testDocument(launcher.FailureContinue, "obs"))
	restarted.r.observe, restarted.r.start = mustNotObserve(t), mustNotStart(t)
	if restarted.instance() == req.Instance || len(req.Instance) != 64 {
		t.Fatal("instancia de residente", req.Instance)
	}
	restarted.send(ipc.LauncherRequest{LaunchChecked: &req})
	restarted.wantLaunch(ipc.LaunchRejectionWrongInstance)
}

func TestAnUncheckedLaunchDoesNotInvalidateACheckedOne(t *testing.T) {
	f := document(t)
	req := f.launchRequest()
	f.send(ipc.LauncherRequest{Launch: &ipc.LauncherRequestLaunch{Profile: "qa"}})
	f.finishRun()
	f.r.launchChecked(req)
	f.accepted()
	f.finishRun()
	if len(f.events()) != 4 {
		t.Fatal(f.events())
	}
}

func TestExhaustedRingNeverObservesNorStarts(t *testing.T) {
	for _, last := range []ipc.RunID{math.MaxUint64 - 1, math.MaxUint64} {
		f := document(t)
		f.r.observe, f.r.start = mustNotObserve(t), mustNotStart(t)
		f.exhaust(last)
		f.r.launchChecked(f.launchRequest())
		if last == math.MaxUint64 {
			if f.r.status.Extension != nil {
				t.Fatal("un registro fallido retira la observación")
			}
		} else {
			f.wantLaunch(ipc.LaunchRejectionStartFailed)
		}
		if f.r.chain != nil {
			t.Fatal("arrancó")
		}
	}
}

// asking is a run waiting on "Stop or Continue?".
func asking(t *testing.T) (*residentFixture, ipc.Decision) {
	f := newFixture(t, testDocument(launcher.FailureAsk, "obs", "obs"))
	f.r.launch("qa")
	f.accepted0()
	return f, f.question()
}

// accepted0 is the started event of an unchecked launch.
func (f *residentFixture) accepted0() {
	f.t.Helper()
	if f.last().Kind != ipc.EventKindStarted || f.r.chain == nil {
		f.t.Fatal("no arrancó", f.r.status.Error)
	}
}

func (f *residentFixture) answerFor(q ipc.Decision, action ipc.LauncherAction) ipc.AnswerChecked {
	return ipc.AnswerChecked{Request: requestID("c"), Instance: f.instance(), Account: account, Run: f.r.active,
		Revision: f.revision, Decision: strconv.FormatUint(q.ID, 10), Action: action}
}

func TestTheQuestionIsScopedToRunRevisionAndAccount(t *testing.T) {
	f, q := asking(t)
	f.r.publish()
	extension := f.published().Extension
	want := ipc.QuestionScope{Decision: strconv.FormatUint(q.ID, 10), Run: f.r.active, Revision: f.revision, Account: account}
	if extension == nil || extension.Question == nil || *extension.Question != want {
		t.Fatalf("%+v", extension)
	}
	if extension.Results == nil || extension.Results.Profile != "qa" || extension.Results.Mode != ipc.RunModeProfile || extension.Results.Outcome != nil {
		t.Fatalf("%+v", extension.Results)
	}
}

func TestAnswerCommitsOnce(t *testing.T) {
	f, q := asking(t)
	f.write([]byte("{protected-after-start"))
	req := f.answerFor(q, ipc.LauncherActionStop)
	// Cancelling and stopping only need an observable policy.
	f.r.observe = observation(func(o *ipc.AccountObservation) { o.Policy.State.Kind = ipc.AccessStateRevoked })
	f.send(ipc.LauncherRequest{AnswerChecked: &req})
	if f.accepted() != req.Run || f.r.status.Decision != nil || f.r.active == 0 {
		t.Fatal("respuesta no aplicada")
	}
	count := len(f.events())
	f.r.observe = mustNotObserve(t)
	f.r.answerChecked(req)
	if len(f.events()) != count || string(f.document()) != "{protected-after-start" {
		t.Fatal("efecto repetido")
	}
	f.finishRun()
}

func TestAnswerTargetRejections(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*residentFixture, *ipc.AnswerChecked)
		want   ipc.OrderRejection
	}{
		{"otra instancia", func(f *residentFixture, r *ipc.AnswerChecked) { r.Instance = elsewhere }, ipc.OrderRejectionWrongInstance},
		{"otra ejecución", func(f *residentFixture, r *ipc.AnswerChecked) { r.Run = 999 }, ipc.OrderRejectionWrongRun},
		{"otra revisión", func(f *residentFixture, r *ipc.AnswerChecked) { r.Revision = strings.Repeat("d", 64) }, ipc.OrderRejectionRevisionMismatch},
		{"otra cuenta", func(f *residentFixture, r *ipc.AnswerChecked) { r.Account = other }, ipc.OrderRejectionAccountChanged},
		{"otra pregunta", func(f *residentFixture, r *ipc.AnswerChecked) { r.Decision = "43" }, ipc.OrderRejectionStaleQuestion},
		{"acción no ofrecida", func(f *residentFixture, r *ipc.AnswerChecked) { r.Action = ipc.LauncherActionRestart }, ipc.OrderRejectionInvalidAction},
		{"confiar sin revisión", func(f *residentFixture, r *ipc.AnswerChecked) {
			f.r.status.Decision.Actions = append(f.r.status.Decision.Actions, ipc.LauncherActionTrust)
			r.Action = ipc.LauncherActionTrust
		}, ipc.OrderRejectionTrustRequiresEditor},
		{"revisión en otra acción", func(f *residentFixture, r *ipc.AnswerChecked) {
			r.Review = &ipc.ReviewProof{PagesDigest: strings.Repeat("0", 64), IssuedMs: ipc.NowMS()}
		}, ipc.OrderRejectionInvalidAction},
		{"ejecución sin ámbito", func(f *residentFixture, r *ipc.AnswerChecked) { f.r.scope = nil }, ipc.OrderRejectionUnscopedRun},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, q := asking(t)
			req := f.answerFor(q, ipc.LauncherActionStop)
			f.r.observe = mustNotObserve(t)
			tc.change(f, &req)
			f.r.answerChecked(req)
			f.wantOrder(tc.want)
			if f.r.status.Decision == nil {
				t.Fatal("la pregunta se perdió")
			}
		})
	}
}

func TestAnswerRevalidatesAccountAndPermission(t *testing.T) {
	noLaunch := observation(func(o *ipc.AccountObservation) { o.Policy.State.Kind = ipc.AccessStateNoCredential })
	for _, tc := range []struct {
		action  ipc.LauncherAction
		observe func() (*ipc.AccountObservation, error)
		want    ipc.OrderRejection
	}{
		{ipc.LauncherActionStop, timedOut, ipc.OrderRejectionAuthorityUnavailable},
		{ipc.LauncherActionStop, signedOut, ipc.OrderRejectionAccountChanged},
		{ipc.LauncherActionStop, observation(func(o *ipc.AccountObservation) { o.Generation = other }), ipc.OrderRejectionAccountChanged},
		{ipc.LauncherActionContinue, noLaunch, ipc.OrderRejectionDenied},
		{ipc.LauncherActionContinue, observation(), ""},
	} {
		f, q := asking(t)
		f.r.observe = tc.observe
		f.r.answerChecked(f.answerFor(q, tc.action))
		if tc.want == "" {
			f.accepted()
			if f.r.status.Decision != nil {
				t.Fatal("no se respondió")
			}
			continue
		}
		f.wantOrder(tc.want)
		if f.r.status.Decision == nil {
			t.Fatal("la pregunta se perdió")
		}
	}
}

func TestExhaustedRingDoesNotApplyTheAnswer(t *testing.T) {
	f, q := asking(t)
	req := f.answerFor(q, ipc.LauncherActionStop)
	f.r.observe = mustNotObserve(t)
	f.exhaust(math.MaxUint64)
	f.r.answerChecked(req)
	if f.r.status.Extension != nil || f.r.status.Decision == nil {
		t.Fatal("estado")
	}
}

func TestQuestionSerialIsNeverReused(t *testing.T) {
	f := newFixture(t, testDocument(launcher.FailureAsk, "obs", "obs"))
	f.r.serial = math.MaxUint64
	f.r.launch("qa")
	waitFor(t, "pregunta descartada", func() bool { f.r.progress(); return f.r.status.Extension == nil })
	if f.r.status.Decision != nil || f.r.serial != math.MaxUint64 {
		t.Fatal(f.r.status.Decision)
	}
}

// The unchecked mailbox keeps working: stale ids, Trust and dismissal.
func TestUncheckedAnswers(t *testing.T) {
	f, q := asking(t)
	answer := func(id uint64, action string) {
		f.sendRaw([]byte(`{"answer-v2":{"decision":` + strconv.FormatUint(id, 10) + `,"action":"` + action + `"}}`))
	}
	answer(q.ID-1, "cancel")
	if f.r.status.Decision == nil || f.r.status.Error == nil || *f.r.status.Error != "decisión residente caducada o inválida" {
		t.Fatal("no cancelar otra pregunta")
	}
	f.r.status.Decision.Actions = append(f.r.status.Decision.Actions, ipc.LauncherActionTrust)
	answer(q.ID, "trust")
	if f.r.status.Decision == nil || *f.r.status.Error != "trust-requires-editor" {
		t.Fatal("confiar solo desde el editor")
	}
	// Dismissing cancels even though Cancel is not a button of this question.
	answer(q.ID, "cancel")
	if f.r.status.Decision != nil {
		t.Fatal("no se descartó")
	}
	f.finishRun()
	want := ipc.ChainOutcome{Kind: ipc.ChainOutcomeCancelled, CancelledReason: ipc.CancelReasonUser}
	if got := f.last().FinishedOutcome; got != want {
		t.Fatal(got)
	}
}

const reviewed = `{"name":"QA","startup":false,"hotkey":"","firstDelay":0,"retries":0,"steps":[{"app":"QA","path":"%s","args":[],"steam":false,"delay":0}]}`

func pagesDigest(t *testing.T, path string) (string, string) {
	t.Helper()
	message := strings.Replace(reviewed, "%s", path, 1)
	pages, err := ipc.ReviewPages(message)
	if err != nil {
		return message, ""
	}
	return message, services.ContentHash(ipc.FramePages(pages))
}

func TestReviewedTrustMustMatchTheDisplayedPages(t *testing.T) {
	message, digest := pagesDigest(t, "QA/app.exe")
	trust := func(t *testing.T, shown, digest string, issued uint64) (*residentFixture, ipc.AnswerChecked) {
		f, q := asking(t)
		f.r.status.Decision.Actions = append(f.r.status.Decision.Actions, ipc.LauncherActionTrust)
		f.r.status.Decision.Message = shown
		req := f.answerFor(q, ipc.LauncherActionTrust)
		req.Review = &ipc.ReviewProof{PagesDigest: digest, IssuedMs: issued}
		f.r.observe = mustNotObserve(t)
		return f, req
	}
	t.Run("páginas cambiadas", func(t *testing.T) {
		f, req := trust(t, message, strings.Repeat("0", 64), ipc.NowMS())
		f.r.answerChecked(req)
		f.wantOrder(ipc.OrderRejectionStaleQuestion)
	})
	t.Run("otra pregunta", func(t *testing.T) {
		f, req := trust(t, message, digest, ipc.NowMS())
		req.Decision = "43"
		f.r.answerChecked(req)
		f.wantOrder(ipc.OrderRejectionStaleQuestion)
	})
	t.Run("ruta disfrazada", func(t *testing.T) {
		for _, path := range []string{"QA/app.\u0435\u0445\u0435", "QA/app\u2024exe", "QA/app.exe::$DATA", "QA/app\u3002exe", "QA/app.exe/"} {
			shown, _ := pagesDigest(t, path)
			f, req := trust(t, shown, digest, ipc.NowMS())
			f.r.answerChecked(req)
			f.wantOrder(ipc.OrderRejectionUnavailable)
		}
	})
	t.Run("autorización caducada", func(t *testing.T) {
		f, req := trust(t, message, digest, 1000)
		f.r.observe = observation(func(o *ipc.AccountObservation) { o.Policy.CheckedAtMs = 11_001 })
		f.r.now = func() (uint64, error) { return 11_001, nil }
		f.r.answerChecked(req)
		f.wantOrder(ipc.OrderRejectionStaleQuestion)
		if f.r.status.Decision == nil {
			t.Fatal("la pregunta se perdió")
		}
	})
}

// A real imported profile asks for trust; a current review answers it.
func TestReviewedTrustReachesTheChain(t *testing.T) {
	t.Setenv("VANTARE_NATIVE_DATA_ROOT", t.TempDir())
	doc := testDocument(launcher.FailureContinue, "obs")
	doc.Profiles[0].Imported = true
	doc.Profiles[0].FirstStepDelay = 3600
	f := newFixture(t, doc)
	executable := f.r.path + ".never-created.exe"
	f.r.start = func(document launcher.Document, profile launcher.Profile, selected []int) (*launcher.Chain, error) {
		scan := func([]launcher.App) launcher.Discovery {
			return launcher.Discovery{Apps: []launcher.Detected{{ID: "obs", Executable: executable}}}
		}
		return launcher.Start(document, profile, scan, &f.r.worker.processes, selected, f.r.path)
	}
	f.r.launch("qa")
	q := f.question()
	if !slices.Equal(q.Actions, []ipc.LauncherAction{ipc.LauncherActionTrust, ipc.LauncherActionCancel}) {
		t.Fatal(q.Actions)
	}
	pages, err := ipc.ReviewPages(q.Message)
	if err != nil {
		t.Fatal(err)
	}
	req := f.answerFor(q, ipc.LauncherActionTrust)
	req.Review = &ipc.ReviewProof{PagesDigest: services.ContentHash(ipc.FramePages(pages)), IssuedMs: ipc.NowMS()}
	f.r.answerChecked(req)
	if f.accepted() != req.Run || f.r.status.Decision != nil || f.r.active == 0 {
		t.Fatal("la confianza no llegó a la cadena")
	}
}

func (f *residentFixture) cancelRequest() ipc.CancelChecked {
	return ipc.CancelChecked{Request: requestID("c"), Instance: f.instance(), Account: account, Run: f.r.active, Revision: f.revision}
}

func TestCancelUsesTheRunningSnapshotAndHasOneEffect(t *testing.T) {
	f, _ := asking(t)
	f.write([]byte("{protected-after-start"))
	req := f.cancelRequest()
	f.r.observe = observation(func(o *ipc.AccountObservation) { o.Policy.State.Kind = ipc.AccessStateRevoked })
	f.send(ipc.LauncherRequest{CancelChecked: &req})
	if f.accepted() != req.Run {
		t.Fatal("no aceptada")
	}
	count := len(f.events())
	f.r.observe = mustNotObserve(t)
	f.r.cancelChecked(req)
	if len(f.events()) != count {
		t.Fatal("efecto repetido")
	}
	f.finishRun()
	want := ipc.ChainOutcome{Kind: ipc.ChainOutcomeCancelled, CancelledReason: ipc.CancelReasonUser}
	if got := f.last(); got.Kind != ipc.EventKindFinished || got.FinishedOutcome != want || f.published().Extension.Active != nil {
		t.Fatalf("%+v", got)
	}
	later := req
	later.Request = requestID("d")
	f.r.cancelChecked(later)
	f.wantOrder(ipc.OrderRejectionWrongRun)
}

func TestCancelRejections(t *testing.T) {
	for _, tc := range []struct {
		name    string
		change  func(*residentFixture, *ipc.CancelChecked)
		observe func() (*ipc.AccountObservation, error)
		want    ipc.OrderRejection
	}{
		{name: "otra instancia", change: func(f *residentFixture, r *ipc.CancelChecked) { r.Instance = elsewhere }, want: ipc.OrderRejectionWrongInstance},
		{name: "otra ejecución", change: func(f *residentFixture, r *ipc.CancelChecked) { r.Run = 999 }, want: ipc.OrderRejectionWrongRun},
		{name: "otra cuenta", change: func(f *residentFixture, r *ipc.CancelChecked) { r.Account = other }, want: ipc.OrderRejectionAccountChanged},
		{name: "otra revisión", change: func(f *residentFixture, r *ipc.CancelChecked) { r.Revision = strings.Repeat("f", 64) }, want: ipc.OrderRejectionRevisionMismatch},
		{name: "sin ámbito", change: func(f *residentFixture, r *ipc.CancelChecked) { f.r.scope = nil }, want: ipc.OrderRejectionUnscopedRun},
		{name: "sin autoridad", observe: timedOut, want: ipc.OrderRejectionAuthorityUnavailable},
		{name: "sin sesión", observe: signedOut, want: ipc.OrderRejectionAccountChanged},
		{name: "cuenta cambiada", observe: observation(func(o *ipc.AccountObservation) { o.Generation = other }), want: ipc.OrderRejectionAccountChanged},
		{name: "política no observable", observe: observation(func(o *ipc.AccountObservation) { o.Policy.Epoch = 0 }), want: ipc.OrderRejectionDenied},
		{name: "anillo agotado", change: func(f *residentFixture, r *ipc.CancelChecked) { f.exhaust(math.MaxUint64) }, want: ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, q := asking(t)
			req := f.cancelRequest()
			f.r.observe = tc.observe
			if f.r.observe == nil {
				f.r.observe = mustNotObserve(t)
			}
			if tc.change != nil {
				tc.change(f, &req)
			}
			f.r.cancelChecked(req)
			if tc.want == "" {
				if f.r.status.Extension != nil {
					t.Fatal("la superficie comprobada debía retirarse")
				}
			} else {
				f.wantOrder(tc.want)
			}
			// Still cancellable: nothing was applied.
			if err := f.r.chain.AnswerChecked(f.r.question, ipc.LauncherActionStop); err != nil || q.ID == 0 {
				t.Fatal(err)
			}
		})
	}
}

func TestCancelOfARunThatEndsDuringTheAuthorityQuery(t *testing.T) {
	f := document(t)
	release := f.hold()
	f.r.launch("qa")
	chain := f.r.chain
	req := f.cancelRequest()
	f.r.observe = func() (*ipc.AccountObservation, error) {
		release()
		waitFor(t, "fin", chain.Finished)
		return observation()()
	}
	f.r.cancelChecked(req)
	f.wantOrder(ipc.OrderRejectionWrongRun)
}

func rehearsal(t *testing.T, apps ...string) (*residentFixture, ipc.RehearseChecked) {
	f := newFixture(t, testDocument(launcher.FailureContinue, apps...))
	return f, ipc.RehearseChecked{Request: requestID("e"), Instance: f.instance(), Account: account, Profile: "qa", Revision: f.revision}
}

func TestRehearsalSelectsEveryStepButTheGameFromTheVerifiedSnapshot(t *testing.T) {
	f, req := rehearsal(t, "lmu", "obs", "lmu", "obs")
	release := f.hold()
	f.r.observe = func() (*ipc.AccountObservation, error) {
		f.write([]byte("{edited-after-snapshot"))
		return observation()()
	}
	f.send(ipc.LauncherRequest{RehearseChecked: &req})
	run := f.accepted()
	if len(f.starts) != 1 || !slices.Equal(f.starts[0], []int{1, 3}) {
		t.Fatal(f.starts)
	}
	if active := f.published().Extension.Active; active == nil || active.Run != run || active.Revision != req.Revision {
		t.Fatal(active)
	}
	count := len(f.events())
	f.r.observe, f.r.start = mustNotObserve(t), mustNotStart(t)
	f.r.rehearseChecked(req)
	if len(f.events()) != count {
		t.Fatal("efecto repetido")
	}
	release()
	f.finishRun()
	results := f.published().Extension.Results
	states := []ipc.StepState{ipc.StepStateNotSelected, ipc.StepStateFailed, ipc.StepStateNotSelected, ipc.StepStateFailed}
	if results == nil || results.Mode != ipc.RunModeRehearsal || results.Run != run || !results.RetryFailed || results.Outcome == nil {
		t.Fatalf("%+v", results)
	}
	for i, step := range results.Steps {
		if step.State != states[i] {
			t.Fatal(results.Steps)
		}
	}
	if string(f.document()) != "{edited-after-snapshot" {
		t.Fatal("se reescribió el documento")
	}
}

func TestRehearsalRejections(t *testing.T) {
	denied := observation(func(o *ipc.AccountObservation) { o.Policy.Live = true })
	startError := func(kind launcher.StartKind) func(launcher.Document, launcher.Profile, []int) (*launcher.Chain, error) {
		return func(launcher.Document, launcher.Profile, []int) (*launcher.Chain, error) {
			return nil, &launcher.StartError{Kind: kind, Message: "qa"}
		}
	}
	for _, tc := range []struct {
		name    string
		apps    []string
		change  func(*residentFixture, *ipc.RehearseChecked)
		observe func() (*ipc.AccountObservation, error)
		start   launcher.StartKind
		want    ipc.OrderRejection
	}{
		{name: "solo el juego", apps: []string{"lmu", "lmu"}, want: ipc.OrderRejectionNoSteps},
		{name: "sin pasos", apps: []string{}, want: ipc.OrderRejectionNoSteps},
		{name: "revisión vieja", change: func(f *residentFixture, r *ipc.RehearseChecked) { f.write(append(f.document(), '\n')) }, want: ipc.OrderRejectionRevisionMismatch},
		{name: "sin archivo", change: func(f *residentFixture, r *ipc.RehearseChecked) { os.Remove(f.r.path) }, want: ipc.OrderRejectionDocumentUnavailable},
		{name: "perfil inexistente", change: func(f *residentFixture, r *ipc.RehearseChecked) { r.Profile = "missing" }, want: ipc.OrderRejectionDocumentUnavailable},
		{name: "documento futuro", change: func(f *residentFixture, r *ipc.RehearseChecked) {
			raw := []byte(`{"version":99,"future":"preserve"}`)
			f.write(raw)
			r.Revision = services.ContentHash(raw)
		}, want: ipc.OrderRejectionDocumentUnavailable},
		{name: "sin autoridad", observe: timedOut, want: ipc.OrderRejectionAuthorityUnavailable},
		{name: "sin sesión", observe: signedOut, want: ipc.OrderRejectionAccountChanged},
		{name: "cuenta cambiada", observe: observation(func(o *ipc.AccountObservation) { o.Generation = other }), want: ipc.OrderRejectionAccountChanged},
		{name: "en directo", observe: denied, want: ipc.OrderRejectionDenied},
		{name: "arranque ocupado", observe: observation(), start: launcher.StartBusy, want: ipc.OrderRejectionBusy},
		{name: "arranque inválido", observe: observation(), start: launcher.StartInvalid, want: ipc.OrderRejectionStartFailed},
		{name: "arranque sin disco", observe: observation(), start: launcher.StartIO, want: ipc.OrderRejectionStartFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			apps := tc.apps
			if apps == nil {
				apps = []string{"obs"}
			}
			f, req := rehearsal(t, apps...)
			f.r.observe, f.r.start = tc.observe, mustNotStart(t)
			if tc.observe == nil {
				f.r.observe = mustNotObserve(t)
			}
			if tc.start != 0 {
				f.r.start = startError(tc.start)
			}
			if tc.change != nil {
				tc.change(f, &req)
			}
			before := f.document()
			f.r.rehearseChecked(req)
			f.wantOrder(tc.want)
			if f.r.chain != nil || f.r.active != 0 || string(before) != string(f.document()) {
				t.Fatal("hubo efectos")
			}
		})
	}
	t.Run("ocupado y agotado", func(t *testing.T) {
		f, _ := asking(t)
		req := ipc.RehearseChecked{Request: requestID("e"), Instance: f.instance(), Account: account, Profile: "qa", Revision: f.revision}
		f.r.observe, f.r.start = mustNotObserve(t), mustNotStart(t)
		f.r.rehearseChecked(req)
		f.wantOrder(ipc.OrderRejectionBusy)
		idle, request := rehearsal(t, "obs")
		idle.r.observe, idle.r.start = mustNotObserve(t), mustNotStart(t)
		idle.exhaust(math.MaxUint64)
		idle.r.rehearseChecked(request)
		if idle.r.status.Extension != nil {
			t.Fatal("la superficie comprobada debía retirarse")
		}
	})
	t.Run("archivo protegido por otro", func(t *testing.T) {
		f, req := rehearsal(t, "obs")
		f.r.observe, f.r.start = mustNotObserve(t), mustNotStart(t)
		name, err := windows.UTF16PtrFromString(f.r.path)
		if err != nil {
			t.Fatal(err)
		}
		held, err := windows.CreateFile(name, windows.GENERIC_READ, 0, nil, windows.OPEN_EXISTING, 0, 0)
		if err != nil {
			t.Fatal(err)
		}
		f.r.rehearseChecked(req)
		f.wantOrder(ipc.OrderRejectionDocumentUnavailable)
		windows.CloseHandle(held)
		if services.ContentHash(f.document()) != f.revision {
			t.Fatal("cambió")
		}
	})
}

// finished is a rehearsal of steps 1 and 3 whose two steps failed.
func finished(t *testing.T) (*residentFixture, ipc.RetryChecked) {
	f, req := rehearsal(t, "lmu", "obs", "lmu", "obs")
	f.r.rehearseChecked(req)
	run := f.accepted()
	f.finishRun()
	return f, ipc.RetryChecked{Request: requestID("a"), Instance: f.instance(), Account: account, Run: run, Profile: "qa",
		Revision: f.revision, Scope: ipc.RetryScopeFailed}
}

func TestRetryFailedThenAllKeepsTheOriginalSelection(t *testing.T) {
	f, req := finished(t)
	f.r.record.failed = []int{3}
	f.send(ipc.LauncherRequest{RetryChecked: &req})
	run := f.accepted()
	if run <= req.Run || !slices.Equal(f.starts[1], []int{3}) || !slices.Equal(f.r.record.original, []int{1, 3}) {
		t.Fatal(f.starts, f.r.record.original)
	}
	count := len(f.events())
	f.r.retryChecked(req)
	if len(f.events()) != count {
		t.Fatal("efecto repetido")
	}
	f.finishRun()
	all := req
	all.Request, all.Run, all.Scope = requestID("b"), run, ipc.RetryScopeAll
	f.r.retryChecked(all)
	if !slices.Equal(f.starts[2], []int{1, 3}) {
		t.Fatal("All recupera el ensayo original", f.starts)
	}
	f.accepted()
	f.finishRun()
	summary := f.r.record.summary
	states := []ipc.StepState{ipc.StepStateNotSelected, ipc.StepStateFailed, ipc.StepStateNotSelected, ipc.StepStateFailed}
	if summary.Mode != ipc.RunModeRehearsal || summary.Outcome == nil {
		t.Fatalf("%+v", summary)
	}
	for i, step := range summary.Steps {
		if step.State != states[i] {
			t.Fatal(summary.Steps)
		}
	}
}

func TestRetryRejections(t *testing.T) {
	denied := observation(func(o *ipc.AccountObservation) { o.Policy.Live = true })
	for _, tc := range []struct {
		name    string
		change  func(*residentFixture, *ipc.RetryChecked)
		observe func() (*ipc.AccountObservation, error)
		start   launcher.StartKind
		want    ipc.OrderRejection
	}{
		{name: "sin resultados", change: func(f *residentFixture, r *ipc.RetryChecked) { f.r.record = nil }, want: ipc.OrderRejectionUnknownRun},
		{name: "sin final", change: func(f *residentFixture, r *ipc.RetryChecked) { f.r.record.summary.Outcome = nil }, want: ipc.OrderRejectionUnknownRun},
		{name: "final desalojado", change: func(f *residentFixture, r *ipc.RetryChecked) {
			e := f.r.status.Extension
			e.Events = slices.DeleteFunc(e.Events, func(e ipc.ExecutionEvent) bool { return e.Kind.Kind == ipc.EventKindFinished })
		}, want: ipc.OrderRejectionUnknownRun},
		{name: "otra ejecución", change: func(f *residentFixture, r *ipc.RetryChecked) { r.Run = 999 }, want: ipc.OrderRejectionUnknownRun},
		{name: "otro perfil", change: func(f *residentFixture, r *ipc.RetryChecked) { r.Profile = "missing" }, want: ipc.OrderRejectionUnknownRun},
		{name: "ya empezó otra", change: func(f *residentFixture, r *ipc.RetryChecked) { beginRun(f.r.status.Extension) }, want: ipc.OrderRejectionUnknownRun},
		{name: "otra cuenta", change: func(f *residentFixture, r *ipc.RetryChecked) { r.Account = other }, want: ipc.OrderRejectionAccountChanged},
		{name: "otra revisión", change: func(f *residentFixture, r *ipc.RetryChecked) { r.Revision = strings.Repeat("f", 64) }, want: ipc.OrderRejectionRevisionMismatch},
		{name: "otra instancia", change: func(f *residentFixture, r *ipc.RetryChecked) { r.Instance = elsewhere }, want: ipc.OrderRejectionWrongInstance},
		{name: "documento editado", change: func(f *residentFixture, r *ipc.RetryChecked) { f.write(append(f.document(), '\n')) }, want: ipc.OrderRejectionRevisionMismatch},
		{name: "sin archivo", change: func(f *residentFixture, r *ipc.RetryChecked) { os.Remove(f.r.path) }, want: ipc.OrderRejectionDocumentUnavailable},
		{name: "nada falló", change: func(f *residentFixture, r *ipc.RetryChecked) { f.r.record.failed = nil }, want: ipc.OrderRejectionNoFailedSteps},
		{name: "nada elegido", change: func(f *residentFixture, r *ipc.RetryChecked) { f.r.record.original, r.Scope = nil, ipc.RetryScopeAll }, want: ipc.OrderRejectionNoSteps},
		{name: "sin autoridad", observe: timedOut, want: ipc.OrderRejectionAuthorityUnavailable},
		{name: "sin sesión", observe: signedOut, want: ipc.OrderRejectionAccountChanged},
		{name: "cuenta cambiada", observe: observation(func(o *ipc.AccountObservation) { o.Generation = other }), want: ipc.OrderRejectionAccountChanged},
		{name: "en directo", observe: denied, want: ipc.OrderRejectionDenied},
		{name: "arranque ocupado", observe: observation(), start: launcher.StartBusy, want: ipc.OrderRejectionBusy},
		{name: "arranque inválido", observe: observation(), start: launcher.StartInvalid, want: ipc.OrderRejectionStartFailed},
		{name: "arranque sin disco", observe: observation(), start: launcher.StartIO, want: ipc.OrderRejectionStartFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, req := finished(t)
			f.r.observe, f.r.start = tc.observe, mustNotStart(t)
			if tc.observe == nil {
				f.r.observe = mustNotObserve(t)
			}
			if tc.start != 0 {
				f.r.start = func(launcher.Document, launcher.Profile, []int) (*launcher.Chain, error) {
					return nil, &launcher.StartError{Kind: tc.start, Message: "qa"}
				}
			}
			if tc.change != nil {
				tc.change(f, &req)
			}
			f.r.retryChecked(req)
			f.wantOrder(tc.want)
			if f.r.chain != nil {
				t.Fatal("arrancó")
			}
		})
	}
	t.Run("con otra cadena en marcha", func(t *testing.T) {
		f, req := finished(t)
		release := f.hold()
		f.r.launch("qa")
		f.r.observe, f.r.start = mustNotObserve(t), mustNotStart(t)
		f.r.retryChecked(req)
		f.wantOrder(ipc.OrderRejectionBusy)
		release()
	})
}

func TestIncompleteOrUnscopedRunsNeverEnableRetry(t *testing.T) {
	f, _ := finished(t)
	release := f.hold()
	f.r.launch("qa")
	f.r.scope = nil
	f.r.beginResults("qa", ipc.RunModeRehearsal, nil)
	if f.r.record != nil {
		t.Fatal("sin ámbito no hay resultados")
	}
	f.r.scope = &activeScope{f.revision, account}
	f.r.beginResults("qa", ipc.RunModeRehearsal, nil)
	f.r.finishResults(f.r.active, ipc.ChainOutcome{Kind: ipc.ChainOutcomeFailed, Reason: ipc.ChainFailureStepFailed}, f.r.chain)
	if f.r.record != nil {
		t.Fatal("un final sin foto completa no permite reintentar")
	}
	release()
}

func removalFixture(t *testing.T) (*residentFixture, ipc.RemoveProfileChecked) {
	doc := testDocument(launcher.FailureContinue, "obs")
	trigger := "qa"
	doc.LmuTriggerProfile = &trigger
	f := newFixture(t, doc)
	return f, ipc.RemoveProfileChecked{Request: requestID("d"), Instance: f.instance(), Account: account, Profile: "qa", Revision: f.revision}
}

func TestRemovalCommitsUnderTheChainLeaseAndOnlyOnce(t *testing.T) {
	f, req := removalFixture(t)
	apps := len(f.r.document.Apps)
	persist := f.r.persist
	f.r.persist = func(path string, next, observed []byte) error {
		var busy *launcher.StartError
		if _, err := launcher.AcquireLease(path); !errors.As(err, &busy) || busy.Kind != launcher.StartBusy {
			t.Error("la cadena podría empezar durante el borrado", err)
		}
		return persist(path, next, observed)
	}
	f.send(ipc.LauncherRequest{RemoveProfileChecked: &req})
	events := f.events()
	if len(events) != 2 || events[0].Kind.Receipt.Kind != ipc.RemovalReceiptAccepted ||
		events[1].Kind.Outcome != (ipc.RemovalOutcome{Kind: ipc.RemovalOutcomeRemoved, Revision: services.ContentHash(f.document())}) {
		t.Fatalf("%+v", events)
	}
	doc, err := launcher.DocumentFromBytes(f.document())
	if err != nil || len(doc.Profiles) != 0 || doc.LmuTriggerProfile != nil || len(doc.Apps) != apps {
		t.Fatal(doc, err)
	}
	status := f.published()
	if len(status.Profiles) != 0 || status.Extension.Ownership == nil || status.Extension.Ownership.Kind != ipc.OwnershipKnown || len(status.Extension.Ownership.Profiles) != 0 {
		t.Fatalf("%+v", status)
	}
	f.r.observe, f.r.persist = mustNotObserve(t), func(string, []byte, []byte) error { t.Error("escritura repetida"); return nil }
	f.r.removeProfile(req)
	if len(f.events()) != 2 {
		t.Fatal("efecto repetido")
	}
	f.send(ipc.LauncherRequest{Launch: &ipc.LauncherRequestLaunch{Profile: "qa"}})
	if f.r.chain != nil {
		t.Fatal("relanzó un perfil borrado")
	}
	lease, err := launcher.AcquireLease(f.r.path)
	if err != nil {
		t.Fatal(err)
	}
	lease.Close()
}

func TestRemovalWriteFailuresKeepTheCache(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit bool
		want ipc.RemovalRejection
	}{{"editor concurrente", true, ipc.RemovalRejectionWriteConflict}, {"disco", false, ipc.RemovalRejectionIo}} {
		t.Run(tc.name, func(t *testing.T) {
			f, req := removalFixture(t)
			persist := f.r.persist
			f.r.persist = func(path string, next, observed []byte) error {
				if tc.edit {
					f.write(append(slices.Clone(observed), '\n'))
					return persist(path, next, observed)
				}
				return os.ErrPermission
			}
			f.r.removeProfile(req)
			if got := f.last().Outcome; got != (ipc.RemovalOutcome{Kind: ipc.RemovalOutcomeFailed, Reason: tc.want}) {
				t.Fatalf("%+v", got)
			}
			if len(f.r.document.Profiles) != 1 || services.ContentHash(f.r.data) != req.Revision {
				t.Fatal("la caché cambió")
			}
		})
	}
	if files.KindOf(os.ErrPermission) != files.Local {
		t.Fatal("clasificación")
	}
}

func TestRemovalRejections(t *testing.T) {
	revoked := observation(func(o *ipc.AccountObservation) { o.Policy.State.Kind = ipc.AccessStateRevoked })
	for _, tc := range []struct {
		name    string
		change  func(*residentFixture, *ipc.RemoveProfileChecked)
		observe func() (*ipc.AccountObservation, error)
		want    ipc.RemovalRejection
	}{
		{name: "otra instancia", change: func(f *residentFixture, r *ipc.RemoveProfileChecked) { r.Instance = elsewhere }, want: ipc.RemovalRejectionWrongInstance},
		{name: "cuenta", change: func(f *residentFixture, r *ipc.RemoveProfileChecked) { r.Account = other }, want: ipc.RemovalRejectionAccountChanged},
		{name: "sin autoridad", observe: timedOut, want: ipc.RemovalRejectionAuthorityUnavailable},
		{name: "denegada", observe: revoked, want: ipc.RemovalRejectionDenied},
		{name: "revisión", change: func(f *residentFixture, r *ipc.RemoveProfileChecked) { r.Revision = strings.Repeat("f", 64) }, want: ipc.RemovalRejectionRevisionMismatch},
		{name: "sin archivo", change: func(f *residentFixture, r *ipc.RemoveProfileChecked) { os.Remove(f.r.path) }, want: ipc.RemovalRejectionDocumentUnavailable},
		{name: "ilegible", change: func(f *residentFixture, r *ipc.RemoveProfileChecked) {
			f.write([]byte("{protected"))
			r.Revision = services.ContentHash([]byte("{protected"))
		}, want: ipc.RemovalRejectionDocumentUnavailable},
		{name: "perfil inexistente", change: func(f *residentFixture, r *ipc.RemoveProfileChecked) { r.Profile = "no" }, want: ipc.RemovalRejectionDocumentUnavailable},
		// The account and permission are checked before the document is read.
		{name: "cuenta antes que documento", change: func(f *residentFixture, r *ipc.RemoveProfileChecked) {
			os.Remove(f.r.path)
			r.Account = other
		}, want: ipc.RemovalRejectionAccountChanged},
		{name: "permiso antes que revisión", change: func(f *residentFixture, r *ipc.RemoveProfileChecked) { r.Revision = strings.Repeat("0", 64) }, observe: revoked, want: ipc.RemovalRejectionDenied},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, req := removalFixture(t)
			if tc.observe != nil {
				f.r.observe = tc.observe
			}
			if tc.change != nil {
				tc.change(f, &req)
			}
			before := f.document()
			f.r.persist = func(string, []byte, []byte) error { t.Error("no debía escribir"); return nil }
			f.r.removeProfile(req)
			want := ipc.RemovalReceipt{Kind: ipc.RemovalReceiptRejected, Reason: tc.want}
			if got := f.last(); got.Kind != ipc.EventKindRemovalReceived || got.Receipt != want {
				t.Fatalf("%+v", got)
			}
			if string(before) != string(f.document()) || len(f.r.document.Profiles) != 1 {
				t.Fatal("hubo efectos")
			}
		})
	}
	t.Run("cadena y bloqueo ajeno", func(t *testing.T) {
		f, req := removalFixture(t)
		release := f.hold()
		f.r.launch("qa")
		f.r.removeProfile(req)
		if f.last().Receipt.Reason != ipc.RemovalRejectionBusy {
			t.Fatal(f.last())
		}
		release()
		f.finishRun()
		lease, err := launcher.AcquireLease(f.r.path)
		if err != nil {
			t.Fatal(err)
		}
		defer lease.Close()
		req.Request = requestID("e")
		f.r.removeProfile(req)
		if f.last().Receipt.Reason != ipc.RemovalRejectionBusy {
			t.Fatal(f.last())
		}
	})
	t.Run("anillo agotado", func(t *testing.T) {
		f, req := removalFixture(t)
		f.r.observe = mustNotObserve(t)
		f.exhaust(math.MaxUint64)
		f.r.removeProfile(req)
		if f.r.status.Extension != nil || len(f.r.document.Profiles) != 1 {
			t.Fatal("estado")
		}
	})
}

// Only handles of ours count: a live one blocks deletion and a process started
// by someone else is never claimed.
func TestRemovalRespectsOnlyOwnedProcesses(t *testing.T) {
	f, req := removalFixture(t)
	outside := self("sleep")
	external := exec.Command(outside.Path, outside.Args...)
	external.SysProcAttr = &syscall.SysProcAttr{CreationFlags: noWindow}
	if err := external.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { external.Process.Kill(); external.Wait() }()
	owned := exec.Command(outside.Path, outside.Args...)
	owned.SysProcAttr = &syscall.SysProcAttr{CreationFlags: noWindow}
	if err := owned.Start(); err != nil {
		t.Fatal(err)
	}
	stranger, mine := observe(t, uint32(external.Process.Pid)), observe(t, uint32(owned.Process.Pid))
	liveness := func() bool {
		f.r.publish()
		ownership := f.published().Extension.Ownership
		return ownership.Kind == ipc.OwnershipKnown && ownership.Profiles[0].OwnedLive
	}
	if liveness() {
		t.Fatal("se atribuyó un proceso ajeno")
	}
	f.r.worker.processes.Record("qa", "fixture", outside.Path, owned.Process)
	if !liveness() {
		t.Fatal("no ve el propio")
	}
	f.r.removeProfile(req)
	if f.last().Receipt.Reason != ipc.RemovalRejectionOwnedLive {
		t.Fatal(f.last())
	}
	// Forced exit closes the apps of close-on-exit profiles even with the
	// worker stuck, and nothing else.
	f.r.worker.closeProfiles = []string{"qa"}
	start := time.Now()
	f.r.worker.ForceOnExit()
	if !mine.dead(soon()) || stranger.dead(0) || time.Since(start) > soon() {
		t.Fatal("cierre forzado")
	}
	if liveness() {
		t.Fatal("sigue contando un proceso muerto")
	}
	req.Request = requestID("e")
	f.r.removeProfile(req)
	if f.last().Outcome.Kind != ipc.RemovalOutcomeRemoved {
		t.Fatal(f.last())
	}
}

func TestAnUnknownProfileInTheRegistryMeansUnknownOwnership(t *testing.T) {
	f, req := removalFixture(t)
	program := self("sleep")
	owned := exec.Command(program.Path, program.Args...)
	owned.SysProcAttr = &syscall.SysProcAttr{CreationFlags: noWindow}
	if err := owned.Start(); err != nil {
		t.Fatal(err)
	}
	f.r.worker.processes.Record("removed-by-someone", "fixture", program.Path, owned.Process)
	t.Cleanup(func() { _ = f.r.worker.processes.CloseProfile("removed-by-someone") })
	f.r.publish()
	if ownership := f.published().Extension.Ownership; ownership.Kind != ipc.OwnershipUnknown {
		t.Fatalf("%+v", ownership)
	}
	f.r.removeProfile(req)
	if f.last().Receipt.Reason != ipc.RemovalRejectionOwnershipUnknown {
		t.Fatal(f.last())
	}
}
