package supervisor

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"vantare/core/internal/ipc"
	"vantare/core/internal/ipc/pipe"
	"vantare/core/internal/launcher"
	"vantare/core/internal/services"
	"vantare/core/internal/services/diagnostics"

	"golang.org/x/sys/windows"
)

func TestFutureDocumentIsRejectedWithoutRewritingIt(t *testing.T) {
	f := newFixture(t, testDocument(launcher.FailureContinue, "obs"))
	future := []byte(`{"version":2,"apps":[],"profiles":[],"lmu_trigger_profile":null}`)
	f.write(future)
	f.r.reload()
	if f.r.status.Error == nil || len(f.r.document.Profiles) != 1 || string(f.document()) != string(future) {
		t.Fatal("se conserva la última configuración válida y el archivo")
	}
}

func TestImportedProvenanceIsRestoredWithoutRewriting(t *testing.T) {
	doc := testDocument(launcher.FailureContinue)
	doc.Profiles[0].ID = "legacy"
	raw, err := doc.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	raw = []byte(strings.TrimSuffix(string(raw), "\n}") + ",\n  \"wails_import\": {\"source\":\"D:/a.json\",\"launcher\":{\"launcherProfiles\":[{\"id\":\"legacy\"}]}}\n}")
	f := newFixture(t, testDocument(launcher.FailureContinue))
	f.write(raw)
	f.r.reload()
	if !f.r.document.Profiles[0].Imported || string(f.document()) != string(raw) {
		t.Fatal(f.r.status.Error)
	}
}

func TestAMissingFileIsTheDefaultAndAnEmptyOneIsAnError(t *testing.T) {
	f := newFixture(t, testDocument(launcher.FailureContinue, "obs"))
	if err := os.Remove(f.r.path); err != nil {
		t.Fatal(err)
	}
	f.r.reload()
	if f.r.status.Error != nil || len(f.r.status.Profiles) != 0 {
		t.Fatal(f.r.status.Error)
	}
	f.save(testDocument(launcher.FailureContinue, "obs"))
	f.r.reload()
	f.write(nil)
	f.r.reload()
	if f.r.status.Error == nil {
		t.Fatal("un archivo vacío está corrupto")
	}
}

func TestStatusStopsRunningWhenTheChainEndsWithNothingPending(t *testing.T) {
	f, _ := asking(t)
	f.r.publish()
	if !f.published().Running {
		t.Fatal("en marcha")
	}
	chain := f.r.chain
	chain.PrepareShutdown()
	waitFor(t, "fin", chain.Finished)
	for len(chain.Progress) > 0 {
		<-chain.Progress
	}
	f.r.progress()
	if f.r.chain != nil || f.published().Running {
		t.Fatal("no se recogió")
	}
}

func TestOnlyOneUncheckedChainAtATime(t *testing.T) {
	f, _ := asking(t)
	f.r.launch("qa")
	if f.r.status.Error == nil || *f.r.status.Error != "ya hay una cadena residente activa" || len(f.events()) != 1 {
		t.Fatal(f.r.status.Error)
	}
	f.r.chain.Cancel()
	f.finishRun()
	f.r.launch("no")
	if *f.r.status.Error != "perfil inexistente" {
		t.Fatal(*f.r.status.Error)
	}
}

func TestShutdownCancelsTheChainAndPublishesTheFinalStatus(t *testing.T) {
	f, _ := asking(t)
	f.r.shutdown()
	status := f.published()
	want := ipc.ChainOutcome{Kind: ipc.ChainOutcomeCancelled, CancelledReason: ipc.CancelReasonShutdown}
	events := status.Extension.Events
	if status.UpdatedMs != 0 || events[len(events)-1].Kind.FinishedOutcome != want || f.r.chain != nil {
		t.Fatalf("%+v", status)
	}
}

// As in the product: the file is read once the process is gone.
func TestStartedResidentStopsAndLeavesItsFinalStatus(t *testing.T) {
	s := newScenario(t)
	settings := filepath.Join(s.dir, "launcher.json")
	p := s.launch(spec{launcher: []string{"--launcher-file", settings}, grace: "10000"})
	read := func() (status ipc.LauncherStatus) {
		raw, err := os.ReadFile(ipc.LauncherStatusPath(settings))
		if err != nil || json.Unmarshal(raw, &status) != nil {
			return ipc.LauncherStatus{}
		}
		return status
	}
	waitFor(t, "estado", func() bool { return read().UpdatedMs != 0 })
	s.stop()
	if code := s.exitCode(p); code != 0 {
		t.Fatal(code, s.lines(s.log))
	}
	if status := read(); status.UpdatedMs != 0 || status.Extension == nil || len(status.Extension.Instance) != 64 {
		t.Fatalf("%+v", status)
	}
	if temps, err := filepath.Glob(filepath.Join(s.dir, "*.tmp")); err != nil || len(temps) != 0 {
		t.Fatal(temps, err)
	}
}

