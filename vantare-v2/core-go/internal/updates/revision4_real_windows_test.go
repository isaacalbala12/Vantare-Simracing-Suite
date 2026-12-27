package updates

import (
	"path/filepath"
	"testing"
	"time"
)

// Segunda revisión independiente (#3049): cada prueba dice lo que debería pasar
// y falla mientras el fallo exista. Necesitan VANTARE_MOTOR_TEST.

// trialProduct: installedVersion confirmada y nextVersion por confirmar, con la
// sesión de prueba siguiendo script.
func trialProduct(t *testing.T, script string) product {
	t.Helper()
	image := sessionBytes(t)
	p := installBuild(t, filepath.Join(t.TempDir(), "root"), newBuild(t, installedVersion, goBuild, image), 0)
	if err := p.update(Motor{}, newBuild(t, nextVersion, goBuild, image)); err != nil {
		t.Fatal(err)
	}
	write(t, p.path("script"), []byte(script))
	return p
}

func (p product) version() string {
	p.t.Helper()
	view, err := (Motor{}).Active(p.root)
	if err != nil {
		p.t.Fatal(err)
	}
	return view.Version
}

// La nueva abre bien y otro programa está leyendo update-status.json.
func TestRevision4AReaderOfTheStatusNeverUndoesAVersionThatOpened(t *testing.T) {
	p := trialProduct(t, "open ok")
	held, err := openPinned(p.path("update-status.json"))
	if err != nil {
		t.Fatal(err)
	}
	offered := 0
	installer := launcher(&offered)
	code, err := installer.Run([]string{"--root", "-Root", p.root})
	if closeErr := held.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	if got := p.version(); got != nextVersion || offered != 0 {
		t.Fatalf("deshace una versión que abrió: activa %s, código %d, reparar=%d, %v", got, code, offered, err)
	}
}

// El lanzador raíz murió (Administrador de tareas) con la nueva abierta y aún sin
// confirmar. Al volver a abrir Vantare, la segunda sesión ve la primera y sale con
// 0 sin publicar su token (supervisor.notifyExisting).
func TestRevision4ReopeningNeverRejectsTheVersionAlreadyRunning(t *testing.T) {
	p := trialProduct(t, "ok ok")
	session := holdFile(t, p.path("beta-session.lock"))
	stopped := false
	offered := 0
	installer := launcher(&offered)
	installer.Signal = func(kind, _ string) error {
		if kind == "launcher-stop" && !stopped {
			stopped = true
			return session.Close() // la sesión buena obedece y suelta su cerrojo
		}
		return nil
	}
	code, err := installer.Run([]string{"--root", "-Root", p.root})
	if !stopped {
		if closeErr := session.Close(); closeErr != nil {
			t.Fatal(closeErr)
		}
	}
	if got := p.version(); got != nextVersion || stopped {
		t.Fatalf("cierra la que funcionaba=%v, activa %s, rechazada %q, código %d, %v", stopped, got, p.rejected(), code, err)
	}
}

// slowLauncher: el disco va tan cargado que la orden agota su plazo.
type slowLauncher struct{ Motor }

func (slowLauncher) Boot(root string) (Start, error) {
	return Motor{limit: time.Millisecond}.Boot(root)
}

func TestRevision4ACutByDeadlineSaysNothingAboutTheNewVersion(t *testing.T) {
	p := trialProduct(t, "open ok")
	offered := 0
	installer := launcher(&offered)
	installer.Engine = slowLauncher{}
	code, err := installer.Run([]string{"--root", "-Root", p.root})
	if got := p.version(); got != nextVersion {
		t.Fatalf("un plazo agotado deshace la versión nueva: activa %s, código %d, reparar=%d, %v", got, code, offered, err)
	}
}

func TestRevision4ABusyReadyFileIsAnnounced(t *testing.T) {
	p := trialProduct(t, "open ok")
	write(t, p.path("hub-ready"), []byte("arranque anterior"))
	held := holdFile(t, p.path("hub-ready"))
	offered, notices := 0, 0
	installer := launcher(&offered)
	installer.NotifyBusy = func() error { notices++; return nil }
	code, err := installer.Run([]string{"--root", "-Root", p.root})
	if closeErr := held.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	if code != 0 && offered+notices == 0 {
		t.Fatalf("Vantare no abre y no dice nada: código %d, %v", code, err)
	}
}
