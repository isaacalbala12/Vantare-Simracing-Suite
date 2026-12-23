//go:build windows

package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"vantare/core/internal/hubhost"
	"vantare/core/internal/hubhost/launcher"
	"vantare/core/internal/hubhost/module"
	"vantare/core/internal/ipc"
	engine "vantare/core/internal/launcher"
)

const qaAccount = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

// signedIn es un núcleo de mentira con una cuenta que puede lanzar.
type signedIn struct{}

func (signedIn) Status(time.Time) module.CoreStatus {
	generation := qaAccount
	return module.CoreStatus{AccountGeneration: &generation, Rights: module.Connected, Services: module.Connected,
		Access: module.AccessView{Verified: true, Calendar: true, Strategy: true}}
}
func (signedIn) SourceConnected(time.Time) bool { return false }
func (signedIn) Policy() any                    { return nil }
func (signedIn) AccountObservation() any {
	return ipc.AccountObservation{Generation: qaAccount, Policy: ipc.Policy{Version: ipc.ControlVersion, Epoch: 1, Revision: 1,
		CheckedAtMs: ipc.NowMS(), State: ipc.AccessState{Kind: ipc.AccessStateActive}, Calendar: true, Catalog: ipc.CatalogAccessFree}}
}
func (signedIn) Request(uint32, any, time.Time) error  { return module.ErrCoreUnavailable }
func (signedIn) Continue(uint32, any, time.Time) error { return module.ErrCoreUnavailable }
func (signedIn) Background(uint32, any) error          { return module.ErrCoreUnavailable }
func (signedIn) Cancel(uint32)                         {}
func (signedIn) Reply(time.Time) (uint32, any, error, bool) {
	return 0, nil, nil, false
}

// El Calendario arma, cancela y rechaza con el Lanzador de verdad.
func TestTheCalendarArmsThroughTheRealLauncher(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("VANTARE_NATIVE_DATA_ROOT", dir)
	env := module.Env{DataDir: dir, Layout: filepath.Join(dir, "layout.json"), Launcher: filepath.Join(dir, "launcher.json"),
		Engineer: filepath.Join(dir, "engineer.json"), Recordings: filepath.Join(dir, "recordings")}
	document := engine.DefaultDocument()
	profile := engine.NewProfile("qa", "QA")
	profile.Steps = []engine.Step{{AppID: "lmu"}}
	document.Profiles = engine.List[engine.Profile]{profile}
	data, err := document.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	// El latido del residente caduca a los 3 s: se renueva antes de cada orden, como
	// hace el residente de verdad, para que un equipo cargado no lo dé por ido.
	beat := func() {
		t.Helper()
		status, err := json.Marshal(ipc.LauncherStatus{Version: ipc.LauncherVersion, UpdatedMs: ipc.NowMS(), Profiles: []ipc.Registration{},
			Extension: &ipc.ExecutionStatus{Instance: ipc.ResidentInstance(strings.Repeat("1", 64)),
				Capabilities: []ipc.Capability{ipc.CapabilityRevisionCheckedLaunch}, FirstRetainedSeq: 1, Events: []ipc.ExecutionEvent{}}})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(ipc.LauncherStatusPath(env.Launcher), status, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	beat()
	if err := os.WriteFile(env.Launcher, data, 0o600); err != nil {
		t.Fatal(err)
	}
	// Una serie horaria desde hoy a las 00:00 UTC; se arma la de dentro de una hora o más.
	today := time.Now().UTC().Truncate(24 * time.Hour)
	start := time.Now().UTC().Truncate(time.Hour).Add(2 * time.Hour).UnixMilli()
	schedule := `{"version":1,"timezone":"UTC","validFrom":"` + today.Format(time.RFC3339) + `","validUntil":"` +
		today.Add(7*24*time.Hour).Format(time.RFC3339) + `","series":[{"id":"daily","name":"Diaria","track":"Spa","vehicleClass":"GT3",` +
		`"licenseLabel":"B","recurrence":{"kind":"interval","intervalMinutes":60}}]}`
	if err := os.WriteFile(filepath.Join(dir, "official-schedule.json"), []byte(schedule), 0o600); err != nil {
		t.Fatal(err)
	}
	a, err := assemble(hubhost.Args{Pipe: "vantare-test-" + filepath.Base(dir), Env: env}, dir, "development", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Core.Close()
	var out bytes.Buffer
	session, err := hubhost.NewSession(hubhost.Options{Core: signedIn{}, Out: &out, Modules: a.Modules})
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	if _, err := session.Tick(time.Now(), func() bool { return false }); err != nil {
		t.Fatal(err)
	}
	send := func(message string) []byte {
		t.Helper()
		out.Reset()
		if _, err := session.Receive([]byte(message)); err != nil {
			t.Fatal(err)
		}
		if out.Len() < 4 {
			return nil
		}
		raw := out.Bytes()
		return raw[4 : 4+binary.LittleEndian.Uint32(raw)]
	}
	send(`{"kind":"hello","version":74}`)
	type answer struct {
		Kind   string
		Error  struct{ Kind string }
		Result struct {
			Value struct {
				Armed *struct{ ArmID, Profile, ProfileName string }
			}
		}
	}
	ask := func(method string, params map[string]any) answer {
		t.Helper()
		params["method"] = method
		message, err := json.Marshal(map[string]any{"kind": "request", "id": 1, "request": params})
		if err != nil {
			t.Fatal(err)
		}
		raw := send(string(message))
		var got answer
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Fatal(method, string(raw), err)
		}
		return got
	}
	arm := func(generation, revision string) answer {
		beat()
		return ask("calendar.launchArm", map[string]any{"profile": "qa", "baseRevision": revision, "armedGeneration": generation,
			"mode": map[string]any{"kind": "once", "seriesId": "daily", "startAt": start}})
	}
	revision := launcher.Revision(data)

	if got := arm(strings.Repeat("b", 64), revision); got.Error.Kind != "denied" {
		t.Fatal("another account", got)
	}
	if got := arm(qaAccount, strings.Repeat("c", 64)); got.Error.Kind != "launcherConflict" {
		t.Fatal("a changed profile", got)
	}
	armed := arm(qaAccount, revision)
	if armed.Kind != "response" || armed.Result.Value.Armed == nil || armed.Result.Value.Armed.ProfileName != "QA" {
		t.Fatalf("arm: %s", out.Bytes())
	}
	cancelled := ask("calendar.launchCancel", map[string]any{"armId": armed.Result.Value.Armed.ArmID})
	if cancelled.Kind != "response" || cancelled.Result.Value.Armed != nil {
		t.Fatalf("cancel: %s", out.Bytes())
	}
	// Nada se ha pedido al residente: armar no lanza.
	if _, err := os.Stat(ipc.LauncherRequestPath(env.Launcher)); err == nil {
		t.Fatal("an order was queued")
	}
}
