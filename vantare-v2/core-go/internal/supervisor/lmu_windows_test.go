package supervisor

import (
	"context"
	"errors"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"vantare/core/internal/ipc"
	"vantare/core/internal/launcher"
)

// lmuFixture has "qa" chosen to start with LMU and a fake detector: no game, no
// process list.
func lmuFixture(t *testing.T) (*residentFixture, *bool) {
	document := testDocument(launcher.FailureContinue, "obs")
	chosen := "qa"
	document.LmuTriggerProfile = &chosen
	f := newFixture(t, document)
	open := new(bool)
	f.r.lmuOpen = func(launcher.Document) (bool, error) { return *open, nil }
	return f, open
}

// see is one poll of the detector with LMU in that state.
func (f *residentFixture) see(open *bool, value bool) {
	*open = value
	f.r.watchLMU()
}

// end waits for the running chain and collects it.
func (f *residentFixture) end() {
	f.t.Helper()
	waitFor(f.t, "fin de la cadena", func() bool { f.r.progress(); return f.r.chain == nil })
}

func (f *residentFixture) wantStarts(n int) {
	f.t.Helper()
	if len(f.starts) != n {
		f.t.Fatalf("cadenas = %d, se esperaban %d (%v)", len(f.starts), n, f.r.status.Error)
	}
}

func TestLMUTriggerFiresOncePerOpening(t *testing.T) {
	f, open := lmuFixture(t)
	f.see(open, false)
	f.see(open, true)
	f.wantStarts(1)
	if f.last().Kind != ipc.EventKindStarted {
		t.Fatal("la cadena se observa como las de los atajos", f.last())
	}
	f.end()
	f.see(open, true)
	f.wantStarts(1)
	f.see(open, false)
	f.see(open, true)
	f.wantStarts(2)
}

func TestLMUTriggerIgnoresAGameAlreadyOpen(t *testing.T) {
	f, open := lmuFixture(t)
	f.see(open, true)
	f.see(open, true)
	f.wantStarts(0)
	f.see(open, false)
	f.see(open, true)
	f.wantStarts(1)
}

func TestLMUTriggerFollowsTheChoiceWithoutFiringByItself(t *testing.T) {
	f, open := lmuFixture(t)
	chosen := f.r.document
	none := chosen
	none.LmuTriggerProfile = nil
	polls := 0
	f.r.lmuOpen = func(launcher.Document) (bool, error) { polls++; return *open, nil }
	f.see(open, false)
	f.save(none)
	f.r.reload()
	f.see(open, true)
	f.see(open, true)
	if polls != 1 {
		t.Fatal("sin perfil elegido no se sondea", polls)
	}
	f.save(chosen)
	f.r.reload()
	f.see(open, true)
	f.wantStarts(0)
	f.see(open, false)
	f.see(open, true)
	f.wantStarts(1)
}

func TestLMUTriggerKeepsTheLaunchDefences(t *testing.T) {
	live := observation(func(o *ipc.AccountObservation) { o.Policy.Live = true })
	revoked := observation(func(o *ipc.AccountObservation) { o.Policy.State = ipc.AccessState{Kind: ipc.AccessStateRevoked} })
	calls := 0
	changed := func() (*ipc.AccountObservation, error) {
		calls++
		return observation(func(o *ipc.AccountObservation) {
			if calls > 1 {
				o.Generation = other
			}
		})()
	}
	for name, c := range map[string]struct {
		observe func() (*ipc.AccountObservation, error)
		want    ipc.LaunchRejection
	}{
		"en pista":      {live, ipc.LaunchRejectionDenied},
		"sin derecho":   {revoked, ipc.LaunchRejectionDenied},
		"otra cuenta":   {changed, ipc.LaunchRejectionAccountChanged},
		"sin sesión":    {signedOut, ""},
		"sin autoridad": {timedOut, ""},
	} {
		f, open := lmuFixture(t)
		f.r.observe = c.observe
		f.see(open, false)
		f.see(open, true)
		f.wantStarts(0)
		want := "inicio con LMU: cuenta o ejecución no disponibles"
		if c.want != "" {
			want = "inicio con LMU: " + string(c.want)
		}
		if f.r.status.Error == nil || *f.r.status.Error != want {
			t.Fatal(name, f.r.status.Error)
		}
		if published := f.published(); published.Error == nil || *published.Error != want {
			t.Fatal(name, "el fallo se publica", published.Error)
		}
	}
}

func TestLMUTriggerNeverRunsAnUnreviewedImportedProfile(t *testing.T) {
	t.Setenv("VANTARE_NATIVE_DATA_ROOT", t.TempDir())
	f, open := lmuFixture(t)
	document := f.r.document
	document.Profiles[0].Imported = true
	f.save(document)
	f.r.reload()
	// The review needs a path to show; the file never exists, so nothing can run.
	executable := f.r.path + ".never-created.exe"
	f.r.start = func(d launcher.Document, p launcher.Profile, selected []int) (*launcher.Chain, error) {
		scan := func([]launcher.App) launcher.Discovery {
			return launcher.Discovery{Apps: []launcher.Detected{{ID: "obs", Executable: executable}}}
		}
		return launcher.Start(d, p, scan, &f.r.worker.processes, selected, f.r.path)
	}
	f.see(open, false)
	f.see(open, true)
	question := f.question()
	if !slices.Contains(question.Actions, ipc.LauncherActionTrust) || f.r.chain.Finished() {
		t.Fatal("espera la revisión")
	}
	for _, step := range f.r.chain.StepResults().Steps {
		if step.State != ipc.StepStatePending {
			t.Fatal("ningún paso se ejecuta sin revisar", step.State)
		}
	}
}

