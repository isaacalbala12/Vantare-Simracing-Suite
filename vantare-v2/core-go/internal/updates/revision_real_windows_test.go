package updates

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Revisión independiente (#3049): cada prueba dice lo que debería pasar y falla
// mientras el fallo exista. Necesitan VANTARE_MOTOR_TEST.

func sessionBytes(t *testing.T) []byte {
	t.Helper()
	image, err := os.ReadFile(sessionImage)
	if err != nil {
		t.Fatal(err)
	}
	return image
}

func holdFile(t *testing.T, path string) *os.File {
	t.Helper()
	held, err := ExclusiveFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return held
}

// Una versión nueva y sana cuyo lanzador tiene abierto un antivirus al arrancar.
func TestRevisionABusyLauncherNeverRollsBack(t *testing.T) {
	for name, file := range map[string]func(p product, pending string) string{
		"vantare.exe de la nueva": func(_ product, g string) string { return filepath.Join(g, "bin", "vantare.exe") },
		"Vantare.exe raíz":        func(p product, _ string) string { return p.path("Vantare.exe") },
	} {
		t.Run(name, func(t *testing.T) {
			p, _, pending := pendingPair(t)
			held := holdFile(t, file(p, pending))
			offered := 0
			code, err := launcher(&offered).Run([]string{"--root", "-Root", p.root})
			if closeErr := held.Close(); closeErr != nil {
				t.Fatal(closeErr)
			}
			view, activeErr := (Motor{}).Active(p.root)
			if activeErr != nil {
				t.Fatal(activeErr)
			}
			if view.Version != nextVersion || !p.exists("boot-pending.json") {
				t.Fatalf("un archivo ocupado deshizo la versión nueva: activa %s, código %d, %v, reparar=%d", view.Version, code, err, offered)
			}
		})
	}
}

// El usuario abre Vantare mientras el Setup copia: los .exe están en exclusiva.
func TestRevisionOpeningDuringASetupDoesNotOfferRepair(t *testing.T) {
	p := newProduct(t, goBuild)
	for _, path := range []string{
		p.path(".bootstrap.lock"),
		p.path("generations", p.first, "bin", "vantare.exe"),
		p.path("generations", p.first, "bin", "vantare-motor.exe"),
	} {
		defer holdFile(t, path).Close()
	}
	offered := 0
	code, err := launcher(&offered).Run([]string{"--root", "-Root", p.root})
	if offered != 0 || code != 0 {
		t.Fatalf("ofrece reparar una instalación sana: código %d, reparar=%d, %v", code, offered, err)
	}
}

// Setup más nuevo cortado sobre una activa con un archivo secundario dañado: el
// marcador (previous = la anterior, sin superseded) es el que escribe el motor.
func TestRevisionACutSetupDoesNotKillTheWorkingVersion(t *testing.T) {
	image := sessionBytes(t)
	p := installBuild(t, filepath.Join(t.TempDir(), "root"), newBuild(t, installedVersion, goBuild, image), 0)
	if err := p.update(Motor{}, newBuild(t, nextVersion, goBuild, image)); err != nil {
		t.Fatal(err)
	}
	if err := (Motor{}).Confirm(p.root); err != nil {
		t.Fatal(err)
	}
	write(t, p.path("script"), []byte("open"))
	write(t, p.path("boot-pending.json"), encode(t, map[string]any{
		"schema": 1, "previous": p.first, "version": "0.0.991",
		"stagedGeneration": "cccccccccccccccccccccccccccccccc",
		"manifestSha256":   "dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd",
	}))
	offered := 0
	installer := launcher(&offered)
	installer.confirmWait, installer.stopWait = 20*time.Second, 100*time.Millisecond
	code, err := installer.Run([]string{"--root", "-Root", p.root})
	if offered != 0 || code != 0 {
		t.Fatalf("la versión que abría ya no se queda abierta: código %d, reparar=%d, %v", code, offered, err)
	}
}

// lateConfirm confirma de verdad y pierde la respuesta, como el motor cortado por
// plazo mientras recoge grabaciones, con el marcador ya retirado.
type lateConfirm struct{ Motor }

func (l lateConfirm) Confirm(root string) error {
	if err := l.Motor.Confirm(root); err != nil {
		return err
	}
	return errors.New("El motor no terminó confirm en 5m0s y se ha cortado")
}

func TestRevisionAConfirmedVersionIsNotKilledWhenTheAnswerIsLost(t *testing.T) {
	image := sessionBytes(t)
	p := installBuild(t, filepath.Join(t.TempDir(), "root"), newBuild(t, installedVersion, goBuild, image), 0)
	if err := p.update(Motor{}, newBuild(t, nextVersion, goBuild, image)); err != nil {
		t.Fatal(err)
	}
	write(t, p.path("script"), []byte("open"))
	offered := 0
	installer := launcher(&offered)
	installer.Engine = lateConfirm{}
	installer.confirmWait, installer.stopWait = 20*time.Second, 100*time.Millisecond
	code, err := installer.Run([]string{"--root", "-Root", p.root})
	if offered != 0 || code != 0 {
		t.Fatalf("mata una versión ya confirmada: código %d, reparar=%d, %v", code, offered, err)
	}
}