// A slow disk gets what is left of the total deadline, not a fixed wait, and the
// final status goes right after the write under way. A status that cannot make
// it is a failed close, never a silent one.
func TestTheFinalStatusGetsTheRestOfTheDeadline(t *testing.T) {
	slow := launcher.WriterClose + 200*time.Millisecond
	for name, tc := range map[string]struct {
		disk, grace time.Duration
		code        int
	}{"lento": {slow, 10 * time.Second, 0}, "no llega": {time.Minute, time.Second, 1}} {
		t.Run(name, func(t *testing.T) {
			r := newFixture(t, testDocument(launcher.FailureContinue, "obs")).r
			ctx, cancel := context.WithCancel(context.Background())
			worker := &residentWorker{cancel: cancel, done: make(chan struct{})}
			r.worker = worker
			release := make(chan struct{})
			t.Cleanup(func() { close(release) })
			written := make(chan []byte, 8)
			go worker.serve(func() {
				defer r.background(func(raw []byte) {
					select {
					case <-release:
					case <-time.After(tc.disk):
						written <- raw
					}
				})()
				r.publish()
				r.publish()
				r.publish()
				<-ctx.Done()
				r.shutdown()
			})
			stop, err := createEvent("", true)
			if err != nil {
				t.Fatal(err)
			}
			defer windows.CloseHandle(stop)
			if err := windows.SetEvent(stop); err != nil {
				t.Fatal(err)
			}
			start := time.Now()
			code, err := supervise(nil, []Worker{worker}, stop, 0, 0, tc.grace, nil, nil)
			if since := time.Since(start); code != tc.code || (err != nil) != (tc.code != 0) || since > tc.grace+2*time.Second {
				t.Fatal(code, err, since)
			}
			if tc.code != 0 {
				return
			}
			count := len(written)
			var last ipc.LauncherStatus
			for len(written) > 0 {
				if err := json.Unmarshal(<-written, &last); err != nil {
					t.Fatal(err)
				}
			}
			if count == 0 || count > 2 || last.UpdatedMs != 0 {
				t.Fatal(count, last.UpdatedMs)
			}
		})
	}
}

// A stalled disk does not stall the started resident: it still serves its mailbox.
func TestTheStartedResidentNeverWaitsForTheDisk(t *testing.T) {
	f := newFixture(t, testDocument(launcher.FailureContinue, "obs"))
	release, previous := make(chan struct{}), writeStatus
	writeStatus = func(string, []byte) { <-release }
	worker, err := StartResident(f.r.path, nil, false, "vantare-test-unused", f.r.path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		worker.RequestShutdown()
		close(release)
		waitFor(t, "salida", func() bool { done, _ := worker.PollShutdown(); return done })
		writeStatus = previous
	})
	request := ipc.LauncherRequestPath(f.r.path)
	for range 2 {
		if err := os.WriteFile(request, []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
		waitFor(t, "buzón parado por el disco", func() bool {
			_, err := os.Stat(request)
			return os.IsNotExist(err)
		})
	}
}

