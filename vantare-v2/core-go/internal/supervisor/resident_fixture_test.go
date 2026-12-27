package supervisor

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"vantare/core/internal/ipc"
	"vantare/core/internal/ipc/files"
	"vantare/core/internal/launcher"
	"vantare/core/internal/services"
)

var (
	account   = ipc.AccountGeneration(strings.Repeat("a", 64))
	other     = ipc.AccountGeneration(strings.Repeat("f", 64))
	elsewhere = ipc.ResidentInstance(strings.Repeat("f", 64))
)

func requestID(c string) ipc.RequestID { return ipc.RequestID(strings.Repeat(c, 32)) }

func observation(change ...func(*ipc.AccountObservation)) func() (*ipc.AccountObservation, error) {
	return func() (*ipc.AccountObservation, error) {
		o := &ipc.AccountObservation{Generation: account, Policy: ipc.Policy{Version: ipc.ControlVersion, Epoch: 1, Revision: 1,
			CheckedAtMs: ipc.NowMS(), State: ipc.AccessState{Kind: ipc.AccessStateActive}}}
		for _, apply := range change {
			apply(o)
		}
		return o, nil
	}
}

func timedOut() (*ipc.AccountObservation, error)  { return nil, os.ErrDeadlineExceeded }
func signedOut() (*ipc.AccountObservation, error) { return nil, nil }

type residentFixture struct {
	t        *testing.T
	r        *resident
	revision string
	starts   [][]int // selection of every chain started through the fixture
	release  chan struct{}
}

func stepsOf(apps ...string) launcher.List[launcher.Step] {
	steps := launcher.List[launcher.Step]{}
	for _, app := range apps {
		args := launcher.List[string]{"snapshot"}
		steps = append(steps, launcher.Step{AppID: app, ArgsOverride: &args})
	}
	return steps
}

// testDocument has one profile "qa"; no app can ever be found, so no chain
// started by these tests launches a program.
func testDocument(failure launcher.Failure, apps ...string) launcher.Document {
	document := launcher.DefaultDocument()
	profile := launcher.NewProfile("qa", "QA")
	profile.SetPolicy(launcher.Policy{AlreadyRunning: launcher.RunningAsk, Failure: failure, Cancel: launcher.CloseLeave,
		Exit: launcher.CloseLeave, Retry: launcher.RetryAsk})
	profile.Steps = stepsOf(apps...)
	document.Profiles = launcher.List[launcher.Profile]{profile}
	return document
}

func newFixture(t *testing.T, document launcher.Document) *residentFixture {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "launcher.json")
	_, cancel := context.WithCancel(context.Background())
	f := &residentFixture{t: t, r: newResident(path, false, &residentWorker{cancel: cancel, done: make(chan struct{})})}
	f.save(document)
	f.r.reload()
	if f.r.status.Error != nil {
		t.Fatal(*f.r.status.Error)
	}
	f.r.observe = observation()
	f.r.start = f.starter(nil)
	t.Cleanup(func() {
		if f.release != nil {
			close(f.release)
			f.release = nil
		}
		if f.r.chain != nil {
			f.r.chain.Cancel()
			_ = f.r.chain.Shutdown()
		}
		cancel()
	})
	return f
}

// starter launches real chains over an empty discovery; gate, if not nil, holds
// the worker before it looks at any step.
func (f *residentFixture) starter(gate chan struct{}) func(launcher.Document, launcher.Profile, []int) (*launcher.Chain, error) {
	return func(document launcher.Document, profile launcher.Profile, selected []int) (*launcher.Chain, error) {
		f.starts = append(f.starts, selected)
		scan := func([]launcher.App) launcher.Discovery {
			if gate != nil {
				<-gate
			}
			return launcher.Discovery{}
		}
		return launcher.Start(document, profile, scan, &f.r.worker.processes, selected, f.r.path)
	}
}

// hold makes the next chains wait until the returned function is called.
func (f *residentFixture) hold() func() {
	gate := make(chan struct{})
	f.release = gate
	f.r.start = f.starter(gate)
	return func() {
		close(gate)
		f.release = nil
		f.r.start = f.starter(nil)
	}
}

// save writes the document and records its revision.
func (f *residentFixture) save(document launcher.Document) {
	f.t.Helper()
	raw, err := document.Bytes()
	if err != nil {
		f.t.Fatal(err)
	}
	f.write(raw)
	f.revision = services.ContentHash(raw)
}

func (f *residentFixture) write(raw []byte) {
	f.t.Helper()
	if err := os.WriteFile(f.r.path, raw, 0o600); err != nil {
		f.t.Fatal(err)
	}
}

func (f *residentFixture) document() []byte {
	raw, _ := os.ReadFile(f.r.path)
	return raw
}

