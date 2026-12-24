package supervisor

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Revisión 6 (#3049). La versión nueva abre bien, el Hub contesta y el usuario
// cierra Vantare a los pocos segundos: la sesión sale con 0 y no deja dicho que
// abrió, así que la raíz la trata como una que no arranca (ver updates).
func TestRevision6ClosingEarlyDoesNotLookLikeAFailedVersion(t *testing.T) {
	i := newInstalled(t)
	if err := os.WriteFile(filepath.Join(i.root, "boot-pending.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	p := i.start(bootToken)
	i.hub(1)
	i.nth("core", 1)
	i.nth("overlays", 1)
	if err := os.WriteFile(filepath.Join(i.root, "hub-ready"), []byte(bootToken), 0o600); err != nil {
		t.Fatal(err)
	}
	time.Sleep(5 * time.Second)
	i.hubExits("0") // la X de la ventana
	code := i.exitCode(p)
	// El lanzador lo distingue por el Hub contestado y la salida con 0: ni
	// cuenta como intento ni confirma.
	if raw, err := os.ReadFile(filepath.Join(i.root, "hub-ready")); code != 0 || err != nil || string(raw) != bootToken {
		t.Fatalf("código %d, hub-ready %q %v", code, raw, err)
	}
	if _, err := os.Stat(filepath.Join(i.root, "session-ready")); !os.IsNotExist(err) {
		t.Fatal("dio por abierta una sesión cerrada antes de tiempo:", err)
	}
}

// Salir a pista cierra el Hub (código 11) antes de que los overlays lleven sus
// 15 s: la sesión sigue, y la versión se da por abierta igual.
func TestLeavingForTheTrackEarlyKeepsTheTrialAndOpensIt(t *testing.T) {
	i := newInstalled(t)
	if err := os.WriteFile(filepath.Join(i.root, "boot-pending.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	p := i.start(bootToken)
	i.hub(1)
	i.nth("core", 1)
	i.nth("overlays", 1)
	if err := os.WriteFile(filepath.Join(i.root, "hub-ready"), []byte(bootToken), 0o600); err != nil {
		t.Fatal(err)
	}
	time.Sleep(2 * time.Second)
	i.hubExits("11")
	for deadline := time.Now().Add(25 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		select {
		case <-p.done:
			t.Fatal("la sesión se cerró al salir a pista:", p.cmd.ProcessState)
		default:
		}
		if raw, err := os.ReadFile(filepath.Join(i.root, "session-ready")); err == nil && string(raw) == bootToken {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("la versión no se dio por abierta")
		}
	}
}

func TestTheRepairNoticeSaysWhatToDoAndThatTheDataIsSafe(t *testing.T) {
	for _, want := range []string{"Tus datos están a salvo", "instálalo otra vez", "Setup"} {
		if !strings.Contains(repairNotice, want) {
			t.Error("falta", want)
		}
	}
}