// Hotkeys are registered on the thread of the test; a real conflict is reported
// and recovered from.
func TestReloadReportsHotkeyConflictsAndRecovers(t *testing.T) {
	type reservation struct {
		combo string
		ok    bool
	}
	reserved, release, released := make(chan reservation), make(chan struct{}), make(chan struct{})
	go func() {
		defer close(released)
		runtime.LockOSThread() // hotkeys are per thread; let it die with us
		for key := '0'; key <= '9'; key++ {
			raw := "ctrl+alt+shift+" + string(key)
			hotkey, err := launcher.ParseHotkey(raw)
			if err == nil && registerShortcut(700, *hotkey) == nil {
				reserved <- reservation{raw, true}
				<-release
				unregisterShortcut(700)
				return
			}
		}
		reserved <- reservation{}
	}()
	held := <-reserved
	if !held.ok {
		t.Skip("ninguna combinación libre en este equipo")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	doc := testDocument(launcher.FailureContinue, "obs")
	doc.Profiles[0].Hotkey = held.combo
	duplicate := doc.Profiles[0]
	duplicate.ID = "dup"
	f := newFixture(t, doc)
	defer f.r.clearShortcuts()
	if len(f.r.registered) != 0 || f.r.status.Profiles[0].Error == nil || f.r.status.Profiles[0].Registered {
		t.Fatal("el conflicto no se informó", f.r.status.Profiles)
	}
	close(release)
	<-released
	waitFor(t, "registro", func() bool { f.r.reload(); return len(f.r.registered) == 1 })
	if !f.r.status.Profiles[0].Registered {
		t.Fatal(f.r.status.Profiles)
	}
	f.write([]byte("{"))
	f.r.reload()
	if len(f.r.registered) != 1 || f.r.status.Error == nil {
		t.Fatal("conservar la última configuración válida")
	}
	doc.Profiles = append(doc.Profiles, duplicate)
	f.save(doc)
	f.r.reload()
	if f.r.status.Error != nil || len(f.r.registered) != 1 || f.r.status.Profiles[1].Error == nil || *f.r.status.Profiles[1].Error != "atajo asignado a otro perfil" {
		t.Fatal(f.r.status.Profiles)
	}
	doc.Profiles = doc.Profiles[:1]
	doc.Profiles[0].Hotkey = ""
	f.save(doc)
	f.r.reload()
	if len(f.r.registered) != 0 || f.r.status.Profiles[0].Registered {
		t.Fatal("no se retiró")
	}
}

func TestStartupCommandQuotesAndRefuses(t *testing.T) {
	got, err := startupCommand(`C:\Program Files\Vantare\vantare.exe`, `C:\Local Data\launcher.json`, "rig-1")
	want := `"C:\Program Files\Vantare\vantare.exe" --launcher-file "C:\Local Data\launcher.json" --launch rig-1 -- --live`
	if err != nil || got != want {
		t.Fatal(got, err)
	}
	for _, bad := range [][3]string{{`a"b`, "y", "p"}, {"x", `a"b`, "p"}, {"x", "y", "bad id"}, {"x", "y", ""}, {"x\x00", "y", "p"}} {
		if _, err := startupCommand(bad[0], bad[1], bad[2]); err == nil {
			t.Fatalf("aceptado %q", bad)
		}
	}
}

// The authority call is one read with no nonce, served by the expected image,
// with a total deadline.
func TestAccountSessionCall(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, image string
		answer      func(*ipc.AccountControlResponse)
		silent      bool
		fail        bool
	}{
		{name: "válida"},
		{name: "otra imagen", image: exe + ".other", fail: true},
		{name: "otra versión", answer: func(r *ipc.AccountControlResponse) { r.Version++ }, fail: true},
		{name: "otra secuencia", answer: func(r *ipc.AccountControlResponse) { r.Sequence = 2 }, fail: true},
		{name: "política vieja", answer: func(r *ipc.AccountControlResponse) { r.Observation.Policy.CheckedAtMs = 1 }, fail: true},
		{name: "sin respuesta", silent: true, fail: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			name := "vantare-test-account-" + strconv.Itoa(os.Getpid()) + "-" + services.ContentHash([]byte(tc.name))[:8]
			stop, err := pipe.NewEvent()
			if err != nil {
				t.Fatal(err)
			}
			listener, err := pipe.NewListener(name, stop, 5*time.Second)
			if err != nil {
				t.Fatal(err)
			}
			server, err := listener.Instance()
			if err != nil {
				t.Fatal(err)
			}
			done := make(chan []string, 1)
			go func() {
				var seen []string
				defer func() { done <- seen }()
				if server.Accept() != nil {
					return
				}
				request, err := ipc.ReadRequest(server)
				if err != nil {
					return
				}
				seen = []string{request.Command.Command, request.Nonce, strconv.FormatUint(request.Sequence, 10)}
				if tc.silent {
					stop.Wait(10 * time.Second)
					return
				}
				current, _ := observation()()
				response := ipc.AccountControlResponse{Version: ipc.ControlVersion, Sequence: request.Sequence, Observation: current}
				if tc.answer != nil {
					tc.answer(&response)
				}
				_ = ipc.ControlWrite(server, response)
			}()
			image := exe
			if tc.image != "" {
				image = tc.image
			}
			start := time.Now()
			got, err := readAccountSession(name, image, 750*time.Millisecond)
			elapsed := time.Since(start)
			stop.Set()
			seen := <-done
			server.Close()
			stop.Close()
			if (err != nil) != tc.fail || elapsed > 2*time.Second {
				t.Fatal(got, err, elapsed)
			}
			if !tc.fail && (got == nil || got.Generation != account || !slices.Equal(seen, []string{ipc.ControlCommandReadAccountSession, "", "1"})) {
				t.Fatal(got, seen)
			}
		})
	}
	if _, err := readAccountSession("vantare-test-account-absent", exe, 100*time.Millisecond); err == nil {
		t.Fatal("sin servidor")
	}
}

