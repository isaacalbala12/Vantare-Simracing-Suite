// Revisión del relevo por sesión (25-dic-2026): cada prueba es un fallo de hoy.

package runtimeservice

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// Un antivirus o una copia de seguridad tiene abierto recording-status.json
// justo al salir de la sesión. El «stopped» no entra y no se reintenta; como el
// núcleo sigue vivo, el Hub dice «grabando» de una grabación ya cerrada.
func TestAStatusFileHeldDuringTheRelayIsFixedAfterwards(t *testing.T) {
	dir := t.TempDir()
	g := newGame(t, dir, fake(t))
	defer func() { g.s.Finish() }()
	g.drive(1, 200)
	take := g.s.current
	g.until(func() bool { return take.worker.Watermark() > 0 })
	name, _ := windows.UTF16PtrFromString(filepath.Join(dir, statusFile))
	held, err := windows.CreateFile(name, windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE,
		nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	g.leave()
	windows.CloseHandle(held)
	stoppedSoon(t, g, dir)
}

// Lo mismo con el disco lleno unos segundos durante el cierre.
func TestAFullDiskDuringTheRelayDoesNotLeaveItRecordingForever(t *testing.T) {
	dir := t.TempDir()
	g := newGame(t, dir, fake(t))
	defer func() { g.s.Finish() }()
	g.drive(1, 200)
	take := g.s.current
	g.until(func() bool { return take.worker.Watermark() > 0 })
	real := syncFile
	syncFile = func(*os.File) error { return errors.New("no queda espacio en el disco") }
	func() {
		defer func() { syncFile = real }()
		g.leave()
	}()
	stoppedSoon(t, g, dir)
}

// stoppedSoon da 5 s: diez veces la espera entre reintentos de estado.
func stoppedSoon(t *testing.T, g *game, dir string) {
	t.Helper()
	closedCleanly(t, recordings(t, dir)[0])
	for end := time.Now().Add(10 * statusRetry); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		g.turn(nil)
		if state, _ := said(t, dir); state == "stopped" {
			return
		}
	}
	t.Fatal("grabación cerrada y el estado sigue:", onDisk(t, dir)["state"], onDisk(t, dir)["file"])
}

// Se cierra Vantare mientras la grabación de la segunda sesión tarda en abrirse
// (antivirus, disco lento): lo conducido no llega a ningún archivo.
func TestClosingVantareDuringASlowOpeningKeepsTheSession(t *testing.T) {
	slow := false
	helper := fake(t)
	opened := make(chan struct{})
	dir := t.TempDir()
	g := newGame(t, dir, func() (string, error) {
		if slow {
			defer close(opened)
			time.Sleep(openWait + 2*time.Second)
		}
		return helper()
	})
	g.drive(1, 200)
	g.leave()
	slow = true
	g.drive(2, 300)
	start := time.Now()
	g.s.Finish()
	took := time.Since(start)
	files := recordings(t, dir)
	<-opened
	time.Sleep(time.Second) // la apertura abandonada acaba antes de borrar la carpeta
	if len(files) != 2 {
		t.Fatalf("la segunda sesión (3 vueltas) no está en disco; el cierre solo usó %v de %v", took, seriesCloseLimits.Cap)
	}
}