func TestLMUTriggerWithABusyChain(t *testing.T) {
	f, open := lmuFixture(t)
	document := f.r.document
	second := document.Profiles[0]
	second.ID = "otro"
	document.Profiles = append(document.Profiles, second)
	f.save(document)
	f.r.reload()
	release := f.hold()
	f.r.launch("otro")
	f.see(open, false)
	f.see(open, true)
	f.wantStarts(1)
	if f.r.status.Error == nil || *f.r.status.Error != "ya hay una cadena residente activa" {
		t.Fatal(f.r.status.Error)
	}
	release()
	f.end()
	f.see(open, true)
	f.wantStarts(1)
}

func TestTheGameOpenedByTheChosenProfileDoesNotFireItAgain(t *testing.T) {
	for name, pollBeforeEnd := range map[string]bool{"sondeo durante la cadena": true, "cadena que acaba antes del sondeo": false} {
		f, open := lmuFixture(t)
		f.see(open, false)
		release := f.hold()
		f.r.launch("qa")
		*open = true // its LMU step opens the game
		if pollBeforeEnd {
			f.r.watchLMU()
		}
		release()
		f.end()
		f.r.watchLMU()
		f.wantStarts(1)
		if f.r.status.Error != nil {
			t.Fatal(name, *f.r.status.Error)
		}
	}
}

func TestLMUTriggerDetectorFailureIsPublishedAndNotAnOpening(t *testing.T) {
	f, open := lmuFixture(t)
	f.see(open, false)
	f.r.lmuOpen = func(launcher.Document) (bool, error) { return false, errors.New("sin lista de procesos") }
	f.r.watchLMU()
	if published := f.published(); published.Error == nil || *published.Error != "inicio con LMU: sin lista de procesos" {
		t.Fatal(published.Error)
	}
	f.wantStarts(0)
}

// The real loop: it polls on its own, picks up a choice made meanwhile and stops
// polling once it is told to close.
func TestResidentLoopWatchesLMUUntilItCloses(t *testing.T) {
	document := testDocument(launcher.FailureContinue, "obs")
	f := newFixture(t, document)
	var open atomic.Bool
	var polls atomic.Int32
	started := make(chan string, 4)
	start := f.r.start
	f.r.start = func(d launcher.Document, p launcher.Profile, selected []int) (*launcher.Chain, error) {
		started <- p.ID
		return start(d, p, selected)
	}
	f.r.lmuOpen = func(launcher.Document) (bool, error) { polls.Add(1); return open.Load(), nil }
	f.r.lmuEvery = 10 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); f.r.run(ctx, nil) }()
	defer func() { cancel(); <-done }()

	chosen := "qa"
	document.LmuTriggerProfile = &chosen
	f.save(document)
	waitFor(t, "primer sondeo", func() bool { return polls.Load() > 1 })
	open.Store(true)
	select {
	case <-started:
	case <-time.After(30 * time.Second):
		t.Fatal("no disparó")
	}
	seen := polls.Load()
	waitFor(t, "más sondeos", func() bool { return polls.Load() > seen+5 })
	if len(started) != 0 {
		t.Fatal("una sola vez por apertura")
	}
	cancel()
	<-done
	closed := polls.Load()
	open.Store(false)
	time.Sleep(50 * time.Millisecond)
	open.Store(true)
	time.Sleep(50 * time.Millisecond)
	if polls.Load() != closed || len(started) != 0 {
		t.Fatal("nada mientras se cierra")
	}
}

// La apertura se atiende en cuanto la cuenta contesta, una sola vez.
func TestLMUTriggerRetriesUntilTheAccountAnswers(t *testing.T) {
	f, open := lmuFixture(t)
	good := f.r.observe
	f.r.observe = timedOut
	f.see(open, false)
	f.see(open, true)
	f.see(open, true)
	f.r.observe = good
	f.see(open, true)
	f.wantStarts(1)
	f.end()
	f.see(open, true)
	f.wantStarts(1)
}

func TestLMUTriggerStopsRetrying(t *testing.T) {
	live := observation(func(o *ipc.AccountObservation) { o.Policy.Live = true })
	for name, give := range map[string]func(*residentFixture, *bool){
		"pasado el minuto": func(f *residentFixture, open *bool) { f.r.lmuUntil = time.Now() },
		"LMU cerrado":      func(f *residentFixture, open *bool) { f.see(open, false); f.r.lmuUntil = time.Time{} },
		"ya en pista": func(f *residentFixture, open *bool) {
			f.r.observe = live
			f.see(open, true)
		},
	} {
		f, open := lmuFixture(t)
		good := f.r.observe
		f.r.observe = timedOut
		f.see(open, false)
		f.see(open, true)
		give(f, open)
		f.r.observe = good
		if name != "LMU cerrado" {
			f.see(open, true)
		}
		if len(f.starts) != 0 {
			t.Error(name, "arrancó", len(f.starts))
		}
	}
}
