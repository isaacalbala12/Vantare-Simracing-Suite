package supervisor

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"

	"vantare/core/internal/ipc"
	"vantare/core/internal/launcher"
)

// loop runs the real resident loop, launching profile at start, until stop.
func (f *residentFixture) loop(profile *string) (stop func()) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		f.r.run(ctx, profile)
	}()
	return func() {
		cancel()
		<-done
	}
}

// A trigger that fails with the Hub window closed must still be there when the
// user opens it, several document reloads later. Every status the loop saves is
// inspected, so no sampling can miss a gap.
func TestAFailedTriggerSurvivesTheDocumentReloads(t *testing.T) {
	f := newFixture(t, testDocument(launcher.FailureContinue, "obs"))
	f.r.start = func(launcher.Document, launcher.Profile, []int) (*launcher.Chain, error) {
		return nil, &launcher.StartError{Kind: launcher.StartBusy, Message: "cadena ocupada"}
	}
	var failed time.Time
	var lost time.Duration
	saved := 0
	f.r.save = func(raw []byte) {
		var status ipc.LauncherStatus
		if err := json.Unmarshal(raw, &status); err != nil {
			t.Error(err)
		}
		switch {
		case status.UpdatedMs == 0: // shutdown
		case status.Error != nil:
			saved++
			if failed.IsZero() {
				failed = time.Now()
			}
		case !failed.IsZero() && lost == 0:
			lost = max(time.Since(failed), 1)
		}
	}
	profile := "qa"
	stop := f.loop(&profile)
	time.Sleep(1600 * time.Millisecond)
	stop()
	if lost != 0 {
		t.Fatalf("el aviso desapareció a los %v", lost)
	}
	if saved < 3 {
		t.Fatalf("solo %d estados con aviso", saved)
	}
}

// failTrigger leaves a failed hotkey launch published.
func failTrigger(t *testing.T) *residentFixture {
	t.Helper()
	f := newFixture(t, testDocument(launcher.FailureContinue, "obs"))
	f.r.start = func(launcher.Document, launcher.Profile, []int) (*launcher.Chain, error) {
		return nil, &launcher.StartError{Kind: launcher.StartBusy, Message: "cadena ocupada"}
	}
	f.r.launch("qa")
	f.r.start = f.starter(nil)
	f.r.reload()
	f.wantNotice("cadena ocupada")
	return f
}

// wantNotice publishes and compares what the Hub reads; "" is no error.
func (f *residentFixture) wantNotice(want string) {
	f.t.Helper()
	f.r.publish()
	got := ""
	if message := f.published().Error; message != nil {
		got = *message
	}
	if got != want {
		f.t.Fatalf("aviso = %q, se esperaba %q", got, want)
	}
}

func TestANoticeLeavesTheLoadedDocumentAlone(t *testing.T) {
	f := failTrigger(t)
	if f.r.status.Error != nil {
		t.Fatal("el aviso no es un error del documento:", *f.r.status.Error)
	}
	if o := f.r.ownership(); o.Kind != ipc.OwnershipKnown {
		t.Fatalf("propiedad = %+v", o)
	}
}

func TestAChainThatStartsClearsTheNotice(t *testing.T) {
	f := failTrigger(t)
	f.r.launch("qa")
	f.finishRun()
	f.wantNotice("")
}

func TestEditingTheDocumentClearsTheNotice(t *testing.T) {
	f := failTrigger(t)
	f.save(testDocument(launcher.FailureContinue, "obs", "lmu"))
	f.r.reload()
	f.wantNotice("")
}

func TestTheNoticeExpires(t *testing.T) {
	f := newFixture(t, testDocument(launcher.FailureContinue, "obs"))
	before := time.Now()
	f.r.launch("no-existe")
	if left := f.r.noticeUntil.Sub(before); left < 2*time.Hour || left > 2*time.Hour+time.Minute {
		t.Fatalf("plazo = %v", left)
	}
	f.r.reload()
	f.wantNotice("perfil inexistente")
	f.r.noticeUntil = time.Now()
	f.wantNotice("")
}

// A document error hides the notice and goes away once corrected.
func TestADocumentErrorStillClearsWhenCorrected(t *testing.T) {
	f := failTrigger(t)
	valid := f.document()
	if err := os.WriteFile(f.r.path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	f.r.reload()
	if f.r.status.Error == nil {
		t.Fatal("sin error de documento")
	}
	f.wantNotice(*f.r.status.Error)
	f.write(valid)
	f.r.reload()
	f.wantNotice("cadena ocupada")

	f = newFixture(t, testDocument(launcher.FailureContinue, "obs"))
	f.write([]byte("{"))
	f.r.reload()
	f.save(testDocument(launcher.FailureContinue, "obs"))
	f.r.reload()
	f.wantNotice("")
}

func TestAFailedLMUStartSurvivesTheDocumentReloads(t *testing.T) {
	f, open := lmuFixture(t)
	f.r.observe = signedOut
	f.see(open, false)
	f.see(open, true)
	f.r.reload()
	f.wantNotice("inicio con LMU: cuenta o ejecución no disponibles")
}