// Un pánico del residente queda anotado y se informa al cerrar la sesión.
func TestResidentPanicIsReported(t *testing.T) {
	t.Setenv("VANTARE_NATIVE_DATA_ROOT", t.TempDir())
	previous := services.PostHogKey
	services.PostHogKey = "test"
	t.Cleanup(func() { services.PostHogKey = previous })
	root, err := diagnostics.DataRoot()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	consent := []byte(`{"crashes":true,"usage":false,"crashes_decided":true}`)
	if err := os.WriteFile(filepath.Join(root, diagnostics.PrivacyFile), consent, 0o600); err != nil {
		t.Fatal(err)
	}
	worker := &residentWorker{cancel: func() {}, done: make(chan struct{})}
	worker.serve(func() { panic("residente") })
	done, err := worker.PollShutdown()
	reports, _ := os.ReadDir(filepath.Join(root, "crashes"))
	if !done || err == nil || len(reports) != 1 {
		t.Fatal(done, err, len(reports))
	}
}

// Un disco parado no retiene el cierre del residente.
func TestAStuckDiskDoesNotHoldTheShutdown(t *testing.T) {
	r := newFixture(t, testDocument(launcher.FailureContinue, "obs")).r
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	done := make(chan struct{})
	go func() {
		defer close(done)
		stop := r.background(func([]byte) { <-release })
		r.publish()
		r.publish()
		r.shutdown()
		stop()
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("el cierre espera al disco")
	}
}

// Al apagar, normal o forzado, se cierran sin preguntar solo las apps de los
// perfiles que lo piden.
func TestShutdownClosesOnlyWhatAsksForIt(t *testing.T) {
	policies := map[string]launcher.Close{"leave": launcher.CloseLeave, "ask": launcher.CloseAsk, "close": launcher.CloseStarted}
	for name, shut := range map[string]func(*resident){
		"normal":  (*resident).shutdown,
		"forzado": func(r *resident) { r.worker.ForceOnExit() },
	} {
		document := testDocument(launcher.FailureContinue, "obs")
		base := document.Profiles[0]
		document.Profiles = nil
		for _, id := range []string{"leave", "ask", "close"} {
			profile := base
			policy := profile.EffectivePolicy()
			policy.Exit = policies[id]
			profile.ID, profile.Name = id, id
			profile.SetPolicy(policy)
			document.Profiles = append(document.Profiles, profile)
		}
		r := newFixture(t, document).r
		apps := map[string]observed{}
		for id := range policies {
			program := self("sleep")
			cmd := exec.Command(program.Path, program.Args...)
			cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: noWindow}
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = cmd.Process.Kill() })
			apps[id] = observe(t, uint32(cmd.Process.Pid))
			r.worker.processes.Record(id, "fixture", program.Path, cmd.Process)
		}
		shut(r)
		for id, app := range apps {
			wait := time.Duration(0)
			if policies[id] == launcher.CloseStarted {
				wait = 10 * time.Second
			}
			if app.dead(wait) != (policies[id] == launcher.CloseStarted) {
				t.Error(name, id)
			}
		}
		if r.status.Decision != nil {
			t.Error(name, "preguntó al apagar")
		}
	}
}

// Una tecla mantenida no repite y el aviso que quedó en cola con un atajo
// antiguo no lanza el perfil nuevo.
func TestShortcutsNeverRepeatNorSurviveAReload(t *testing.T) {
	var modifiers, key uint32
	previous := registerKey
	registerKey = func(_ int, m, k uint32) error { modifiers, key = m, k; return nil }
	t.Cleanup(func() { registerKey = previous })
	if err := registerShortcut(1, launcher.Hotkey{Modifiers: 2, VirtualKey: 'L'}); err != nil || modifiers != 2|0x4000 || key != 'L' {
		t.Fatal(err, modifiers, key)
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	pendingShortcuts(nil) // crea la cola de mensajes del hilo
	post := windows.NewLazySystemDLL("user32.dll").NewProc("PostThreadMessageW")
	queue := func() {
		if ok, _, err := post.Call(uintptr(windows.GetCurrentThreadId()), wmHotkey, 1, 0); ok == 0 {
			t.Fatal(err)
		}
	}
	queue()
	seen := 0
	pendingShortcuts(func(int) { seen++ })
	if seen != 1 {
		t.Fatal("aviso en cola", seen)
	}
	queue()
	(&resident{}).clearShortcuts()
	pendingShortcuts(func(int) { t.Fatal("aviso viejo") })
}
