package main

import (
	"fmt"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"vantare/core/internal/ipc"
	"vantare/core/internal/supervisor"
)

// runs da a cada pasada (-count) una tubería propia.
var runs atomic.Uint32

func TestDevelopmentModeStopsAtTheChildren(t *testing.T) {
	for line, want := range map[string]bool{
		"--replay x.tar.gz": true, "--live --pipe p": true, "": false, "--parar": false,
		"--plazo 500 -- --replay x": false, "--instancia s -- --live": false,
	} {
		if got := development(strings.Fields(line)); got != want {
			t.Errorf("%q: %v", line, got)
		}
	}
}

func TestEngineerNeedsFreshExplicitStateAndModulePermission(t *testing.T) {
	now := ipc.NowMS()
	allowed := ipc.Policy{Version: ipc.ControlVersion, Revision: 1, CheckedAtMs: now,
		State: ipc.AccessState{Kind: ipc.AccessStateActive}, Engineer: true}
	if !engineerAllowed(allowed) {
		t.Fatal("negó una política vigente")
	}
	past := now
	denied := map[string]func(*ipc.Policy){
		"sin módulo":     func(p *ipc.Policy) { p.Engineer = false },
		"sin credencial": func(p *ipc.Policy) { p.State.Kind = ipc.AccessStateNoCredential },
		"no disponible":  func(p *ipc.Policy) { p.State.Kind = ipc.AccessStateUnavailable },
		"caducada":       func(p *ipc.Policy) { p.CheckedAtMs = now - 2000 },
		"firma vencida":  func(p *ipc.Policy) { p.SignedUntilMs = &past },
		"otra versión":   func(p *ipc.Policy) { p.Version-- },
	}
	for name, change := range denied {
		policy := allowed
		change(&policy)
		if engineerAllowed(policy) {
			t.Error(name)
		}
	}
	if engineerAllowed(ipc.Policy{}) {
		t.Error("política vacía")
	}
}

// El lanzador lleva conectados servicios, derechos y diagnóstico, y el
// servicio del Hub arranca y cierra sin hijos.
func TestWiringStartsAndClosesTheServicesHost(t *testing.T) {
	var feed engineerFeed
	w := wiring(&feed)
	if w.StartHost == nil || w.StartResident == nil || w.EngineerAllowed == nil || w.DiagnosticsConfigured == nil || w.AppStarted == nil {
		t.Fatal("conexión sin asignar")
	}
	if w.InstalledMode == nil || w.Apply == nil || w.StartFeed == nil || w.AdoptRecordings == nil || w.RecordNote == nil {
		t.Fatal("producto instalado sin conectar")
	}
	photo := fmt.Sprintf("vantare-launcher-test-%d-%d", os.Getpid(), runs.Add(1))
	options := supervisor.HostOptions{Photo: photo, Binary: "services.exe", Hub: "hub.exe", Core: "core.exe",
		RightsPipe: photo + "-rights", Nonce: strings.Repeat("0a", 32)}
	built := hostOptions(options)
	if built.Core != (ipc.CoreLink{Pipe: options.RightsPipe, Image: "core.exe", Nonce: options.Nonce}) || built.ReadPolicy == nil {
		t.Fatalf("%+v", built)
	}
	{
		host, err := w.StartHost(options)
		if err != nil {
			t.Fatal(err)
		}
		host.RequestShutdown()
		for {
			done, err := host.PollShutdown()
			if err != nil {
				t.Fatal(err)
			}
			if done {
				break
			}
		}
		host.(interface{ Close() }).Close()
	}
	allowed, err := w.EngineerAllowed(photo, "core.exe")
	if err != nil {
		t.Fatal(err)
	}
	if allowed() {
		t.Fatal("sin núcleo no hay permiso")
	}
	feed.close()
}