func (f *residentFixture) instance() ipc.ResidentInstance { return f.r.status.Extension.Instance }

func (f *residentFixture) events() []ipc.ExecutionEvent {
	return append([]ipc.ExecutionEvent(nil), f.r.status.Extension.Events...)
}

func (f *residentFixture) last() ipc.EventKind {
	f.t.Helper()
	events := f.events()
	if len(events) == 0 {
		f.t.Fatal("sin eventos")
	}
	return events[len(events)-1].Kind
}

func (f *residentFixture) wantLaunch(reason ipc.LaunchRejection) {
	f.t.Helper()
	got := f.last()
	want := ipc.LaunchReceipt{Kind: ipc.LaunchReceiptRejected, Reason: reason}
	if got.Kind != ipc.EventKindReceived || got.ReceivedReceipt != want {
		f.t.Fatalf("recibo = %+v, se esperaba %q", got, reason)
	}
}

func (f *residentFixture) wantOrder(reason ipc.OrderRejection) {
	f.t.Helper()
	got := f.last()
	want := ipc.OrderReceipt{Kind: ipc.OrderReceiptRejected, Reason: reason}
	if got.Kind != ipc.EventKindOrderReceived || got.OrderReceivedReceipt != want {
		f.t.Fatalf("recibo = %+v, se esperaba %q", got, reason)
	}
}

func (f *residentFixture) accepted() ipc.RunID {
	f.t.Helper()
	got := f.last()
	switch {
	case got.Kind == ipc.EventKindReceived && got.ReceivedReceipt.Kind == ipc.LaunchReceiptAccepted:
		return got.ReceivedReceipt.Run
	case got.Kind == ipc.EventKindOrderReceived && got.OrderReceivedReceipt.Kind == ipc.OrderReceiptAccepted:
		return got.OrderReceivedReceipt.Run
	}
	f.t.Fatalf("no aceptada: %+v", got)
	return 0
}

// exhaust leaves the ring with the given last sequence.
func (f *residentFixture) exhaust(last ipc.RunID) {
	extension := f.r.status.Extension
	extension.Events = []ipc.ExecutionEvent{{Seq: last, Kind: ipc.EventKind{Kind: ipc.EventKindStarted, Run: last}}}
	extension.FirstRetainedSeq = last
}

// question runs the resident loop steps until the chain asks.
func (f *residentFixture) question() ipc.Decision {
	f.t.Helper()
	waitFor(f.t, "pregunta", func() bool { f.r.progress(); return f.r.status.Decision != nil })
	return *f.r.status.Decision
}

// finishRun runs the resident until the chain is collected.
func (f *residentFixture) finishRun() {
	f.t.Helper()
	waitFor(f.t, "fin de la cadena", func() bool { f.r.progress(); return f.r.chain == nil })
}

func (f *residentFixture) published() ipc.LauncherStatus {
	f.t.Helper()
	// Shares deletion, like the Hub: os.ReadFile would block the replacement.
	raw, err := files.Read(ipc.LauncherStatusPath(f.r.path), files.MaxDocument)
	if err != nil {
		f.t.Fatal(err)
	}
	var status ipc.LauncherStatus
	if err := json.Unmarshal(raw, &status); err != nil {
		f.t.Fatal(err)
	}
	return status
}

// send writes a request to the mailbox and lets the resident consume it.
func (f *residentFixture) send(request ipc.LauncherRequest) {
	f.t.Helper()
	raw, err := json.Marshal(request)
	if err != nil {
		f.t.Fatal(err)
	}
	f.sendRaw(raw)
}

func (f *residentFixture) sendRaw(raw []byte) {
	f.t.Helper()
	path := ipc.LauncherRequestPath(f.r.path)
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		f.t.Fatal(err)
	}
	f.r.request()
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		f.t.Fatal("la petición no se consumió")
	}
}

func (f *residentFixture) launchRequest() ipc.LaunchChecked {
	return ipc.LaunchChecked{Request: requestID("a"), Instance: f.instance(), Profile: "qa", Revision: f.revision, Account: account}
}

// mustNotObserve fails the test if the authority is asked.
func mustNotObserve(t *testing.T) func() (*ipc.AccountObservation, error) {
	return func() (*ipc.AccountObservation, error) {
		t.Error("no debía consultar la autoridad")
		return timedOut()
	}
}

func mustNotStart(t *testing.T) func(launcher.Document, launcher.Profile, []int) (*launcher.Chain, error) {
	return func(launcher.Document, launcher.Profile, []int) (*launcher.Chain, error) {
		t.Error("no debía arrancar")
		return nil, &launcher.StartError{Kind: launcher.StartIO, Message: "qa"}
	}
}

func soon() time.Duration { return 5 * time.Second }
